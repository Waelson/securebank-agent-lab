# Servidor de autorização

Serviço em Go que emite e controla os tokens. É aqui que o usuário consente o que o agente pode fazer, e é aqui que o gateway troca o token amplo do usuário por um **token reduzido** para cada chamada de ferramenta.

JWT, JWKS e as regras de troca usam só a biblioteca padrão do Go, para que o código mostre exatamente o que é assinado e verificado.

## Os três tokens

| Token | Como se obtém | `sub` | `aud` | `scope` | Validade |
|---|---|---|---|---|---|
| **Usuário** (`token_use=user`) | login na UI (`grant_type=password`) | usuário | `securebank` | tudo que o usuário possui | 30 min |
| **Ator** (`token_use=actor`) | agente com `client_credentials` | `securebank-agent` | `securebank` | nenhum | 30 min |
| **Reduzido** (`token_use=delegated`) | gateway com token exchange | usuário | `account-api` | só o escopo da ferramenta | `TOKEN_TTL_SECONDS` |
| **Step-up** (`token_use=step_up`) | usuário digita a senha de novo (`purpose=step_up`) | usuário | `securebank` | nenhum | 2 min, uso único |

O token reduzido também traz `act.sub` (o agente que age em nome do usuário, RFC 8693 seção 4.1), `client_id` (o gateway) e `cid` (o consentimento de origem, usado na revogação). Ele nunca vive mais que o token do usuário.

## Step-up: o que o agente não consegue fazer sozinho

O agente carrega o token do usuário, porque precisa dele como `subject_token` no exchange. Então toda ação que **amplia** o poder do agente exige também um token de step-up no cabeçalho `X-Step-Up-Token`:

- conceder ou ampliar consentimento (`POST /consent`, inclusive a aprovação just-in-time);
- aprovar uma transferência no gateway.

O step-up é obtido com o mesmo `grant_type=password`, acrescentando `purpose=step_up` (e, opcionalmente, `approval_id` para amarrá-lo a uma confirmação). Ele vale 2 minutos e é gasto no primeiro uso. Como exige a senha, o agente e qualquer prompt injection ficam de fora. Ações que **reduzem** poder (revogar consentimento, recusar uma transferência) não exigem step-up.

## Regras do token exchange

Uma troca só é aceita se **todas** valerem:

1. Quem pede é o gateway (`tool-gateway`, autenticado por `client_secret_basic`). O agente não consegue trocar tokens sozinho.
2. `subject_token` é um token de usuário válido e `actor_token` é um token de agente válido.
3. O usuário possui os escopos pedidos (ninguém delega o que não tem), senão `400 invalid_scope`.
4. Os escopos estão no consentimento ativo do usuário para aquele agente, senão `403 consent_required` com `missing_scopes`. É esse erro que dispara a aprovação just-in-time.

## Clientes e usuários do laboratório

| Cliente | Tipo | Pode |
|---|---|---|
| `securebank-ui` | público | login do usuário |
| `securebank-agent` | agente | obter o actor token |
| `tool-gateway` | gateway | token exchange e introspecção |
| `account-api` | recurso | introspecção |

| Usuário | Escopos que possui |
|---|---|
| `ana` | `saldo:read extrato:read transferencia:write cartao:read` |
| `bruno` | `saldo:read extrato:read` |

A senha dos dois é a de `DEMO_USER_PASSWORD`, definida no `.env`. O código guarda só o hash SHA-256 dela, e o serviço não sobe sem essa variável.

Os dados são fictícios e ficam em memória; o par de chaves RSA é gerado a cada inicialização, então reiniciar o serviço invalida todos os tokens.

## Endpoints

| Método | Rota | Autenticação | Descrição |
|---|---|---|---|
| GET | `/healthz` | nenhuma | Saúde do serviço. |
| POST | `/token` | depende do grant | `password` (login, ou step-up com `purpose=step_up`), `client_credentials` e `urn:ietf:params:oauth:grant-type:token-exchange`. |
| POST | `/consent` | Bearer do usuário + `X-Step-Up-Token` | Cria o consentimento ou soma escopos a ele (aprovação just-in-time). Corpo: `{"client_id":"securebank-agent","scopes":["saldo:read"]}`. Sem step-up: `401 step_up_required`. |
| GET | `/consent?client_id=` | Bearer do usuário | Consentimento ativo. |
| DELETE | `/consent?client_id=` | Bearer do usuário | Revoga o consentimento e todo token reduzido derivado dele. Um novo consentimento recebe outro id. |
| POST | `/revoke` | nenhuma | Revoga um token pelo `jti` (RFC 7009). |
| POST | `/introspect` | cliente `account-api` ou `tool-gateway` | Diz se um token está ativo (RFC 7662). |
| GET | `/.well-known/jwks.json` | nenhuma | Chave pública para validar os JWT. |
| GET | `/.well-known/oauth-authorization-server` | nenhuma | Metadados (RFC 8414). |

Exemplo de token exchange:

```bash
curl -u tool-gateway:gateway-secret localhost:8082/token \
  -d grant_type=urn:ietf:params:oauth:grant-type:token-exchange \
  -d subject_token="$USER_TOKEN" -d subject_token_type=urn:ietf:params:oauth:token-type:access_token \
  -d actor_token="$ACTOR_TOKEN"  -d actor_token_type=urn:ietf:params:oauth:token-type:access_token \
  -d scope=saldo:read
```

O roteiro completo, do login à revogação, está em [`scripts/demo-delegacao.sh`](../../scripts/demo-delegacao.sh).

## Configuração

| Variável | Padrão | Descrição |
|---|---|---|
| `PORT` | `8082` | Porta HTTP. |
| `ISSUER` | `http://auth-server:8082` | Valor do `iss` nos tokens. |
| `DEMO_USER_PASSWORD` | obrigatória | Senha dos usuários `ana` e `bruno`. |
| `TOKEN_TTL_SECONDS` | `60` | Validade do token reduzido. |
| `AGENT_CLIENT_SECRET` | `agent-secret` | Segredo do cliente `securebank-agent`. |
| `GATEWAY_CLIENT_SECRET` | `gateway-secret` | Segredo do cliente `tool-gateway`. |
| `ACCOUNT_API_CLIENT_SECRET` | `account-api-secret` | Segredo do cliente `account-api`. |
| `AUDIT_URL` | `http://audit:8085` | Destino dos eventos de auditoria. |

## Como rodar

```bash
docker compose up --build auth-server
```

Fora do Docker (Go 1.24+):

```bash
cd services/auth-server
PORT=8082 ISSUER=http://localhost:8082 DEMO_USER_PASSWORD=escolha-uma go run ./cmd/server
go test ./...
```

O binário também aceita `-healthcheck`, usado pelo healthcheck do docker-compose (a imagem distroless não tem curl).
