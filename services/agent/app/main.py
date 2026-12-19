"""Ponto de entrada HTTP do agente.

Casca inicial: expõe /healthz. O laço de raciocínio, o cliente MCP e a
chamada ao modelo da OpenAI entram nos próximos pull requests.
"""

from fastapi import FastAPI

from app.config import settings

app = FastAPI(title="SecureBank Agent", version="0.1.0")


@app.get("/healthz")
def healthz() -> dict[str, str | bool]:
    return {
        "status": "ok",
        "service": "agent",
        "openai_key_configured": bool(settings.openai_api_key),
    }
