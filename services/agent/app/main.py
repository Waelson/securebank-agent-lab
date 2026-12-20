"""API HTTP do agente.

A UI envia a mensagem do usuário com o token dele. O agente obtém o próprio
token (actor token), fala com o servidor MCP levando os dois, e devolve a
resposta ou um pedido de aprovação para a UI resolver com o usuário.
"""

from __future__ import annotations

import base64
import json
import logging
from contextlib import asynccontextmanager
from dataclasses import asdict
from typing import Any

import httpx
from fastapi import Depends, FastAPI, Header, HTTPException
from pydantic import BaseModel, Field

from app import tracing
from app.actor import ActorTokenProvider
from app.agent import Agent, ConversationForbidden, ConversationNotFound, NothingPending, TurnResult, new_trace
from app.audit import Audit
from app.config import settings
from app.llm import OpenAIModel
from app.mcp_client import MCPClient, MCPError

logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s %(message)s")


class ChatRequest(BaseModel):
    message: str = Field(min_length=1, max_length=2000)
    conversation_id: str | None = None


class ResumeRequest(BaseModel):
    decision: str = Field(pattern="^(continue|cancel)$")


def build_agent(http: httpx.AsyncClient) -> Agent | None:
    if not settings.openai_api_key:
        return None
    actor = ActorTokenProvider(settings.auth_server_url, settings.agent_client_id, settings.agent_client_secret, http)

    async def mcp_factory(user_token: str, trace: str) -> MCPClient:
        return MCPClient(settings.mcp_server_url, http, user_token, await actor.get(), trace)

    return Agent(OpenAIModel(settings.openai_api_key, settings.openai_model), mcp_factory, Audit(settings.audit_url, http), settings.max_steps)


@asynccontextmanager
async def lifespan(app: FastAPI):
    async with httpx.AsyncClient(timeout=30) as http:
        if getattr(app.state, "agent", None) is None:
            app.state.agent = build_agent(http)
        yield
    # Envia o que ainda estiver na fila do tracing antes de sair.
    tracing.flush()


app = FastAPI(title="SecureBank Agent", version="0.2.0", lifespan=lifespan)


def get_agent() -> Agent:
    agent = getattr(app.state, "agent", None)
    if agent is None:
        raise HTTPException(503, "OPENAI_API_KEY não configurada: preencha o .env e reinicie o agente.")
    return agent


def user_token(authorization: str = Header(default="")) -> str:
    scheme, _, token = authorization.partition(" ")
    if scheme.lower() != "bearer" or not token:
        raise HTTPException(401, "envie o token do usuário em Authorization: Bearer")
    return token


def trace_id(x_trace_id: str = Header(default="")) -> str:
    """A UI pode mandar o próprio trace, para seguir a conversa no painel."""
    t = x_trace_id.strip()
    return t if 0 < len(t) <= 64 and t.replace("-", "").isalnum() else ""


def token_sub(token: str) -> str:
    """Lê o sub sem validar: só para amarrar a conversa ao usuário. Quem
    valida o token de verdade são o MCP e o gateway."""
    try:
        payload = token.split(".")[1]
        payload += "=" * (-len(payload) % 4)
        return str(json.loads(base64.urlsafe_b64decode(payload))["sub"])
    except (IndexError, ValueError, KeyError) as exc:
        raise HTTPException(401, "token malformado") from exc


def serialize(r: TurnResult) -> dict[str, Any]:
    return {
        "conversation_id": r.conversation_id,
        "trace_id": r.trace_id,
        "reply": r.reply,
        "pending": r.pending,
        "steps": [asdict(s) for s in r.steps],
    }


@app.get("/healthz")
def healthz() -> dict[str, Any]:
    return {"status": "ok", "service": "agent", "model": settings.openai_model, "openai_key_configured": bool(settings.openai_api_key), "tracing": tracing.backend(), "langsmith_tracing": tracing.backend() == "langsmith"}


@app.post("/chat")
async def chat(req: ChatRequest, token: str = Depends(user_token), trace: str = Depends(trace_id), agent: Agent = Depends(get_agent)) -> dict[str, Any]:
    try:
        conv = agent.conversation(req.conversation_id, token_sub(token))
        trace = trace or new_trace()
        with tracing.trace_context(thread_id=conv.id, securebank_trace_id=trace):
            return serialize(await agent.chat(conv, req.message, token, trace))
    except ConversationNotFound as exc:
        raise HTTPException(404, str(exc)) from exc
    except ConversationForbidden as exc:
        raise HTTPException(403, str(exc)) from exc
    except MCPError as exc:
        raise HTTPException(502, str(exc)) from exc


@app.post("/chat/{conversation_id}/resume")
async def resume(conversation_id: str, req: ResumeRequest, token: str = Depends(user_token), trace: str = Depends(trace_id), agent: Agent = Depends(get_agent)) -> dict[str, Any]:
    try:
        conv = agent.conversation(conversation_id, token_sub(token))
        trace = trace or new_trace()
        with tracing.trace_context(thread_id=conv.id, securebank_trace_id=trace):
            return serialize(await agent.resume(conv, req.decision, token, trace))
    except ConversationNotFound as exc:
        raise HTTPException(404, str(exc)) from exc
    except ConversationForbidden as exc:
        raise HTTPException(403, str(exc)) from exc
    except NothingPending as exc:
        raise HTTPException(409, str(exc)) from exc
    except MCPError as exc:
        raise HTTPException(502, str(exc)) from exc
