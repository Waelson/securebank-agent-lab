"""Testes do tracing com o Langfuse, sem rede.

O cliente do Langfuse recebe um exportador OpenTelemetry em memória no lugar
do envio HTTP. Os testes conferem que as observações existem, com os tipos
certos, e que nenhum token ou dado sensível sai do agente.
"""

from __future__ import annotations

import json
import secrets
from typing import Any

import httpx
import pytest
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import SimpleSpanProcessor
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter

from app import tracing
from app.llm import ModelTurn
from tests.test_agent import call, make
from tests.test_tracing import USER_JWT


class Captured:
    def __init__(self, exporter: InMemorySpanExporter) -> None:
        self.exporter = exporter

    def spans(self) -> list[Any]:
        tracing.flush()
        return list(self.exporter.get_finished_spans())

    def by_name(self) -> dict[str, Any]:
        return {s.name: s for s in self.spans()}

    def dump(self) -> str:
        return "\n".join(json.dumps({"name": s.name, "attributes": dict(s.attributes or {})}, ensure_ascii=False, default=str) for s in self.spans())


@pytest.fixture
def captured(monkeypatch) -> Captured:
    from langfuse import Langfuse

    exporter = InMemorySpanExporter()
    provider = TracerProvider()
    # Chave pública única por teste: o SDK guarda um cliente por chave.
    lf = Langfuse(
        public_key="pk-lf-test-" + secrets.token_hex(4),
        secret_key="sk-lf-test-" + secrets.token_hex(4),
        base_url="http://langfuse.invalid",
        tracer_provider=provider,
        span_exporter=exporter,
        mask=tracing._langfuse_mask,
        flush_at=1,
    )
    monkeypatch.setattr(tracing, "langfuse", lf)
    monkeypatch.setattr(tracing, "client", None)
    yield Captured(exporter)
    lf.shutdown()


def attr(span: Any, key: str) -> Any:
    value = (span.attributes or {}).get(key)
    return json.loads(value) if isinstance(value, str) and value[:1] in "{[\"" else value


def test_backend_desligado_por_padrao():
    assert tracing.backend() == "off"
    assert not tracing.enabled()


@pytest.mark.asyncio
async def test_trace_do_laco_no_langfuse_sem_tokens(captured):
    assert tracing.backend() == "langfuse"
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

    spans = captured.by_name()
    for name in ("agente.chat", "agente.resume", "laço", "modelo", "mcp:tools/list", "mcp:realizar_transferencia"):
        assert name in spans, name
    assert attr(spans["mcp:realizar_transferencia"], "langfuse.observation.type") == "tool"
    assert attr(spans["agente.chat"], "langfuse.observation.type") == "chain"
    # A conversa inteira fica na mesma sessão do Langfuse.
    assert attr(spans["agente.chat"], "session.id") == conv.id
    assert attr(spans["agente.resume"], "session.id") == conv.id
    # O laço é filho do span da mensagem.
    assert spans["laço"].parent is not None

    sent = captured.dump()
    for secret in ("user-token", "actor-token", USER_JWT, "Bearer "):
        assert secret not in sent, secret
    assert "123.456.789-09" not in sent
    assert "9999-9" not in sent and "****-9" in sent


@pytest.mark.asyncio
async def test_erro_de_ferramenta_marca_o_span(captured):
    from app.mcp_client import MCPClient, MCPError

    def mcp(request: httpx.Request) -> httpx.Response:
        return httpx.Response(401)

    client = MCPClient("http://mcp.invalid/mcp", httpx.AsyncClient(transport=httpx.MockTransport(mcp)), "user-token", "actor-token", "t1")
    with pytest.raises(MCPError):
        await client.call_tool("consultar_saldo", {})
    span = captured.by_name()["mcp:consultar_saldo"]
    assert attr(span, "langfuse.observation.level") == "ERROR"
    assert "user-token" not in captured.dump()


@pytest.mark.asyncio
async def test_openai_vira_generation_mascarada(captured):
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
    assert turn.text == "Conta 12345-6 ok."

    generations = [s for s in captured.spans() if attr(s, "langfuse.observation.type") == "generation"]
    assert generations, captured.dump()
    gen = generations[0]
    assert attr(gen, "langfuse.observation.model.name") == "gpt-test"
    assert attr(gen, "session.id") == "conv_x"
    sent = captured.dump()
    assert "regras" in sent, "o prompt aparece, mascarado"
    for secret in ("sk-proj-", USER_JWT, "123.456.789-09", "12345-6"):
        assert secret not in sent, secret
