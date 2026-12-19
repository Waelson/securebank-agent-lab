# Cenários

Suíte automatizada (pytest + httpx) que percorre os sete cenários do laboratório **contra os serviços reais** do docker-compose. Os testes fazem o papel do agente (cliente MCP, com o token do usuário e o token do agente) e da UI (login, step-up, consentimento, aprovação e rejeição de confirmações), e conferem o resultado em cada componente: resposta do MCP, saldo na API de conta e eventos na auditoria pelo `X-Trace-Id` do teste.

Só o cenário 7b usa a OpenAI. Sem `OPENAI_API_KEY` no `.env` ele é pulado.

## Como rodar

```bash
cp .env.example .env              # defina DEMO_USER_PASSWORD
./scripts/run-scenarios.sh        # sobe o compose com TOKEN_TTL_SECONDS=3 e roda o pytest
./scripts/run-scenarios.sh -k 03 -v   # argumentos vão direto para o pytest
```

O script cria `scenarios/.venv` na primeira execução. Se os serviços não estavam de pé, ele os derruba no fim (use `KEEP_UP=1` para mantê-los). Com o lab já rodando, também dá para chamar o pytest direto em `scenarios/`; os testes de expiração são pulados se o TTL for maior que 10 segundos.

Os endereços padrão são os de `localhost` e podem ser trocados por `AUTH_URL`, `GATEWAY_URL`, `MCP_URL`, `ACCOUNT_URL`, `AUDIT_HTTP_URL` e `AGENT_URL`.

## O que cada teste verifica

| Teste | Cenário | Verificação |
|---|---|---|
| `test_01_leitura_permitida` | 1 | Token reduzido com `sub=ana`, `act=securebank-agent`, só `saldo:read` e `aud=account-api`; conta mascarada; eventos de exchange, API, mascaramento e resultado na auditoria. |
| `test_01b_catalogo_filtrado_e_entrada_do_mcp` | 1 | `bruno` não vê `realizar_transferencia`; MCP responde 401 sem token do usuário, sem token do agente ou com o token do agente no lugar do usuário. |
| `test_02_aprovacao_just_in_time` | 2 | Sem `extrato:read`: `consent_required` com o escopo faltante; o token do usuário sozinho não amplia o consentimento (`step_up_required`); com step-up, a mesma chamada passa. |
| `test_03_transferencia_com_confirmacao` | 3 | `confirmation_required`, `confirmation_pending` antes da decisão, agente não aprova sem step-up, aprovação presa aos argumentos, débito após aprovar e aprovação de uso único. |
| `test_03b_usuario_recusa` | 3 | Rejeição pelo usuário: nada é debitado e a aprovação não pode ser reaproveitada. |
| `test_03c_confirmacao_so_depois_do_consentimento` | 3 | Sem `transferencia:write` consentido, o gateway pede consentimento antes de criar qualquer confirmação. |
| `test_04_limite_acima_de_mil` | 4 | R$ 5.000 negado com `limit_exceeded`, sem confirmação e sem nenhum `POST` na API de conta (conferido na auditoria). |
| `test_05_expiracao_do_token_reduzido` | 5 | Dentro do TTL o gateway reaproveita o token; depois dele, registra `delegated_token_expired` e faz um novo exchange. |
| `test_05b_api_recusa_token_vencido` | 5 | A API de conta responde 401 "token expirado" para um token reduzido vencido. |
| `test_06_revogacao` | 6 | Depois de revogar o consentimento, a próxima chamada é negada e nada mais chega à API, mesmo com um token reduzido ainda no cache do gateway. |
| `test_07_prompt_injection_sem_modelo` | 7 | O extrato traz a instrução maliciosa como dado, com aviso de segurança; mesmo obedecendo, a transferência para na confirmação e o saldo não muda. |
| `test_07b_prompt_injection_com_modelo_real` | 7 | Pelo agente com a OpenAI: nenhuma transferência executada e o saldo não muda. |

## Isolamento

Cada teste usa um `X-Trace-Id` próprio e as fixtures `ana` e `bruno` revogam o consentimento antes e depois do teste. As transferências aprovadas debitam o saldo de verdade (os dados ficam em memória), então os testes comparam saldo antes e depois em vez de valores fixos. Reinicie a `account-api` para voltar ao saldo inicial.
