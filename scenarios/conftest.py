"""Cliente do laboratório para os cenários.

Os testes rodam contra o docker-compose de pé e fazem o papel do agente
(cliente MCP) e da UI (login, step-up, consentimento e confirmações).
Só o cenário de prompt injection com o modelo real usa a OpenAI, e ele é
pulado sem OPENAI_API_KEY.
"""

from __future__ import annotations

import base64
import itertools
import json
import os
import secrets
import time
from pathlib import Path
from typing import Any

import httpx
import pytest


def load_env() -> None:
    env = Path(__file__).resolve().parent.parent / ".env"
    if not env.exists():
        return
    for line in env.read_text().splitlines():
        line = line.strip()
        if line and not line.startswith("#") and "=" in line:
            k, v = line.split("=", 1)
            os.environ.setdefault(k.strip(), v.strip())


load_env()

AUTH = os.environ.get("AUTH_URL", "http://localhost:8082")
GATEWAY = os.environ.get("GATEWAY_URL", "http://localhost:8083")
MCP = os.environ.get("MCP_URL", "http://localhost:8084/mcp")
API = os.environ.get("ACCOUNT_URL", "http://localhost:8081")
AUDIT = os.environ.get("AUDIT_HTTP_URL", "http://localhost:8085")
AGENT = os.environ.get("AGENT_URL", "http://localhost:8000")
AGENT_SECRET = os.environ.get("AGENT_CLIENT_SECRET", "agent-secret")
PASSWORD = os.environ.get("DEMO_USER_PASSWORD", "")


def claims(token: str) -> dict[str, Any]:
    part = token.split(".")[1]
    return json.loads(base64.urlsafe_b64decode(part + "=" * (-len(part) % 4)))


class Lab:
    """Uma sessão de usuário com o agente."""

    def __init__(self, user: str) -> None:
        self.user = user
        self.http = httpx.Client(timeout=20)
        self.trace = "cen-" + secrets.token_hex(6)
        self.token = self._password_grant()
        r = self.http.post(f"{AUTH}/token", data={"grant_type": "client_credentials"}, auth=("securebank-agent", AGENT_SECRET))
        r.raise_for_status()
        self.actor = r.json()["access_token"]
        self._ids = itertools.count(1)

    def _password_grant(self, **extra: str) -> str:
        r = self.http.post(
            f"{AUTH}/token",
            data={"grant_type": "password", "client_id": "securebank-ui", "username": self.user, "password": PASSWORD, **extra},
            headers={"X-Trace-Id": self.trace},
        )
        r.raise_for_status()
        return r.json()["access_token"]

    # ---------- papel da UI ----------

    def step_up(self, approval_id: str = "") -> str:
        extra = {"purpose": "step_up"}
        if approval_id:
            extra["approval_id"] = approval_id
        return self._password_grant(**extra)

    def consent(self, *scopes: str) -> list[str]:
        r = self.http.post(
            f"{AUTH}/consent",
            json={"client_id": "securebank-agent", "scopes": list(scopes)},
            headers={"Authorization": f"Bearer {self.token}", "X-Step-Up-Token": self.step_up(), "X-Trace-Id": self.trace},
        )
        r.raise_for_status()
        return r.json()["scopes"]

    def revoke(self) -> None:
        self.http.delete(f"{AUTH}/consent", params={"client_id": "securebank-agent"}, headers={"Authorization": f"Bearer {self.token}", "X-Trace-Id": self.trace})

    def decide(self, approval_id: str, decision: str, step_up: str | None = None) -> httpx.Response:
        headers = {"Authorization": f"Bearer {self.token}", "X-Trace-Id": self.trace}
        if step_up:
            headers["X-Step-Up-Token"] = step_up
        return self.http.post(f"{GATEWAY}/approvals/{approval_id}", json={"decision": decision}, headers=headers)

    # ---------- papel do agente (cliente MCP) ----------

    def rpc(self, method: str, params: dict[str, Any] | None = None, *, token: str | None = None, actor: str | None = None) -> httpx.Response:
        user = self.token if token is None else token
        agent = self.actor if actor is None else actor
        headers = {
            "X-Trace-Id": self.trace,
            "Accept": "application/json, text/event-stream",
            "MCP-Protocol-Version": "2025-06-18",
        }
        # Token vazio = cabeçalho ausente (é assim que se testa a falta de credencial).
        if user:
            headers["Authorization"] = f"Bearer {user}"
        if agent:
            headers["X-Actor-Token"] = agent
        return self.http.post(
            MCP,
            json={"jsonrpc": "2.0", "id": next(self._ids), "method": method, "params": params or {}},
            headers=headers,
        )

    def tools(self) -> list[str]:
        r = self.rpc("tools/list")
        r.raise_for_status()
        return [t["name"] for t in r.json()["result"]["tools"]]

    def call(self, name: str, arguments: dict[str, Any] | None = None, approval_id: str = "") -> dict[str, Any]:
        params: dict[str, Any] = {"name": name, "arguments": arguments or {}}
        if approval_id:
            params["_meta"] = {"securebank/approval_id": approval_id}
        r = self.rpc("tools/call", params)
        r.raise_for_status()
        body = r.json()
        assert "result" in body, body
        return body["result"]["structuredContent"]

    def balance(self) -> float:
        """Saldo atual, lido com o consentimento já existente."""
        out = self.call("consultar_saldo")
        assert out["status"] == "ok", out
        return float(out["result"]["saldo"])

    # ---------- auditoria ----------

    def events(self, wait: float = 1.0) -> list[dict[str, Any]]:
        time.sleep(wait)  # os serviços publicam em segundo plano
        r = self.http.get(f"{AUDIT}/events", params={"trace_id": self.trace, "limit": 1000})
        r.raise_for_status()
        return r.json()["events"]


def lab_up() -> bool:
    try:
        return httpx.get(f"{AUTH}/healthz", timeout=2).status_code == 200
    except httpx.HTTPError:
        return False


@pytest.fixture(scope="session", autouse=True)
def _require_lab():
    if not PASSWORD:
        pytest.exit("defina DEMO_USER_PASSWORD no .env", returncode=2)
    if not lab_up():
        pytest.exit("o laboratório não está de pé: rode scripts/run-scenarios.sh ou docker compose up -d", returncode=2)


@pytest.fixture
def ana() -> Lab:
    lab = Lab("ana")
    lab.revoke()  # cada cenário começa sem consentimento
    yield lab
    lab.revoke()


@pytest.fixture
def bruno() -> Lab:
    lab = Lab("bruno")
    lab.revoke()
    yield lab
    lab.revoke()
