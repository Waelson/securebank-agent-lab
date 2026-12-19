# Auditoria

Serviço em Go que recebe os eventos de todos os componentes, grava em um log estruturado (JSONL) e os transmite ao vivo para a UI.

## Formato do evento (planejado)

```json
{
  "ts": "2026-12-19T20:40:00Z",
  "trace_id": "4f1c...",
  "source": "tool-gateway",
  "target": "auth-server",
  "type": "token_exchange",
  "decision": "allowed",
  "detail": { "scope": "saldo:read", "ttl": 60 }
}
```

`source` e `target` permitem à UI desenhar a seta entre os componentes; `decision` pode ser `allowed`, `denied` ou `pending`.

## Endpoints (planejados)

| Método | Rota | Descrição |
|---|---|---|
| GET | `/healthz` | Saúde do serviço (já disponível). |
| POST | `/events` | Recebe um evento. |
| GET | `/events?trace_id=` | Consulta eventos gravados. |
| GET | `/events/stream` | Stream SSE para o painel ao vivo. |

## Configuração

| Variável | Padrão | Descrição |
|---|---|---|
| `PORT` | `8085` | Porta HTTP. |
| `AUDIT_LOG_PATH` | `/data/audit.jsonl` | Arquivo do log (volume `audit-data` no compose). |

## Como rodar

Com todo o laboratório:

```bash
docker compose up --build audit
```

Só este serviço, fora do Docker (Go 1.24+):

```bash
cd services/audit
PORT=8085 go run ./cmd/server
curl localhost:8085/healthz
```

O binário também aceita `-healthcheck`, usado pelo healthcheck do docker-compose (a imagem distroless não tem curl).
