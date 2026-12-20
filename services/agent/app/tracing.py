"""Observabilidade do agente: Langfuse (padrão) ou LangSmith.

O tracing é opcional e fica desligado por padrão. Há dois destinos:

- Langfuse, open source e self-hosted no docker-compose
  (LANGFUSE_TRACING=true com LANGFUSE_PUBLIC_KEY e LANGFUSE_SECRET_KEY);
- LangSmith, na nuvem (LANGSMITH_TRACING=true com LANGSMITH_API_KEY).

Se os dois estiverem ligados, vale o Langfuse. Em qualquer um, cada mensagem
do usuário vira um trace com o laço do agente, as chamadas ao modelo e as
chamadas de ferramenta MCP.

Regra de segurança: nada sai para o destino sem passar por `mask`. Ela
apaga tokens e segredos pelo nome do campo, troca JWTs e chaves por um
marcador onde quer que apareçam e mascara CPF e números de conta que tenham
escapado do gateway. Além disso, as funções rastreadas escolhem o que
registram (`only`), então o token do usuário, o actor token e os headers
nunca chegam a ser entradas de um span.
"""

from __future__ import annotations

import functools
import inspect
import logging
import re
from contextlib import ExitStack, contextmanager
from typing import Any, Callable, Iterator

from langsmith import Client, traceable, tracing_context
from langsmith.anonymizer import DEFAULT_SECRET_RULES

from app.config import settings

log = logging.getLogger("agent.tracing")

REDACTED = "[REDACTED]"

# Campos cujo valor nunca vai para o trace, qualquer que seja o conteúdo.
SENSITIVE_KEYS = {
    "authorization",
    "user_token",
    "actor_token",
    "x_actor_token",
    "access_token",
    "refresh_token",
    "id_token",
    "token",
    "delegated_token",
    "password",
    "senha",
    "client_secret",
    "api_key",
    "openai_api_key",
    "langsmith_api_key",
    "langfuse_secret_key",
    "secret_key",
    "secret",
    "cookie",
    "set_cookie",
}

_JWT = re.compile(r"\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*")
_BEARER = re.compile(r"(?i)\bbearer\s+[A-Za-z0-9._~+/=-]+")
_LANGFUSE_KEY = re.compile(r"\b[ps]k-lf-[A-Za-z0-9_-]{8,}")
_CPF = re.compile(r"\b\d{3}\.?\d{3}\.?\d{3}-?\d{2}\b")
# Conta no formato do laboratório (1234-5 ou 12345-6): mantém só o dígito final.
_CONTA = re.compile(r"\b\d{4,}-\d\b")


def _norm(key: str) -> str:
    return key.lower().replace("-", "_")


def _mask_str(value: str) -> str:
    value = _JWT.sub(REDACTED, value)
    value = _BEARER.sub("Bearer " + REDACTED, value)
    value = _LANGFUSE_KEY.sub(REDACTED, value)
    for rule in DEFAULT_SECRET_RULES:
        value = rule["pattern"].sub(REDACTED, value)
    value = _CPF.sub("***.***.***-**", value)
    value = _CONTA.sub(lambda m: "****-" + m.group(0)[-1], value)
    return value


def mask(value: Any, _depth: int = 0) -> Any:
    """Copia `value` mascarando dados sensíveis. Não altera o original."""
    if _depth > 24:
        return REDACTED
    if isinstance(value, dict):
        return {k: (REDACTED if _norm(str(k)) in SENSITIVE_KEYS else mask(v, _depth + 1)) for k, v in value.items()}
    if isinstance(value, (list, tuple)):
        return [mask(v, _depth + 1) for v in value]
    if isinstance(value, str):
        return _mask_str(value)
    if hasattr(value, "model_dump"):
        # Objetos pydantic (por exemplo, a resposta da OpenAI) viram dict antes da máscara.
        try:
            return mask(value.model_dump(mode="json"), _depth + 1)
        except Exception:  # pragma: no cover - defensivo
            return mask(str(value), _depth + 1)
    return value


def only(*keys: str) -> Callable[[dict[str, Any]], dict[str, Any]]:
    """Filtro de entradas que registra só os argumentos listados."""

    def pick(inputs: dict[str, Any]) -> dict[str, Any]:
        return {k: inputs[k] for k in keys if k in inputs}

    return pick


# ---------- clientes ----------


def _build_langfuse() -> Any:
    if not settings.langfuse_tracing:
        return None
    if not (settings.langfuse_public_key and settings.langfuse_secret_key):
        log.warning("LANGFUSE_TRACING=true sem LANGFUSE_PUBLIC_KEY/LANGFUSE_SECRET_KEY: Langfuse desligado")
        return None
    # Importado só quando ligado: o SDK registra um TracerProvider do OpenTelemetry.
    from langfuse import Langfuse

    log.info("tracing Langfuse ligado em %s", settings.langfuse_base_url)
    return Langfuse(
        public_key=settings.langfuse_public_key,
        secret_key=settings.langfuse_secret_key,
        base_url=settings.langfuse_base_url,
        environment=settings.langfuse_environment or None,
        mask=_langfuse_mask,
    )


def _langfuse_mask(*, data: Any, **_: Any) -> Any:
    return mask(data)


def _build_langsmith() -> Client | None:
    if not settings.langsmith_tracing:
        return None
    if not settings.langsmith_api_key:
        log.warning("LANGSMITH_TRACING=true sem LANGSMITH_API_KEY: tracing desligado")
        return None
    kwargs: dict[str, Any] = {"api_key": settings.langsmith_api_key, "anonymizer": mask}
    if settings.langsmith_endpoint:
        kwargs["api_url"] = settings.langsmith_endpoint
    log.info("tracing LangSmith ligado, projeto %s", settings.langsmith_project)
    return Client(**kwargs)


langfuse: Any = _build_langfuse()
client: Client | None = None if langfuse is not None else _build_langsmith()
if langfuse is not None and settings.langsmith_tracing:
    log.warning("LANGFUSE_TRACING e LANGSMITH_TRACING ligados: usando só o Langfuse")


def backend() -> str:
    """'langfuse', 'langsmith' ou 'off'."""
    if langfuse is not None:
        return "langfuse"
    if client is not None:
        return "langsmith"
    return "off"


def enabled() -> bool:
    return backend() != "off"


def flush() -> None:
    if langfuse is not None:
        langfuse.flush()
    if client is not None:
        client.flush()


# ---------- spans ----------

# Tipos de span do LangSmith -> tipos de observação do Langfuse.
_LANGFUSE_TYPES = {"chain": "chain", "tool": "tool", "llm": "generation", "agent": "agent", "span": "span"}


def span(
    name: str | Callable[[dict[str, Any]], str],
    *,
    kind: str = "chain",
    inputs: Callable[[dict[str, Any]], Any] = only(),
    outputs: Callable[[Any], Any] | None = None,
) -> Callable[[Callable[..., Any]], Callable[..., Any]]:
    """Rastreia uma função assíncrona no destino ligado.

    `name` pode ser uma função dos argumentos (para dar o nome da ferramenta
    ao span). `inputs` recebe os argumentos por nome e escolhe o que entra no
    span; `outputs` faz o mesmo com o retorno. Os dois resultados ainda
    passam por `mask` no cliente do destino.
    """

    def decorate(fn: Callable[..., Any]) -> Callable[..., Any]:
        sig = inspect.signature(fn)
        static_name = name if isinstance(name, str) else fn.__name__
        ls_fn = traceable(
            run_type=kind if kind in ("chain", "tool", "llm") else "chain",
            name=static_name,
            process_inputs=inputs,
            process_outputs=outputs,
        )(fn)

        @functools.wraps(fn)
        async def wrapper(*args: Any, **kwargs: Any) -> Any:
            bound = sig.bind(*args, **kwargs)
            bound.apply_defaults()
            arguments = {k: v for k, v in bound.arguments.items() if k != "self"}
            span_name = name if isinstance(name, str) else name(arguments)

            if langfuse is not None:
                with langfuse.start_as_current_observation(name=span_name, as_type=_LANGFUSE_TYPES.get(kind, "span"), input=inputs(arguments)) as obs:
                    try:
                        result = await fn(*args, **kwargs)
                    except Exception as exc:
                        obs.update(level="ERROR", status_message=f"{type(exc).__name__}: {exc}")
                        raise
                    if outputs is not None:
                        obs.update(output=outputs(result))
                    return result

            if client is not None and span_name != static_name:
                return await ls_fn(*args, langsmith_extra={"name": span_name}, **kwargs)
            return await ls_fn(*args, **kwargs)

        return wrapper

    return decorate


@contextmanager
def trace_context(**metadata: Any) -> Iterator[None]:
    """Liga ou desliga o tracing para uma requisição.

    Desligado, nada é enviado mesmo que haja variáveis LANGSMITH_* ou
    LANGFUSE_* no ambiente. Com o Langfuse, `thread_id` vira o session_id
    (a conversa inteira agrupada) e o resto vira metadado do trace.
    """
    meta = mask(metadata)
    with ExitStack() as stack:
        if langfuse is not None:
            from langfuse import propagate_attributes

            # Sem o LangSmith neste caminho.
            stack.enter_context(tracing_context(enabled=False))
            session = str(meta.pop("thread_id", "")) or None
            stack.enter_context(propagate_attributes(session_id=session, metadata={k: str(v)[:200] for k, v in meta.items()}))
        elif client is not None:
            stack.enter_context(tracing_context(enabled=True, client=client, project_name=settings.langsmith_project, metadata=meta))
        else:
            stack.enter_context(tracing_context(enabled=False))
        yield


def openai_kwargs() -> dict[str, Any]:
    """Argumentos extras para responses.create. Com o Langfuse, diz a qual
    cliente (projeto) a chamada pertence, para o SDK nunca escolher outro."""
    if langfuse is None:
        return {}
    resources = getattr(langfuse, "_resources", None)
    return {"langfuse_public_key": getattr(resources, "public_key", None) or settings.langfuse_public_key}


def openai_client_class() -> type:
    """AsyncOpenAI instrumentada pelo Langfuse quando ele está ligado."""
    if langfuse is not None:
        from langfuse.openai import AsyncOpenAI
    else:
        from openai import AsyncOpenAI
    return AsyncOpenAI


__all__ = [
    "REDACTED",
    "backend",
    "client",
    "enabled",
    "flush",
    "langfuse",
    "mask",
    "only",
    "openai_client_class",
    "openai_kwargs",
    "span",
    "trace_context",
]
