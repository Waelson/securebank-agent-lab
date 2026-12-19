# Servidor MCP

Serviço em Go que fala o **Model Context Protocol** com o agente. Ele traduz o protocolo e repassa a execução ao gateway; não decide permissões.

## Protocolo

- Transporte **Streamable HTTP** em `POST /mcp`, uma mensagem JSON-RPC 2.0 por requisição, resposta `application/json`. `GET /mcp` responde `405`, porque o servidor não abre stream iniciado por ele.
- Versões aceitas: `2025-06-18` (preferida) e `2025-03-26`, negociadas no `initialize`.
- Métodos: `initialize`, `ping`, `tools/list`, `tools/call`. Notificações (como `notifications/initialized`) recebem `202` sem corpo. Método desconhecido: erro `-32601`; ferramenta desconhecida: `-32602`.
- O servidor é sem estado: não emite `Mcp-Session-Id`.
- Requisições com cabeçalho `Origin` fora de `ALLOWED_ORIGINS` são recusadas com `403` (proteção contra DNS rebinding, como pede a especificação).

## Autenticação na entrada

Toda requisição precisa de `Authorization: Bearer <token do usuário>` e `X-Actor-Token: <token do agente>`. O MCP confere assinatura, emissor, audiência e tipo dos dois, e recusa com `401` e `WWW-Authenticate` se algo falhar. Assim ninguém usa o MCP para contornar o gateway. A revogação é conferida no gateway, que faz introspecção.

## Mapeamento para o gateway

| MCP | Gateway |
|---|---|
| `tools/list` | `GET /tools`, convertido para o formato MCP com `annotations` (`readOnlyHint`, `destructiveHint`) e `_meta` com o escopo (`securebank/scope`) e se exige confirmação (`securebank/requires_confirmation`). |
| `tools/call` | `POST /tools/{name}/invoke`. O id de uma confirmação aprovada vai em `params._meta["securebank/approval_id"]`, preenchido pelo código do agente, nunca pelo modelo. |

Resultado de `tools/call`:

- sucesso: `content` com o resultado mascarado em texto, `structuredContent` com a resposta completa do gateway e `isError: false`;
- recusa, confirmação pendente ou erro: `isError: true`, `content` com `[status] mensagem` e `structuredContent` com `status`, `reason`, `missing_scopes` ou `approval_id`. É isso que o agente usa para pedir aprovação just-in-time ou confirmação ao usuário.

Exemplo:

```bash
curl localhost:8084/mcp -H "Authorization: Bearer $USER_TOKEN" -H "X-Actor-Token: $ACTOR_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"consultar_saldo","arguments":{}}}'
```

## Configuração

| Variável | Padrão | Descrição |
|---|---|---|
| `PORT` | `8084` | Porta HTTP. |
| `GATEWAY_URL` | `http://tool-gateway:8083` | Gateway de ferramentas. |
| `AUTH_SERVER_URL` | `http://auth-server:8082` | JWKS para validar os tokens na entrada. |
| `AUTH_ISSUER` | `http://auth-server:8082` | `iss` esperado. |
| `ALLOWED_ORIGINS` | vazio | Origens aceitas, separadas por vírgula. Vazio: só requisições sem `Origin`. |
| `AUDIT_URL` | `http://audit:8085` | Destino dos eventos de auditoria. |

## Como rodar

```bash
docker compose up --build -d mcp-server
./scripts/demo-mcp.sh
```

Fora do Docker (Go 1.24+):

```bash
cd services/mcp-server
go test ./...
PORT=8084 GATEWAY_URL=http://localhost:8083 AUTH_SERVER_URL=http://localhost:8082 AUTH_ISSUER=http://localhost:8082 go run ./cmd/server
```

O binário também aceita `-healthcheck`, usado pelo healthcheck do docker-compose.
