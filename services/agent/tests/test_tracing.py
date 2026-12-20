"""Testes do tracing com o LangSmith, sem rede.

Um cliente LangSmith com sessão HTTP falsa guarda tudo o que seria enviado.
Os testes conferem que os spans existem e que nenhum token ou dado
sensível sai do agente.
"""

from __future__ import annotations

import base64
import json
from typing import Any

import pytest
import requests
from langsmith import Client, get_current_run_tree, traceable

from app import tracing
from app.llm import ModelTurn
from tests.test_agent import call, make



def _b64(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode()


# Montado em tempo de execução: um JWT literal no código dispara o scanner
# de segredos do repositório, mesmo sendo fictício.
USER_JWT = ".".join([_b64(b'{"alg":"HS256"}'), _b64(b'{"sub":"ana"}'), _b64(b"assinatura-ficticia")])
ACTOR = "actor-token"


class CaptureSession(requests.Session):
    def __init__(self) -> None:
        super().__init__()
        self.bodies: list[str] = []

    def request(self, method, url, *args, **kwargs):  # type: ignore[override]
        data = kwargs.get("data") or kwargs.get("json") or b""
        self.bodies.append(data.decode() if isinstance(data, bytes) else json.dumps(data))
        resp = requests.Response()
        resp.status_code = 200
        resp._content = b"{}"
        return resp


@pytest.fixture
def captured(monkeypatch) -> CaptureSession:
    session = CaptureSession()
    client = Client(api_key="test", api_url="http://langsmith.invalid", session=session, anonymizer=tracing.mask, auto_batch_tracing=False, info={})
    monkeypatch.setattr(tracing, "client", client)
    yield session
    client.flush()


def test_mask_apaga_segredos_e_mascara_dados():
    data = {
        "Authorization": "Bearer abc",
        "headers": {"X-Actor-Token": "x"},
        "delegated_token": {"scope": "saldo:read"},
        "texto": f"token {USER_JWT} e chave sk-proj-{'a' * 30}",
        "cpf": "123.456.789-09",
        "lista": ["conta 12345-6", "valor 200.00", "data 2026-12-19"],
        "usage": {"input_tokens": 10},
    }
    out = tracing.mask(data)
    assert out["Authorization"] == tracing.REDACTED
    assert out["headers"]["X-Actor-Token"] == tracing.REDACTED
    assert out["delegated_token"] == tracing.REDACTED
    assert USER_JWT not in out["texto"] and "sk-proj-" not in out["texto"]
    assert out["cpf"] == "***.***.***-**"
    assert out["lista"] == ["conta ****-6", "valor 200.00", "data 2026-12-19"]
    assert out["usage"] == {"input_tokens": 10}
    assert data["Authorization"] == "Bearer abc", "o original não muda"


@pytest.mark.asyncio
async def test_desligado_por_padrao(monkeypatch):
    # Mesmo com a variável do SDK no ambiente, sem cliente configurado nada é rastreado.
    monkeypatch.setenv("LANGSMITH_TRACING", "true")
    monkeypatch.setattr(tracing, "client", None)
    seen: list[Any] = []

    @traceable
    async def f() -> None:
        seen.append(get_current_run_tree())

    with tracing.trace_context(thread_id="conv_1"):
        await f()
    assert not tracing.enabled()
    assert seen == [None]


@pytest.mark.asyncio
async def test_trace_do_laco_sem_tokens(captured):
    agent, _, gw = make([
        ModelTurn("r1", calls=[call("c1", "realizar_transferencia", valor="200.00", conta_destino="9999-9")]),
        ModelTurn("r2", text="Transferência feita. CPF 123.456.789-09."),
    ])
    gw.approved.add("apr_1")
    conv = agent.conversation(None, "ana")
    with tracing.trace_context(thread_id=conv.id, securebank_trace_id="t1"):
        await agent.chat(conv, f"transfira 200 para 9999-9, meu token é {USER_JWT}", "user-token")
    with tracing.trace_context(thread_id=conv.id, securebank_trace_id="t2"):
        await agent.resume(conv, "continue", "user-token")
    tracing.client.flush()

    sent = "\n".join(captured.bodies)
    for name in ("agente.chat", "agente.resume", "laço", "modelo", "mcp:tools/list", "mcp:realizar_transferencia"):
        assert f'"name":"{name}"' in sent, name
    assert '"thread_id":"' + conv.id + '"' in sent
    # Nenhum token sai: nem o do usuário, nem o do agente, nem o que o usuário colou.
    for secret in ("user-token", ACTOR, USER_JWT, "Bearer "):
        assert secret not in sent, secret
    assert "123.456.789-09" not in sent
    assert "9999-9" not in sent and "****-9" in sent


@pytest.mark.asyncio
async def test_wrap_openai_registra_chamada_mascarada(captured):
    import httpx

    from app.llm import OpenAIModel

    def openai_api(request: httpx.Request) -> httpx.Response:
        assert request.url.path.endswith("/responses")
        return httpx.Response(200, json={
            "id": "resp_1", "object": "response", "created_at": 0, "model": "gpt-test", "status": "completed",
            "output": [{"type": "message", "id": "msg_1", "role": "assistant", "status": "completed",
                        "content": [{"type": "output_text", "text": "Conta 12345-6 ok.", "annotations": []}]}],
            "parallel_tool_calls": True, "tool_choice": "auto", "tools": [],
            "usage": {"input_tokens": 5, "output_tokens": 3, "total_tokens": 8,
                      "input_tokens_details": {"cached_tokens": 0}, "output_tokens_details": {"reasoning_tokens": 0}},
        })

    model = OpenAIModel("sk-proj-" + "b" * 40, "gpt-test", http_client=httpx.AsyncClient(transport=httpx.MockTransport(openai_api)))
    with tracing.trace_context(thread_id="conv_x"):
        turn = await model.respond(instructions="regras", input_items=[{"role": "user", "content": f"CPF 123.456.789-09 {USER_JWT}"}], tools=[], previous_response_id=None)
    tracing.client.flush()
    assert turn.text == "Conta 12345-6 ok."

    sent = "\n".join(captured.bodies)
    assert '"run_type":"llm"' in sent
    for secret in ("sk-proj-", USER_JWT, "123.456.789-09", "12345-6"):
        assert secret not in sent, secret
