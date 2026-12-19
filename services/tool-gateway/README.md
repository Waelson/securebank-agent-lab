# Gateway de ferramentas

Serviço em Go que é o **ponto de decisão** do laboratório. Toda ferramenta que o agente executa passa por aqui antes de chegar à API de conta. O servidor MCP só repassa as chamadas.

## Quem chama e com o quê

Toda requisição de ferramenta traz dois tokens, ambos validados (assinatura, emissor, audiência, tipo e introspecção para ver revogação):

| Cabeçalho | Token | Quem é |
|---|---|---|
| `Authorization: Bearer` | token do usuário (`token_use=user`) | `sub`, de quem é a conta |
| `X-Actor-Token` | token do agente (`token_use=actor`) | `act`, quem age em nome do usuário |

## Ferramentas

| Ferramenta | Escopo | Tipo | Argumentos |
|---|---|---|---|
| `consultar_saldo` | `saldo:read` | leitura | nenhum |
| `consultar_extrato` | `extrato:read` | leitura | `limite` (1 a 50, padrão 10) |
| `realizar_transferencia` | `transferencia:write` | escrita | `valor` (`"200.00"`), `conta_destino`, `descricao` opcional |

O catálogo (`GET /tools`) só mostra as ferramentas cujo escopo o usuário **possui**. O consentimento é conferido na execução, para que uma ferramenta ainda não consentida gere o pedido de aprovação just-in-time.

## Pipeline de uma chamada

1. **Autenticação** dos dois tokens. Falha: `401 unauthenticated`.
2. **Mapeamento ferramenta para escopo:** o usuário precisa possuir o escopo. Falha: `403 not_entitled`.
3. **Validação dos argumentos.** Falha: `400 invalid_arguments`.
4. **Limite:** transferência acima de `TRANSFER_LIMIT_BRL` é negada **sem chamar a API**. Falha: `403 limit_exceeded`.
5. **Confirmação humana** para escrita. Antes de criar a confirmação, o gateway confere o consentimento (`GET /consent` no servidor de autorização), para não pedir ao usuário que confirme algo que seria negado depois:
   - sem `approval_id`, o gateway cria uma confirmação e responde `202 confirmation_required` com o resumo (`Transferir R$ 200,00 para a conta 9999-9`);
   - o usuário aprova em `POST /approvals/{id}`, o que exige **step-up** (veja abaixo);
   - o agente repete a chamada com o `approval_id`. A confirmação vale **uma vez** e só para **os mesmos argumentos**; antes de aprovada responde `409 confirmation_pending`, e depois de usada, recusada ou expirada (5 min) responde `403`.
6. **Token exchange** no servidor de autorização com o escopo da ferramenta. Sem consentimento: `403 consent_required` com `missing_scopes`, que a UI transforma no pedido de aprovação just-in-time.
   - Leitura reaproveita o token reduzido até ele expirar; ao expirar, o gateway registra `delegated_token_expired` e faz um exchange novo. Se a API recusar um token guardado (revogação), o gateway descarta o cache e tenta uma vez com um token novo.
   - Escrita usa sempre um token novo, que o gateway **revoga logo após o uso** (token de uso único).
7. **Chamada à API** de conta com o token reduzido.
8. **Mascaramento** antes de o resultado voltar ao modelo: CPF vira `***.456.789-**` e número de conta vira `***45-6`. O extrato também leva um `security_note` lembrando que as descrições são texto de terceiros.
9. **Auditoria** de cada passo, com o mesmo `trace_id`.

A resposta de sucesso traz `result` (já mascarado) e `delegated_token` com as claims do token reduzido usado (`sub`, `act`, `scope`, `aud`, `exp`). O token em si nunca sai do gateway.

### Por que aprovar exige step-up

O agente carrega o token do usuário, porque precisa dele como `subject_token` no exchange. Se aprovar uma transferência exigisse só esse token, o próprio agente (ou um prompt injection) poderia se aprovar. Por isso `POST /approvals/{id}` com `"decision":"approve"` exige também `X-Step-Up-Token`: um token de 2 minutos, de uso único, que o servidor de autorização só emite quando o usuário digita a senha, e que pode vir amarrado à confirmação (`approval_id`). Recusar não exige step-up, porque recusar nunca amplia o poder do agente.

## Endpoints

| Método | Rota | Autenticação | Descrição |
|---|---|---|---|
| GET | `/healthz` | nenhuma | Saúde do serviço. |
| GET | `/tools` | usuário + agente | Catálogo filtrado. |
| POST | `/tools/{name}/invoke` | usuário + agente | Executa. Corpo: `{"arguments":{...},"approval_id":"apr_..."}`. |
| GET | `/approvals` | usuário | Confirmações pendentes do usuário. |
| GET | `/approvals/{id}` | usuário | Situação de uma confirmação (o agente usa para saber se pode prosseguir). |
| POST | `/approvals/{id}` | usuário + step-up para aprovar | `{"decision":"approve"}` ou `{"decision":"reject"}`. |

## Configuração

| Variável | Padrão | Descrição |
|---|---|---|
| `PORT` | `8083` | Porta HTTP. |
| `AUTH_SERVER_URL` | `http://auth-server:8082` | Token exchange, JWKS, introspecção e revogação. |
| `AUTH_ISSUER` | `http://auth-server:8082` | `iss` esperado nos tokens. |
| `GATEWAY_CLIENT_SECRET` | `gateway-secret` | Segredo do cliente `tool-gateway`. |
| `ACCOUNT_API_URL` | `http://account-api:8081` | API de conta corrente. |
| `TRANSFER_LIMIT_BRL` | `1000` | Limite por transferência, em reais. |
| `AUDIT_URL` | `http://audit:8085` | Destino dos eventos de auditoria. |

## Como rodar

```bash
docker compose up --build -d mcp-server   # sobe gateway, auth-server e account-api juntos
./scripts/demo-mcp.sh                     # cenários 1, 2, 3, 4, 6 e 7 pelo MCP
```

Fora do Docker (Go 1.24+):

```bash
cd services/tool-gateway
go test ./...
PORT=8083 AUTH_SERVER_URL=http://localhost:8082 AUTH_ISSUER=http://localhost:8082 ACCOUNT_API_URL=http://localhost:8081 go run ./cmd/server
```

O binário também aceita `-healthcheck`, usado pelo healthcheck do docker-compose.
