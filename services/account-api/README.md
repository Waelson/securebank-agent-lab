# API de conta corrente (simulada)

Serviço em Go que representa o sistema do banco. Guarda contas e transações **fictícias** em memória e só responde a chamadas com um token válido emitido pelo servidor de autorização.

## Responsabilidades

- Expor saldo, extrato e transferência.
- Validar **de novo** cada token recebido, mesmo vindo do gateway: assinatura, emissor, expiração, escopo exigido e revogação. A API não confia em quem está na frente dela.
- Registrar cada chamada na auditoria com o `trace_id` recebido.

## Endpoints (planejados)

| Método | Rota | Escopo exigido | Descrição |
|---|---|---|---|
| GET | `/healthz` | nenhum | Saúde do serviço (já disponível). |
| GET | `/accounts/{id}/balance` | `saldo:read` | Saldo atual. |
| GET | `/accounts/{id}/statement` | `extrato:read` | Últimas transações. |
| POST | `/accounts/{id}/transfers` | `transferencia:write` | Cria uma transferência. |

O `id` da conta precisa ser igual ao `sub` do token; um agente nunca acessa a conta de outro usuário.

## Configuração

| Variável | Padrão | Descrição |
|---|---|---|
| `PORT` | `8081` | Porta HTTP. |
| `AUTH_SERVER_URL` | `http://auth-server:8082` | Onde buscar as chaves públicas (JWKS) e checar revogação. |
| `AUDIT_URL` | `http://audit:8085` | Destino dos eventos de auditoria. |

## Como rodar

Com todo o laboratório:

```bash
docker compose up --build account-api
```

Só este serviço, fora do Docker (Go 1.24+):

```bash
cd services/account-api
PORT=8081 go run ./cmd/server
curl localhost:8081/healthz
```

O binário também aceita `-healthcheck`, usado pelo healthcheck do docker-compose (a imagem distroless não tem curl).
