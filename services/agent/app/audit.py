"""Publica eventos do agente na auditoria, sem bloquear a conversa."""

from __future__ import annotations

import asyncio
import logging
from datetime import datetime, timezone
from typing import Any

import httpx

log = logging.getLogger("agent.audit")


class Audit:
    def __init__(self, url: str, client: httpx.AsyncClient | None = None) -> None:
        self.url = url.rstrip("/")
        self.client = client
        self._tasks: set[asyncio.Task] = set()

    def emit(self, trace_id: str, type_: str, *, target: str = "", decision: str = "", detail: dict[str, Any] | None = None) -> None:
        event = {
            "ts": datetime.now(timezone.utc).isoformat(),
            "trace_id": trace_id,
            "source": "agent",
            "target": target or None,
            "type": type_,
            "decision": decision or None,
            "detail": detail or {},
        }
        event = {k: v for k, v in event.items() if v is not None}
        log.info("audit %s", event)
        if not self.url or self.client is None:
            return
        task = asyncio.create_task(self._send(event))
        self._tasks.add(task)
        task.add_done_callback(self._tasks.discard)

    async def _send(self, event: dict[str, Any]) -> None:
        try:
            await self.client.post(f"{self.url}/events", json=event, timeout=2)
        except httpx.HTTPError:
            pass
