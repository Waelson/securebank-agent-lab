#!/usr/bin/env bash
# Sobe o laboratório com tokens de 3 segundos e roda a suíte de cenários.
# Uso: ./scripts/run-scenarios.sh [argumentos do pytest]
#   KEEP_UP=1  deixa os serviços de pé no fim (por padrão eles continuam de pé
#              só se já estavam antes da execução).
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

if [[ ! -f .env ]] || ! grep -qE '^DEMO_USER_PASSWORD=.+' .env; then
  echo "Crie o .env a partir do .env.example e defina DEMO_USER_PASSWORD." >&2
  exit 1
fi

# TTL curto para o cenário 5 (expiração) não precisar esperar um minuto.
export TOKEN_TTL_SECONDS=${TOKEN_TTL_SECONDS:-3}
was_up=$(docker compose ps -q | wc -l)
docker compose up -d --build --wait

cleanup() {
  if [[ "${KEEP_UP:-}" != "1" && "$was_up" == "0" ]]; then docker compose down; fi
}
trap cleanup EXIT

VENV=scenarios/.venv
if [[ ! -x "$VENV/bin/pytest" ]]; then
  python3 -m venv "$VENV"
  "$VENV/bin/pip" install -q -r scenarios/requirements.txt
fi
cd scenarios
.venv/bin/pytest "$@"
