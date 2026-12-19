# Servidor de autorização

Serviço em Go que emite e controla os tokens. É aqui que o usuário consente o que o agente pode fazer, e é aqui que o gateway troca o token amplo por um token reduzido para cada chamada.

## Responsabilidades

- **Consentimento:** registrar quais escopos o usuário concedeu ao agente.
- **Emissão de JWT** assinado (chave gerada na inicialização, publicada em JWKS).
- **Token exchange (RFC 8693):** receber o token do usuário (`subject_token`) e a identidade do agente (`actor_token`) e devolver um token com:
  - só o escopo da ferramenta pedida, que precisa estar contido no consentimento;
  - `sub` = usuário e `act.sub` = agente;
  - `aud` = API de conta;
  - expiração curta (`TOKEN_TTL_SECONDS`).
- **Revogação** do consentimento e dos tokens derivados.
- **Aprovação just-in-time:** ampliar o consentimento quando o usuário aprova um escopo novo pela UI.

## Endpoints (planejados)

| Método | Rota | Descrição |
|---|---|---|
| GET | `/healthz` | Saúde do serviço (já disponível). |
| POST | `/consent` | Registra o consentimento do usuário para o agente. |
| POST | `/token` | Emite token (`grant_type=password` simplificado para a demo) e faz o exchange (`grant_type=urn:ietf:params:oauth:grant-type:token-exchange`). |
| POST | `/revoke` | Revoga consentimento ou token. |
| POST | `/introspect` | Diz se um token está ativo (RFC 7662). |
| GET | `/.well-known/jwks.json` | Chaves públicas para validar os JWT. |

## Configuração

| Variável | Padrão | Descrição |
|---|---|---|
| `PORT` | `8082` | Porta HTTP. |
| `ISSUER` | `http://auth-server:8082` | Valor do `iss` nos tokens. |
| `TOKEN_TTL_SECONDS` | `60` | Validade do token reduzido. |
| `AUDIT_URL` | `http://audit:8085` | Destino dos eventos de auditoria. |

## Como rodar

Com todo o laboratório:

```bash
docker compose up --build auth-server
```

Só este serviço, fora do Docker (Go 1.24+):

```bash
cd services/auth-server
PORT=8082 go run ./cmd/server
curl localhost:8082/healthz
```

O binário também aceita `-healthcheck`, usado pelo healthcheck do docker-compose (a imagem distroless não tem curl).
