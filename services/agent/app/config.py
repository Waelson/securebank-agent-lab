"""Configuração do agente, lida de variáveis de ambiente (arquivo .env na raiz)."""

from pydantic_settings import BaseSettings, SettingsConfigDict


class Settings(BaseSettings):
    model_config = SettingsConfigDict(env_file=".env", extra="ignore")

    openai_api_key: str = ""
    openai_model: str = "gpt-4o-mini"
    mcp_server_url: str = "http://mcp-server:8084"
    audit_url: str = "http://audit:8085"
    port: int = 8000


settings = Settings()
