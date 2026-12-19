# Auditoria

Serviço em Go que recebe os eventos de todos os componentes, grava em um log estruturado (JSONL) e os transmite ao vivo para a UI por Server-Sent Events.

## Formato do evento

```json
{
  "id": 42,
  "ts": "2026-12-19T20:40:00Z",
  "trace_id": "4f1c9a...",
  "source": "tool-gateway",
  "target": "auth-server",
  "type": "token_exchange",
  "decision": "allowed",
  "detail": { "tool": "consultar_saldo", "token": { "sub": "ana", "act": { "sub": "securebank-agent" }, "scope": "saldo:read" } }
}
```

- `id` e `ts` são preenchidos aqui se faltarem.
- `source` e `type` são obrigatórios; `target` permite à UI desenhar a seta entre os componentes.
- `decision` é `allowed`, `denied` ou `pending`.
- `trace_id` é o mesmo em todos os serviços de uma requisição, propagado pelo cabeçalho `X-Trace-Id`. A UI cria um por mensagem e filtra o painel por eles.
- `detail` nunca leva tokens: os serviços enviam só claims e decisões.

## Quem publica o quê

| Serviço | Eventos |
|---|---|
| agent | `chat_message`, `mcp_tools_list`, `model_request`, `model_response`, `mcp_call`, `mcp_result`, `awaiting_user`, `pending_cancelled` |
| mcp-server | `mcp_request` |
| tool-gateway | `tools_list`, `tool_invoke`, `policy`, `confirmation_required`, `confirmation`, `token_exchange`, `delegated_token_expired`, `api_call`, `masking`, `tool_result` |
| auth-server | `login`, `step_up`, `actor_token`, `consent_granted`, `consent_revoked`, `token_exchange`, `token_revoked`, `introspect` |
| account-api | `api_request`, `transfer` |

## Endpoints

| Método | Rota | Descrição |
|---|---|---|
| GET | `/healthz` | Saúde do serviço. |
| POST | `/events` | Recebe um evento (até 64 KB). Responde `201` com o `id`. |
| GET | `/events?trace_id=&after=&limit=` | Consulta os eventos em memória (os 5.000 mais recentes). |
| GET | `/events/stream?trace_id=&replay=` | Stream SSE (`event: audit`). `replay=N` repete os últimos N; o cabeçalho `Last-Event-ID` retoma de onde o navegador parou. Envia `: ping` a cada 15 s. |

`POST /events` não tem autenticação: só os serviços da rede interna do docker-compose o alcançam. O nginx da UI repassa apenas `GET` para `/api/audit/`.

## Configuração

| Variável | Padrão | Descrição |
|---|---|---|
| `PORT` | `8085` | Porta HTTP. |
| `AUDIT_LOG_PATH` | `/data/audit.jsonl` | Arquivo do log (volume `audit-data` no compose). Vazio desliga o arquivo. |

## Como rodar

```bash
docker compose up --build audit
curl -N 'localhost:8085/events/stream?replay=20'
```

Para ler o arquivo completo:

```bash
docker compose cp audit:/data/audit.jsonl - | tar xO | jq -c '{type, source, decision}'
```

Fora do Docker (Go 1.24+):

```bash
cd services/audit
go test ./...
PORT=8085 AUDIT_LOG_PATH=/tmp/audit.jsonl go run ./cmd/server
```
