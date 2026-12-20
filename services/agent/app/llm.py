"""Interface com o modelo. A implementação real usa a Responses API da OpenAI."""

from __future__ import annotations

import json
from dataclasses import dataclass, field
from typing import Any, Protocol

from app import tracing


@dataclass
class FunctionCall:
    call_id: str
    name: str
    arguments: dict[str, Any]
    raw_arguments: str = ""


@dataclass
class ModelTurn:
    response_id: str
    text: str = ""
    calls: list[FunctionCall] = field(default_factory=list)


class Model(Protocol):
    name: str

    async def respond(
        self,
        *,
        instructions: str,
        input_items: list[dict[str, Any]],
        tools: list[dict[str, Any]],
        previous_response_id: str | None,
    ) -> ModelTurn: ...


def to_openai_tool(tool: dict[str, Any]) -> dict[str, Any]:
    """Converte uma ferramenta MCP em uma function tool da OpenAI."""
    meta = tool.get("_meta") or {}
    description = tool.get("description", "")
    if meta.get("securebank/requires_confirmation"):
        description += " Esta operação sempre pede confirmação ao usuário antes de executar."
    schema = tool.get("inputSchema") or {"type": "object", "properties": {}}
    return {"type": "function", "name": tool["name"], "description": description, "parameters": schema, "strict": False}


class OpenAIModel:
    """Modelo da OpenAI pela Responses API, encadeando por previous_response_id."""

    def __init__(self, api_key: str, model: str, http_client: Any = None) -> None:
        # Com o Langfuse ligado, a classe vem de langfuse.openai e cada chamada
        # vira uma observação "generation" (prompt, resposta e uso de tokens),
        # mascarada pelo cliente do Langfuse.
        AsyncOpenAI = tracing.openai_client_class()

        self.client = AsyncOpenAI(api_key=api_key, http_client=http_client)
        if tracing.backend() == "langsmith":
            # Registra cada chamada à OpenAI (prompt, ferramentas, uso de tokens)
            # como um span "llm", passando pela mesma máscara dos demais.
            from langsmith.wrappers import wrap_openai

            self.client = wrap_openai(self.client, tracing_extra={"client": tracing.client})
        self.name = model

    async def respond(self, *, instructions, input_items, tools, previous_response_id) -> ModelTurn:
        kwargs: dict[str, Any] = {"model": self.name, "instructions": instructions, "input": input_items, "tools": tools}
        if previous_response_id:
            kwargs["previous_response_id"] = previous_response_id
        kwargs.update(tracing.openai_kwargs())
        resp = await self.client.responses.create(**kwargs)
        calls: list[FunctionCall] = []
        for item in resp.output:
            if getattr(item, "type", "") == "function_call":
                try:
                    args = json.loads(item.arguments or "{}")
                except json.JSONDecodeError:
                    args = {}
                calls.append(FunctionCall(call_id=item.call_id, name=item.name, arguments=args, raw_arguments=item.arguments or ""))
        return ModelTurn(response_id=resp.id, text=resp.output_text or "", calls=calls)
