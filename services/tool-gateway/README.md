# Gateway de ferramentas

Serviço em Go que é o **ponto de decisão** do laboratório. Toda ferramenta que o agente executa passa por aqui antes de chegar à API de conta.

## Pipeline de uma chamada

1. **Autenticação:** valida o token do usuário que veio pelo MCP.
2. **Mapeamento ferramenta para escopo:**

   | Ferramenta | Escopo | Tipo |
   |---|---|---|
   | `consultar_saldo` | `saldo:read` | leitura |
   | `consultar_extrato` | `extrato:read` | leitura |
   | `realizar_transferencia` | `transferencia:write` | escrita |

3. **Política:** o escopo precisa estar no consentimento. Se não estiver, responde **403** com o escopo faltante, para a UI pedir aprovação just-in-time.
4. **Limites:** transferência acima de `TRANSFER_LIMIT_BRL` é negada sem chamar a API.
5. **Confirmação humana:** operações de escrita ficam pendentes até o usuário aprovar na UI.
6. **Token exchange** no servidor de autorização, obtendo um token reduzido só com o escopo da ferramenta.
7. **Chamada à API** de conta com o token reduzido.
8. **Mascaramento** da resposta (por exemplo número de conta e documento) antes de voltar ao modelo.
9. **Auditoria** de cada decisão: permitido, negado, pendente, motivo.

## Endpoints (planejados)

| Método | Rota | Descrição |
|---|---|---|
| GET | `/healthz` | Saúde do serviço (já disponível). |
| GET | `/tools` | Catálogo filtrado pelos escopos do token. |
| POST | `/tools/{name}/invoke` | Executa uma ferramenta pelo pipeline acima. |
| GET | `/approvals` | Confirmações pendentes. |
| POST | `/approvals/{id}` | Aprova ou rejeita uma confirmação. |

## Configuração

| Variável | Padrão | Descrição |
|---|---|---|
| `PORT` | `8083` | Porta HTTP. |
| `AUTH_SERVER_URL` | `http://auth-server:8082` | Token exchange e validação. |
| `ACCOUNT_API_URL` | `http://account-api:8081` | API de conta corrente. |
| `TRANSFER_LIMIT_BRL` | `1000` | Limite por transferência. |
| `AUDIT_URL` | `http://audit:8085` | Destino dos eventos de auditoria. |

## Como rodar

Com todo o laboratório:

```bash
docker compose up --build tool-gateway
```

Só este serviço, fora do Docker (Go 1.24+):

```bash
cd services/tool-gateway
PORT=8083 go run ./cmd/server
curl localhost:8083/healthz
```

O binário também aceita `-healthcheck`, usado pelo healthcheck do docker-compose (a imagem distroless não tem curl).
