"""Observabilidade com o LangSmith.

O tracing é opcional e fica desligado por padrão. Quando ligado
(LANGSMITH_TRACING=true e LANGSMITH_API_KEY preenchida), cada mensagem do
usuário vira um trace com o laço do agente, as chamadas ao modelo e as
chamadas de ferramenta MCP.

Regra de segurança: nada sai para o LangSmith sem passar por `mask`. Ela
apaga tokens e segredos pelo nome do campo, troca JWTs e chaves por um
marcador onde quer que apareçam e mascara CPF e números de conta que tenham
escapado do gateway. Além disso, as funções rastreadas escolhem o que
registram (`only`), então o token do usuário, o actor token e os headers
nunca chegam a ser entradas de um span.
"""

from __future__ import annotations

import logging
import re
from contextlib import contextmanager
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
    "secret",
    "cookie",
    "set_cookie",
}

_JWT = re.compile(r"\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*")
_BEARER = re.compile(r"(?i)\bbearer\s+[A-Za-z0-9._~+/=-]+")
_CPF = re.compile(r"\b\d{3}\.?\d{3}\.?\d{3}-?\d{2}\b")
# Conta no formato do laboratório (1234-5 ou 12345-6): mantém só o dígito final.
_CONTA = re.compile(r"\b\d{4,}-\d\b")


def _norm(key: str) -> str:
    return key.lower().replace("-", "_")


def _mask_str(value: str) -> str:
    value = _JWT.sub(REDACTED, value)
    value = _BEARER.sub("Bearer " + REDACTED, value)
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
    return value


def only(*keys: str) -> Callable[[dict[str, Any]], dict[str, Any]]:
    """process_inputs que registra só os argumentos listados."""

    def pick(inputs: dict[str, Any]) -> dict[str, Any]:
        return {k: inputs[k] for k in keys if k in inputs}

    return pick


def _build_client() -> Client | None:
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


client: Client | None = _build_client()


def enabled() -> bool:
    return client is not None


@contextmanager
def trace_context(**metadata: Any) -> Iterator[None]:
    """Liga ou desliga o tracing para uma requisição.

    Desligado, nada é enviado mesmo que haja variáveis LANGSMITH_* no
    ambiente. Ligado, usa o cliente com máscara e o projeto configurado.
    """
    if client is None:
        with tracing_context(enabled=False):
            yield
        return
    with tracing_context(enabled=True, client=client, project_name=settings.langsmith_project, metadata=mask(metadata)):
        yield


__all__ = ["REDACTED", "client", "enabled", "mask", "only", "trace_context", "traceable"]
