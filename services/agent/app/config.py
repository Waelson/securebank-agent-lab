"""Configuração do agente, lida de variáveis de ambiente (arquivo .env na raiz)."""

from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    model_config = SettingsConfigDict(env_file=".env", extra="ignore")

    openai_api_key: str = ""
    openai_model: str = "gpt-6-luna"
    mcp_server_url: str = "http://mcp-server:8084/mcp"
    auth_server_url: str = "http://auth-server:8082"
    agent_client_id: str = "securebank-agent"
    agent_client_secret: str = "agent-secret"
    audit_url: str = "http://audit:8085"
    max_steps: int = 6
    port: int = 8000

    # Langfuse (opcional, self-hosted no docker-compose). Desligado por padrão.
    langfuse_tracing: bool = False
    langfuse_public_key: str = ""
    langfuse_secret_key: str = ""
    langfuse_base_url: str = "http://langfuse-web:3000"
    langfuse_environment: str = "lab"

    # LangSmith (opcional, alternativa na nuvem). Desligado por padrão.
    langsmith_tracing: bool = False
    langsmith_api_key: str = ""
    langsmith_project: str = "securebank-agent"
    langsmith_endpoint: str = ""


settings = Settings()
