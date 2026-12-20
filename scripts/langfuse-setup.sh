#!/usr/bin/env bash
# Gera no .env os segredos do Langfuse self-hosted (docker-compose.langfuse.yml).
# Só acrescenta o que ainda não existe: rodar de novo não troca nenhum valor.
# Uso: ./scripts/langfuse-setup.sh
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
ENV_FILE="$ROOT/.env"
[[ -f "$ENV_FILE" ]] || cp "$ROOT/.env.example" "$ENV_FILE"

hex() { openssl rand -hex "$1"; }

added=()
set_if_missing() {
  local key=$1 value=$2
  if ! grep -qE "^${key}=.+" "$ENV_FILE"; then
    # Remove uma linha vazia ou comentada da mesma chave, se houver.
    sed -i.bak -E "/^#? *${key}=\$/d" "$ENV_FILE" && rm -f "$ENV_FILE.bak"
    printf '%s=%s\n' "$key" "$value" >>"$ENV_FILE"
    added+=("$key")
  fi
}

if ! grep -q "Langfuse self-hosted (gerado por scripts/langfuse-setup.sh)" "$ENV_FILE"; then
  printf '\n# Langfuse self-hosted (gerado por scripts/langfuse-setup.sh)\n' >>"$ENV_FILE"
fi
set_if_missing LANGFUSE_NEXTAUTH_SECRET "$(hex 32)"
set_if_missing LANGFUSE_SALT "$(hex 32)"
set_if_missing LANGFUSE_ENCRYPTION_KEY "$(hex 32)"
set_if_missing LANGFUSE_POSTGRES_PASSWORD "$(hex 16)"
set_if_missing LANGFUSE_CLICKHOUSE_PASSWORD "$(hex 16)"
set_if_missing LANGFUSE_REDIS_AUTH "$(hex 16)"
set_if_missing LANGFUSE_MINIO_PASSWORD "$(hex 16)"
set_if_missing LANGFUSE_INIT_PROJECT_PUBLIC_KEY "pk-lf-$(hex 16)"
set_if_missing LANGFUSE_INIT_PROJECT_SECRET_KEY "sk-lf-$(hex 16)"
set_if_missing LANGFUSE_INIT_USER_EMAIL "admin@securebank.local"
set_if_missing LANGFUSE_INIT_USER_PASSWORD "$(hex 12)"

if ((${#added[@]})); then
  echo "Acrescentado ao .env: ${added[*]}"
else
  echo "O .env já tinha todos os segredos do Langfuse; nada mudou."
fi
email=$(grep -E '^LANGFUSE_INIT_USER_EMAIL=' "$ENV_FILE" | cut -d= -f2-)
cat <<MSG

Suba o laboratório com o Langfuse:
  docker compose -f docker-compose.yml -f docker-compose.langfuse.yml up --build

UI do Langfuse: http://localhost:3001
Login: $email (a senha está em LANGFUSE_INIT_USER_PASSWORD no .env)
MSG
