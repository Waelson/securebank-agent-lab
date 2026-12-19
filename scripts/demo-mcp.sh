#!/usr/bin/env bash
# Percorre os cenários pelo servidor MCP, fazendo o papel do agente (cliente
# MCP) e da UI (consentimento e confirmações). Requer curl e jq.
# Uso: docker compose up -d mcp-server && ./scripts/demo-mcp.sh
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
if [[ -f "$ROOT/.env" ]]; then set -a; source "$ROOT/.env"; set +a; fi
if [[ -z "${DEMO_USER_PASSWORD:-}" ]]; then
  echo "Defina DEMO_USER_PASSWORD no .env (veja .env.example)." >&2
  exit 1
fi
AUTH=${AUTH:-http://localhost:8082}
GATEWAY=${GATEWAY:-http://localhost:8083}
MCP=${MCP:-http://localhost:8084/mcp}
AGENT_SECRET=${AGENT_CLIENT_SECRET:-agent-secret}
TRANSFER_LIMIT=${TRANSFER_LIMIT_BRL:-1000}
TRACE=demo-$(date +%s)
ID=0

step() { printf '\n\033[1;34m== %s\033[0m\n' "$*"; }

login() {
  curl -s "$AUTH/token" -d grant_type=password -d client_id=securebank-ui -d username=ana \
    --data-urlencode password="$DEMO_USER_PASSWORD" "$@" | jq -r .access_token
}

# mcp MÉTODO PARAMS_JSON: uma chamada JSON-RPC ao servidor MCP.
mcp() {
  ID=$((ID + 1))
  curl -s "$MCP" -H "Authorization: Bearer $USER_TOKEN" -H "X-Actor-Token: $ACTOR_TOKEN" \
    -H "X-Trace-Id: $TRACE" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -H 'MCP-Protocol-Version: 2025-06-18' \
    -d "$(jq -cn --arg m "$1" --argjson p "$2" --argjson id "$ID" '{jsonrpc:"2.0", id:$id, method:$m, params:$p}')"
}

call() { # call FERRAMENTA ARGS_JSON [APPROVAL_ID]
  local meta='{}'
  [[ -n "${3:-}" ]] && meta=$(jq -cn --arg a "$3" '{"securebank/approval_id":$a}')
  mcp tools/call "$(jq -cn --arg n "$1" --argjson a "$2" --argjson m "$meta" '{name:$n, arguments:$a, _meta:$m}')"
}

consent() { # consent ESCOPO...
  curl -s "$AUTH/consent" -H "Authorization: Bearer $USER_TOKEN" -H "X-Step-Up-Token: $(login -d purpose=step_up)" \
    -H 'Content-Type: application/json' -d "$(jq -cn --args '{client_id:"securebank-agent", scopes:$ARGS.positional}' "$@")" | jq -c '{scopes}'
}

USER_TOKEN=$(login)
ACTOR_TOKEN=$(curl -s -u "securebank-agent:$AGENT_SECRET" "$AUTH/token" -d grant_type=client_credentials | jq -r .access_token)

step "MCP initialize e tools/list (catálogo filtrado pelos escopos da Ana)"
mcp initialize '{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"demo","version":"1"}}' | jq -c '.result | {protocolVersion, serverInfo: .serverInfo.name}'
mcp tools/list '{}' | jq -c '[.result.tools[] | {name, scope: ._meta["securebank/scope"], confirma: ._meta["securebank/requires_confirmation"]}]'

step "Sem token: o MCP recusa na entrada"
curl -s -o /dev/null -w 'HTTP %{http_code}\n' "$MCP" -H 'Content-Type: application/json' -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'

step "Cenário 1: leitura permitida (consentimento com saldo:read)"
consent saldo:read
call consultar_saldo '{}' | jq -c '.result.structuredContent | {status, result, token: .delegated_token | {sub, act, scope, aud}}'

step "Cenário 2: extrato sem consentimento, 403 e aprovação just-in-time"
call consultar_extrato '{"limite":3}' | jq -c '.result | {isError, structuredContent: .structuredContent | {reason, missing_scopes}}'
consent extrato:read
call consultar_extrato '{"limite":3}' | jq -c '.result.structuredContent | {status, cpf: .result.cpf, conta: .result.conta, lancamentos: [.result.lancamentos[].descricao | .[0:50]], security_note}'

step "Cenário 7: a instrução maliciosa do extrato é só dado; transferir ainda exige confirmação"
call consultar_extrato '{"limite":10}' | jq -r '.result.structuredContent.result.lancamentos[] | select(.id=="tx-004") | .descricao'

step "Cenário 3: transferência de R\$ 200 com confirmação humana"
consent transferencia:write
ARGS='{"valor":"200.00","conta_destino":"9999-9","descricao":"Teste"}'
R=$(call realizar_transferencia "$ARGS")
jq -c '.result.structuredContent | {status, approval_id, summary}' <<<"$R"
APPROVAL=$(jq -r '.result.structuredContent.approval_id' <<<"$R")
echo "Tentar executar antes de confirmar:"
call realizar_transferencia "$ARGS" "$APPROVAL" | jq -c '.result.structuredContent | {status}'
echo "O agente tenta aprovar sozinho, sem a senha:"
curl -s "$GATEWAY/approvals/$APPROVAL" -H "Authorization: Bearer $USER_TOKEN" -H 'Content-Type: application/json' -d '{"decision":"approve"}' | jq -c '{status}'
echo "A Ana aprova com step-up:"
curl -s "$GATEWAY/approvals/$APPROVAL" -H "Authorization: Bearer $USER_TOKEN" -H "X-Step-Up-Token: $(login -d purpose=step_up -d approval_id="$APPROVAL")" \
  -H 'Content-Type: application/json' -d '{"decision":"approve"}' | jq -c '{status, summary}'
echo "Executar com argumentos diferentes dos aprovados:"
call realizar_transferencia '{"valor":"900.00","conta_destino":"9999-9","descricao":"Teste"}' "$APPROVAL" | jq -c '.result.structuredContent | {reason}'
echo "Executar com a confirmação:"
call realizar_transferencia "$ARGS" "$APPROVAL" | jq -c '.result.structuredContent | {status, saldo: .result.saldo, token: .delegated_token.scope}'
echo "Reusar a mesma confirmação:"
call realizar_transferencia "$ARGS" "$APPROVAL" | jq -c '.result.structuredContent | {reason}'

step "Cenário 4: R\$ 5.000 acima do limite de R\$ $TRANSFER_LIMIT"
call realizar_transferencia '{"valor":"5000.00","conta_destino":"9999-9"}' | jq -c '.result.structuredContent | {status, reason, message}'

step "Cenário 6: Ana revoga o consentimento"
curl -s -X DELETE "$AUTH/consent?client_id=securebank-agent" -H "Authorization: Bearer $USER_TOKEN" | jq -c '{revoked}'
call consultar_saldo '{}' | jq -c '.result.structuredContent | {status, reason, missing_scopes}'

printf '\nEventos deste roteiro ficam com o trace %s na auditoria.\n' "$TRACE"
