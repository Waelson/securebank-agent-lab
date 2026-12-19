# Servidor MCP

Serviço em Go que fala o **Model Context Protocol** com o agente. Ele traduz o protocolo e repassa a execução ao gateway; não decide permissões.

## Responsabilidades

- Expor o endpoint MCP via **Streamable HTTP** (JSON-RPC 2.0) com `initialize`, `tools/list` e `tools/call`.
- Validar o token do usuário na entrada, para que ninguém use o MCP para contornar o gateway.
- Em `tools/list`, devolver o catálogo que o gateway filtrou pelos escopos do usuário.
- Em `tools/call`, repassar a chamada ao gateway com o token e o `trace_id`, e devolver o resultado (ou o 403 e a confirmação pendente) no formato MCP.

## Endpoints (planejados)

| Método | Rota | Descrição |
|---|---|---|
| GET | `/healthz` | Saúde do serviço (já disponível). |
| POST | `/mcp` | Endpoint MCP (JSON-RPC). |

## Configuração

| Variável | Padrão | Descrição |
|---|---|---|
| `PORT` | `8084` | Porta HTTP. |
| `GATEWAY_URL` | `http://tool-gateway:8083` | Gateway de ferramentas. |
| `AUTH_SERVER_URL` | `http://auth-server:8082` | Validação do token na entrada. |
| `AUDIT_URL` | `http://audit:8085` | Destino dos eventos de auditoria. |

## Como rodar

Com todo o laboratório:

```bash
docker compose up --build mcp-server
```

Só este serviço, fora do Docker (Go 1.24+):

```bash
cd services/mcp-server
PORT=8084 go run ./cmd/server
curl localhost:8084/healthz
```

O binário também aceita `-healthcheck`, usado pelo healthcheck do docker-compose (a imagem distroless não tem curl).
