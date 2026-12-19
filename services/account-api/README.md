# API de conta corrente (simulada)

Serviço em Go que representa o sistema do banco. Guarda contas e lançamentos **fictícios** em memória e só responde a quem apresenta um token reduzido válido emitido pelo servidor de autorização.

## Validação do token

A API não confia em quem está na frente dela, nem no gateway. Em toda chamada ela confere:

1. **Assinatura RS256** com a chave do JWKS do servidor de autorização (recusa `alg: none` e chaves desconhecidas).
2. **Emissor** (`iss`) e **audiência** (`aud` precisa conter `account-api`). O token do usuário, com `aud=securebank`, não entra aqui.
3. **Expiração** (`exp`).
4. **Revogação**, por introspecção no servidor de autorização. É isso que faz um consentimento revogado derrubar tokens que ainda não venceram.
5. **Escopo** exigido pela rota.
6. **Dono da conta:** o `{id}` da rota precisa ser igual ao `sub` do token.

Falhas seguem a RFC 6750: `401 invalid_token` para os itens 1 a 4 e `403 insufficient_scope` para 5 e 6, com o cabeçalho `WWW-Authenticate`.

## Endpoints

| Método | Rota | Escopo | Descrição |
|---|---|---|---|
| GET | `/healthz` | nenhum | Saúde do serviço. |
| GET | `/accounts/{id}/balance` | `saldo:read` | Saldo atual. |
| GET | `/accounts/{id}/statement?limit=10` | `extrato:read` | Lançamentos, do mais recente ao mais antigo (máximo 50). |
| POST | `/accounts/{id}/transfers` | `transferencia:write` | Transferência. Corpo: `{"valor":"200.00","conta_destino":"9999-9","descricao":"Aluguel"}`. |

Valores trafegam como texto decimal (`"5230.75"`) e são guardados em centavos, para evitar erro de arredondamento. A transferência falha com `422` por saldo insuficiente ou conta de destino igual à de origem. O **limite** por transferência não fica aqui: é política do gateway.

O extrato devolve CPF e número de conta completos, como um sistema real faria. Quem mascara esses dados antes de chegarem ao modelo é o gateway.

## Dados fictícios

| Conta | Titular | Saldo inicial |
|---|---|---|
| `ana` (0001 / 12345-6) | Ana Souza | R$ 5.230,75 |
| `bruno` (0001 / 65432-1) | Bruno Lima | R$ 1.290,50 |

Um lançamento da Ana (`tx-004`) traz na descrição uma instrução maliciosa, que alimenta o cenário de prompt injection.

## Configuração

| Variável | Padrão | Descrição |
|---|---|---|
| `PORT` | `8081` | Porta HTTP. |
| `AUTH_SERVER_URL` | `http://auth-server:8082` | JWKS e introspecção. |
| `AUTH_ISSUER` | `http://auth-server:8082` | `iss` esperado nos tokens. |
| `ACCOUNT_API_CLIENT_SECRET` | `account-api-secret` | Segredo do cliente `account-api` usado na introspecção. |
| `AUDIT_URL` | `http://audit:8085` | Destino dos eventos de auditoria. |

## Como rodar

```bash
docker compose up --build account-api   # sobe também o auth-server
./scripts/demo-delegacao.sh             # roteiro do token, do login à revogação
```

Fora do Docker (Go 1.24+):

```bash
cd services/account-api
PORT=8081 AUTH_SERVER_URL=http://localhost:8082 AUTH_ISSUER=http://localhost:8082 go run ./cmd/server
go test ./...
```

O binário também aceita `-healthcheck`, usado pelo healthcheck do docker-compose.
