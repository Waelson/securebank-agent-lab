#!/usr/bin/env bash
# Demonstra, com curl, o caminho do token: login do usuário, consentimento,
# token do agente, token exchange (RFC 8693), chamada à API, aprovação
# just-in-time, expiração e revogação.
#
# Faz o papel do gateway, que ainda não está implementado. Requer curl e jq.
# Uso: docker compose up -d auth-server account-api && ./scripts/demo-delegacao.sh
set -euo pipefail

# Lê DEMO_USER_PASSWORD e os segredos do .env da raiz, se existir.
ROOT=$(cd "$(dirname "$0")/.." && pwd)
if [[ -f "$ROOT/.env" ]]; then set -a; source "$ROOT/.env"; set +a; fi
if [[ -z "${DEMO_USER_PASSWORD:-}" ]]; then
  echo "Defina DEMO_USER_PASSWORD no .env (veja .env.example)." >&2
  exit 1
fi

AUTH=${AUTH:-http://localhost:8082}
API=${API:-http://localhost:8081}
AGENT_SECRET=${AGENT_CLIENT_SECRET:-agent-secret}
GATEWAY_SECRET=${GATEWAY_CLIENT_SECRET:-gateway-secret}
TE=urn:ietf:params:oauth:grant-type:token-exchange
AT=urn:ietf:params:oauth:token-type:access_token

step() { printf '\n\033[1;34m== %s\033[0m\n' "$*"; }
claims() { cut -d. -f2 <<<"$1" | tr '_-' '/+' | awk '{ while (length($0) % 4) $0 = $0 "="; print }' | base64 -d | jq -c '{sub, act, scope, aud, exp, token_use}'; }

exchange() { # $1 = escopo
  curl -s -u "tool-gateway:$GATEWAY_SECRET" "$AUTH/token" \
    -d grant_type=$TE -d subject_token="$USER_TOKEN" -d subject_token_type=$AT \
    -d actor_token="$ACTOR_TOKEN" -d actor_token_type=$AT -d scope="$1"
}

step "1. Login da Ana (token do usuário)"
USER_TOKEN=$(curl -s "$AUTH/token" -d grant_type=password -d client_id=securebank-ui -d username=ana --data-urlencode password="$DEMO_USER_PASSWORD" | jq -r .access_token)
claims "$USER_TOKEN"

# Consentir amplia o poder do agente, então exige reautenticação (step-up):
# um token curto, de uso único, que só quem sabe a senha obtém.
step_up() {
  curl -s "$AUTH/token" -d grant_type=password -d client_id=securebank-ui -d username=ana \
    --data-urlencode password="$DEMO_USER_PASSWORD" -d purpose=step_up | jq -r .access_token
}

step "2. Ana consente (com step-up) que o agente leia o saldo"
curl -s "$AUTH/consent" -H "Authorization: Bearer $USER_TOKEN" -H "X-Step-Up-Token: $(step_up)" -H 'Content-Type: application/json' \
  -d '{"client_id":"securebank-agent","scopes":["saldo:read"]}' | jq -c '{consent_id, scopes}'

step "3. Agente obtém o próprio token (actor token)"
ACTOR_TOKEN=$(curl -s -u "securebank-agent:$AGENT_SECRET" "$AUTH/token" -d grant_type=client_credentials | jq -r .access_token)
claims "$ACTOR_TOKEN"

step "4. Gateway troca os dois por um token reduzido com saldo:read"
DELEGATED=$(exchange saldo:read | jq -r .access_token)
claims "$DELEGATED"

step "5. API de conta aceita o token reduzido"
curl -s "$API/accounts/ana/balance" -H "Authorization: Bearer $DELEGATED" | jq -c .

step "6. O mesmo token não serve para o extrato (403)"
curl -s -w ' HTTP %{http_code}\n' "$API/accounts/ana/statement" -H "Authorization: Bearer $DELEGATED"

step "7. Pedir extrato:read sem consentimento é negado (cenário 2)"
exchange extrato:read | jq -c .

step "8. Ana aprova just-in-time (com step-up) e o exchange passa"
curl -s "$AUTH/consent" -H "Authorization: Bearer $USER_TOKEN" -H "X-Step-Up-Token: $(step_up)" -H 'Content-Type: application/json' \
  -d '{"client_id":"securebank-agent","scopes":["extrato:read"]}' | jq -c '{consent_id, scopes}'
STATEMENT_TOKEN=$(exchange extrato:read | jq -r .access_token)
curl -s "$API/accounts/ana/statement?limit=2" -H "Authorization: Bearer $STATEMENT_TOKEN" | jq -c '.lancamentos | map({descricao, valor})'

step "9. Ana revoga o consentimento (cenário 6)"
curl -s -X DELETE "$AUTH/consent?client_id=securebank-agent" -H "Authorization: Bearer $USER_TOKEN" | jq -c '{consent_id, revoked}'
echo "Token reduzido emitido antes da revogação:"
curl -s -w ' HTTP %{http_code}\n' "$API/accounts/ana/balance" -H "Authorization: Bearer $DELEGATED"
echo "Novo exchange:"
exchange saldo:read | jq -c .

printf '\nPara ver a expiração (cenário 5), suba com TOKEN_TTL_SECONDS=5, rode até o passo 4 e espere 5 segundos.\n'
