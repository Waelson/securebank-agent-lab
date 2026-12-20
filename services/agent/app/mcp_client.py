"""Cliente MCP mínimo sobre Streamable HTTP (respostas JSON)."""

from __future__ import annotations

import itertools
from dataclasses import dataclass, field
from typing import Any

import httpx

from app import tracing

PROTOCOL_VERSION = "2025-06-18"
META_APPROVAL_ID = "securebank/approval_id"


class MCPError(Exception):
    """Erro de protocolo ou de transporte ao falar com o servidor MCP."""


@dataclass
class ToolResult:
    is_error: bool
    text: str
    structured: dict[str, Any] = field(default_factory=dict)

    @property
    def status(self) -> str:
        return str(self.structured.get("status", "error" if self.is_error else "ok"))


class MCPClient:
    """Uma instância por requisição do usuário: carrega os dois tokens."""

    def __init__(self, url: str, client: httpx.AsyncClient, user_token: str, actor_token: str, trace_id: str) -> None:
        self.url = url
        self.client = client
        self.headers = {
            "Authorization": f"Bearer {user_token}",
            "X-Actor-Token": actor_token,
            "X-Trace-Id": trace_id,
            "Accept": "application/json, text/event-stream",
            "MCP-Protocol-Version": PROTOCOL_VERSION,
        }
        self._ids = itertools.count(1)

    async def _rpc(self, method: str, params: dict[str, Any] | None = None) -> Any:
        payload = {"jsonrpc": "2.0", "id": next(self._ids), "method": method, "params": params or {}}
        try:
            resp = await self.client.post(self.url, json=payload, headers=self.headers, timeout=20)
        except httpx.HTTPError as exc:
            raise MCPError(f"servidor MCP indisponível: {exc}") from exc
        if resp.status_code == 401:
            raise MCPError("o servidor MCP recusou os tokens (401)")
        if resp.status_code != 200:
            raise MCPError(f"servidor MCP respondeu {resp.status_code}")
        body = resp.json()
        if "error" in body:
            raise MCPError(body["error"].get("message", "erro MCP"))
        return body.get("result")

    async def initialize(self) -> dict[str, Any]:
        result = await self._rpc(
            "initialize",
            {"protocolVersion": PROTOCOL_VERSION, "capabilities": {}, "clientInfo": {"name": "securebank-agent", "version": "0.1.0"}},
        )
        # Notificação: sem id, sem resposta.
        try:
            await self.client.post(self.url, json={"jsonrpc": "2.0", "method": "notifications/initialized"}, headers=self.headers, timeout=5)
        except httpx.HTTPError:
            pass
        return result

    @tracing.traceable(run_type="tool", name="mcp:tools/list", process_inputs=tracing.only())
    async def list_tools(self) -> list[dict[str, Any]]:
        result = await self._rpc("tools/list")
        return list(result.get("tools", []))

    async def call_tool(self, name: str, arguments: dict[str, Any], approval_id: str = "") -> ToolResult:
        # Um span por ferramenta, com o nome dela. Os headers (tokens) não
        # são entrada do span; só nome, argumentos e se havia aprovação.
        return await self._call_tool(name, arguments, approval_id, langsmith_extra={"name": f"mcp:{name}"})

    @tracing.traceable(
        run_type="tool",
        process_inputs=lambda i: {"tool": i.get("name"), "arguments": i.get("arguments"), "with_approval": bool(i.get("approval_id"))},
        process_outputs=lambda r: {"is_error": r.is_error, "status": r.status, "structured": r.structured},
    )
    async def _call_tool(self, name: str, arguments: dict[str, Any], approval_id: str = "") -> ToolResult:
        params: dict[str, Any] = {"name": name, "arguments": arguments}
        if approval_id:
            # Preenchido pelo código do agente, nunca pelo modelo.
            params["_meta"] = {META_APPROVAL_ID: approval_id}
        result = await self._rpc("tools/call", params)
        text = " ".join(c.get("text", "") for c in result.get("content", []) if c.get("type") == "text")
        return ToolResult(is_error=bool(result.get("isError")), text=text, structured=result.get("structuredContent") or {})
