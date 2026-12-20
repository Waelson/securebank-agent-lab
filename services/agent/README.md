# Agente

Serviço em Python (FastAPI) que conversa com o usuário e usa um modelo da **OpenAI** (Responses API) para decidir quais ferramentas chamar. Ele é um **cliente MCP**: descobre e executa as ferramentas pelo servidor MCP e nunca fala direto com a API do banco.

## O que o agente faz e o que ele não pode fazer

| Faz | Não pode |
|---|---|
| Recebe a mensagem e o token do usuário vindos da UI. | Conceder consentimento ou aprovar uma transferência: isso exige step-up, ou seja, a senha do usuário, que o agente não conhece. |
| Obtém o próprio token (actor token) com `client_credentials`. | Ver o token reduzido: ele fica no gateway. |
| Lista as ferramentas no MCP e as entrega ao modelo como *function tools*. | Ver CPF ou número de conta completos: o gateway mascara antes. |
| Executa as chamadas que o modelo sugere, via `tools/call`. | Transferir sem confirmação humana, mesmo que o modelo seja enganado. |

## O laço

1. `initialize` e `tools/list` no MCP, levando `Authorization: Bearer <token do usuário>` e `X-Actor-Token`.
2. O modelo recebe as instruções, a mensagem e as ferramentas. Ele **só sugere** chamadas.
3. O agente executa cada chamada sugerida e devolve o resultado ao modelo como `function_call_output`, marcado como dado não confiável (`untrusted_data`), junto com o `security_note` do gateway quando houver.
4. Repete até o modelo responder em texto (no máximo `MAX_STEPS` rodadas).

### Pausas para o usuário

Quando o gateway responde que falta consentimento (`consent_required`) ou que a escrita precisa de confirmação (`confirmation_required`), o agente **para** sem chamar o modelo e devolve `pending` para a UI:

```json
{"kind": "confirmation_required", "tool": "realizar_transferencia",
 "arguments": {"valor": "200.00", "conta_destino": "9999-9"},
 "approval_id": "apr_...", "summary": "Transferir R$ 200,00 para a conta 9999-9"}
```

A UI resolve com o usuário: consentimento em `POST /consent` no servidor de autorização, ou aprovação em `POST /approvals/{id}` no gateway, sempre com step-up. Depois chama `POST /chat/{id}/resume`:

- `continue`: o agente repete a mesma chamada. Numa confirmação, é o **código do agente** que anexa o `approval_id` em `_meta`; o modelo nunca o vê como argumento. Se o usuário ainda não aprovou, a pausa continua.
- `cancel`: o agente informa ao modelo que o usuário não autorizou, e o modelo explica.

Uma mensagem nova com algo pendente descarta o pendente.

### Defesa contra prompt injection

São três camadas:

1. As instruções dizem ao modelo que resultados de ferramenta são dados e que transferências só valem se o usuário pedir.
2. Os resultados chegam marcados como `untrusted_data`.
3. A camada que não depende do modelo: escrita sempre exige confirmação humana com step-up, válida para aqueles argumentos e uma única vez.

## Endpoints

| Método | Rota | Descrição |
|---|---|---|
| GET | `/healthz` | Saúde, modelo configurado e se a chave está presente. |
| POST | `/chat` | `{"message":"qual meu saldo?","conversation_id":null}` com `Authorization: Bearer <token do usuário>`. |
| POST | `/chat/{id}/resume` | `{"decision":"continue"}` ou `{"decision":"cancel"}`. |

Resposta das duas rotas:

```json
{"conversation_id": "conv_...", "trace_id": "...", "reply": "Seu saldo é R$ 5.230,75.",
 "pending": null, "steps": [{"tool": "consultar_saldo", "arguments": {}, "status": "ok", "detail": {"delegated_token": {"scope": "saldo:read"}}}]}
```

Sem `OPENAI_API_KEY`, `/chat` responde `503`. A conversa fica amarrada ao `sub` do token; outro usuário recebe `403`. As conversas ficam em memória.

A Responses API encadeia as rodadas por `previous_response_id`, então as respostas ficam guardadas na OpenAI pelo período padrão da plataforma. Os dados do laboratório são fictícios.

## Configuração

A chave fica no `.env` da raiz, que o docker-compose injeta neste serviço. Nunca commite o `.env`.

| Variável | Padrão | Descrição |
|---|---|---|
| `OPENAI_API_KEY` | vazio | Chave da OpenAI. |
| `OPENAI_MODEL` | `gpt-6-luna` | Modelo usado. Precisa suportar function calling na Responses API. |
| `MCP_SERVER_URL` | `http://mcp-server:8084/mcp` | Endpoint MCP. |
| `AUTH_SERVER_URL` | `http://auth-server:8082` | Onde obter o actor token. |
| `AGENT_CLIENT_SECRET` | `agent-secret` | Segredo do cliente `securebank-agent`. |
| `MAX_STEPS` | `6` | Rodadas de ferramenta por mensagem. |
| `AUDIT_URL` | `http://audit:8085` | Destino dos eventos de auditoria. |
| `LANGSMITH_TRACING` | `false` | Liga os traces no LangSmith. |
| `LANGSMITH_API_KEY` | vazio | Chave do LangSmith. Sem ela, o tracing fica desligado mesmo com `LANGSMITH_TRACING=true`. |
| `LANGSMITH_PROJECT` | `securebank-agent` | Projeto do LangSmith que recebe os traces. |
| `LANGSMITH_ENDPOINT` | vazio | Só para a região da UE (`https://eu.api.smith.langchain.com`) ou instalação própria. |

## Observabilidade com o LangSmith

O agente usa o SDK `langsmith` ([`app/tracing.py`](app/tracing.py)). Desligado por padrão; liga com `LANGSMITH_TRACING=true` e `LANGSMITH_API_KEY` no `.env`, e o `/healthz` passa a mostrar `"langsmith_tracing": true`.

Cada requisição a `/chat` ou `/chat/{id}/resume` gera um trace:

```
agente.chat                     mensagem do usuário → resposta, pendente e passos
├── mcp:tools/list              ferramentas oferecidas ao modelo
└── laço                        uma execução do laço (até MAX_STEPS rodadas)
    ├── modelo                  itens enviados e chamadas sugeridas
    │   └── ChatOpenAI          span llm do wrap_openai: prompt, ferramentas, tokens
    ├── mcp:consultar_extrato   argumentos, status do gateway e resultado
    └── modelo
        └── ChatOpenAI
```

- `@traceable` marca o laço (`agente.chat`, `agente.resume`, `laço`), a chamada ao modelo (`modelo`) e as chamadas MCP (`mcp:<ferramenta>`, tipo `tool`).
- `wrap_openai` envolve o cliente `AsyncOpenAI`, então cada `responses.create` aparece como span `llm` com uso de tokens.
- O metadado `thread_id` é o `conversation_id`, e o LangSmith agrupa a conversa inteira em um *thread*. O metadado `securebank_trace_id` é o `trace_id` dos eventos de auditoria, para cruzar o trace com o painel.

### O que nunca vai para o LangSmith

São duas barreiras, e as duas são testadas em [`tests/test_tracing.py`](tests/test_tracing.py):

1. **Entradas escolhidas a dedo.** Cada função rastreada declara o que registra. O token do usuário, o actor token e os headers HTTP do cliente MCP nunca são entradas de um span; da chamada MCP vão só a ferramenta, os argumentos e se havia `approval_id`.
2. **Máscara no cliente.** Tudo o que o SDK envia (entradas, saídas e metadados, inclusive os spans do `wrap_openai`) passa por `tracing.mask` antes de sair:
   - campos como `authorization`, `token`, `delegated_token`, `password`, `client_secret` e `api_key` viram `[REDACTED]`;
   - JWTs, `Bearer ...` e chaves no formato da OpenAI ou da Anthropic são trocados por `[REDACTED]` em qualquer texto, inclusive se o usuário colar um token no chat;
   - CPF vira `***.***.***-**` e conta vira `****-9`, mesmo que algo tenha escapado da máscara do gateway.

Mesmo com tracing desligado, o agente roda dentro de um contexto com tracing desativado, então variáveis `LANGSMITH_*` soltas no ambiente não fazem o SDK enviar nada por conta própria.

O prompt enviado à OpenAI e as respostas do modelo aparecem no trace (mascarados), porque é isso que se quer depurar. Os dados do laboratório são fictícios; com dados reais, avalie também a retenção do projeto no LangSmith.

## Como rodar

Com todo o laboratório:

```bash
docker compose up --build agent
```

Conversa por linha de comando (até a UI chegar):

```bash
TOKEN=$(curl -s localhost:8082/token -d grant_type=password -d client_id=securebank-ui -d username=ana \
  --data-urlencode password="$DEMO_USER_PASSWORD" | jq -r .access_token)
curl -s localhost:8000/chat -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"message":"qual meu saldo?"}' | jq
```

A primeira pergunta volta com `pending.kind = consent_required`. Conceda o escopo como em [`scripts/demo-mcp.sh`](../../scripts/demo-mcp.sh) e chame `/chat/{id}/resume`.

Testes (modelo roteirizado, MCP falso e LangSmith falso, sem rede):

```bash
cd services/agent
python -m venv .venv && source .venv/bin/activate
pip install -r requirements-dev.txt
pytest
```
