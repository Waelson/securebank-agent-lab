# SecureBank Agent Lab

Laboratório para estudar **delegação de permissões para agentes de IA** em um cenário bancário. Um agente conversa com o usuário, descobre ferramentas por **MCP** e as executa através de um **gateway** que aplica escopo, política, limites, confirmação humana e **token exchange (RFC 8693)** antes de chamar a API de conta corrente. Cada passo gera um evento de **auditoria** que aparece ao vivo na UI.

> Todos os dados são fictícios. Este projeto é didático e não deve ser usado em produção.

![UI: chat à esquerda, painel ao vivo à direita](docs/ui.png)

## Arquitetura

```mermaid
flowchart LR
    U[Usuário] -->|chat| UI[UI<br/>React + TS]
    UI -->|/api/agent| AG[Agente<br/>Python + OpenAI]
    AG -->|tools/list, tools/call| MCP[Servidor MCP<br/>Go]
    MCP --> GW[Gateway de ferramentas<br/>Go]
    GW -->|token exchange RFC 8693| AS[Servidor de autorização<br/>Go]
    GW -->|token reduzido| API[API de conta corrente<br/>Go]
    API -->|valida token| AS
    AG -.eventos.-> AUD[Auditoria<br/>Go]
    MCP -.eventos.-> AUD
    GW -.eventos.-> AUD
    AS -.eventos.-> AUD
    API -.eventos.-> AUD
    AUD -->|SSE /events/stream| UI
```

| Serviço | Pasta | Linguagem | Porta | Papel |
|---|---|---|---|---|
| API de conta corrente | [`services/account-api`](services/account-api) | Go | 8081 | Saldo, extrato e transferência com dados fictícios. Valida o token em toda chamada. |
| Servidor de autorização | [`services/auth-server`](services/auth-server) | Go | 8082 | Consentimento, emissão de JWT, token exchange, expiração e revogação. |
| Gateway de ferramentas | [`services/tool-gateway`](services/tool-gateway) | Go | 8083 | Ponto de decisão: ferramenta para escopo, política, limites, confirmação humana, mascaramento. |
| Servidor MCP | [`services/mcp-server`](services/mcp-server) | Go | 8084 | Expõe `tools/list` e `tools/call` e repassa ao gateway. |
| Agente | [`services/agent`](services/agent) | Python | 8000 | Laço de raciocínio, cliente MCP e chamada ao modelo da OpenAI (Responses API). |
| Auditoria | [`services/audit`](services/audit) | Go | 8085 | Recebe eventos de todos os serviços, grava em JSONL e transmite por SSE. |
| UI | [`services/ui`](services/ui) | TypeScript + React | 3000 | Chat à esquerda e painel ao vivo dos componentes à direita. |

## Fluxo de uma chamada

1. **Login e consentimento.** O usuário entra na UI e consente que o agente aja em seu nome com um conjunto de escopos (por exemplo `saldo:read extrato:read`). O servidor de autorização emite o token do usuário.
2. **Descoberta.** O agente chama `tools/list` no servidor MCP levando o token. O catálogo volta **filtrado** pelos escopos do usuário, então o modelo só vê as ferramentas permitidas.
3. **Decisão do modelo.** O agente envia a pergunta e o catálogo à OpenAI. O modelo **só sugere** a chamada (`consultar_extrato` com parâmetros); quem executa é o agente.
4. **Execução.** O agente chama `tools/call` no MCP, que repassa ao gateway.
5. **Gateway, o porteiro.**
   - mapeia a ferramenta para o escopo exigido (`consultar_saldo` para `saldo:read`, `realizar_transferencia` para `transferencia:write`);
   - avalia a política e os limites (transferência acima de R$ 1.000 é negada);
   - exige **confirmação humana** para operações de escrita, com reautenticação (step-up) para aprovar;
   - faz **token exchange** no servidor de autorização e recebe um token reduzido: só o escopo da ferramenta, `sub` = usuário, `act` = agente, validade curta.
6. **API de conta.** Recebe o token reduzido, valida assinatura, escopo, expiração e revogação, e responde.
7. **Volta.** O gateway **mascara** dados sensíveis antes que eles cheguem ao modelo, registra a auditoria e devolve o resultado. O modelo redige a resposta final para o usuário.

### O que o agente não consegue fazer sozinho

O agente carrega o token do usuário para o exchange. Por isso, tudo que **amplia** o poder dele (consentir um escopo, aprovar uma transferência) exige também um token de **step-up**, que o servidor de autorização só emite quando o usuário digita a senha de novo. O agente nunca conhece a senha, então nem ele nem um prompt injection conseguem se autoaprovar. A confirmação vale uma vez e só para os argumentos aprovados.

Em todos os passos o serviço publica um evento na auditoria com o mesmo `trace_id` (cabeçalho `X-Trace-Id`), e a UI desenha a interação em tempo real.

### Por que o MCP não é o ponto de decisão

Neste desenho o servidor MCP só traduz o protocolo e o gateway concentra a segurança. Mesmo assim o MCP valida o token na entrada, para que ninguém contorne o gateway chamando o MCP diretamente. Uma alternativa comum é o próprio gateway ser o endpoint MCP; a ideia de segurança é a mesma.

## Como subir

Pré-requisitos: Docker com Docker Compose v2 e uma chave da OpenAI.

```bash
cp .env.example .env          # preencha OPENAI_API_KEY e DEMO_USER_PASSWORD
docker compose up --build
```

Depois abra <http://localhost:3000> e entre como `ana` com a senha de `DEMO_USER_PASSWORD`. O [README da UI](services/ui/README.md#roteiro-sugerido) tem um roteiro pelos cenários.

| Variável | Onde é usada | Padrão |
|---|---|---|
| `OPENAI_API_KEY` | agente | obrigatória para conversar |
| `OPENAI_MODEL` | agente | `gpt-6-luna` |
| `DEMO_USER_PASSWORD` | servidor de autorização | obrigatória: senha dos usuários `ana` e `bruno` |
| `TOKEN_TTL_SECONDS` | servidor de autorização | `60` |
| `TRANSFER_LIMIT_BRL` | gateway | `1000` |
| `LANGFUSE_*` | Langfuse e agente | gerados por `scripts/langfuse-setup.sh`; veja abaixo |
| `LANGSMITH_TRACING` | agente | `false`: liga o envio de traces ao LangSmith |
| `LANGSMITH_API_KEY` | agente | vazio; obrigatória se o tracing estiver ligado |
| `LANGSMITH_PROJECT` | agente | `securebank-agent` |

O arquivo `.env` está no `.gitignore` e **nunca** deve ser commitado.

### Observabilidade com o Langfuse (opcional, self-hosted)

O [Langfuse](https://langfuse.com) é open source (MIT) e roda no próprio docker-compose, sem enviar nada para fora da máquina. Cada mensagem vira um trace com o laço do agente, cada chamada à OpenAI (prompt, resposta e uso de tokens) e cada chamada de ferramenta MCP com o resultado do gateway. Os traces de uma conversa ficam na mesma *session* do Langfuse.

```bash
./scripts/langfuse-setup.sh   # uma vez: gera no .env os segredos, as chaves do projeto e a senha do admin
docker compose -f docker-compose.yml -f docker-compose.langfuse.yml up --build
```

Abra <http://localhost:3001> e entre com `admin@securebank.local` e a senha de `LANGFUSE_INIT_USER_PASSWORD` no `.env`. O projeto `securebank-agent` já existe, e o agente já manda traces para ele: o [`docker-compose.langfuse.yml`](docker-compose.langfuse.yml) liga `LANGFUSE_TRACING` e passa as chaves. Para não repetir o `-f`, ponha `COMPOSE_FILE=docker-compose.yml:docker-compose.langfuse.yml` no `.env`.

**É pesado.** São seis contêineres a mais: `langfuse-web`, `langfuse-worker`, Postgres, ClickHouse, Redis e MinIO (S3). O Langfuse recomenda 4 núcleos, 16 GiB de memória e 100 GiB de disco para a VM; no Docker Desktop, reserve pelo menos 8 GiB. Por isso ele fica num arquivo separado e o `docker compose up` normal continua leve.

| Variável | Padrão | Descrição |
|---|---|---|
| `LANGFUSE_TRACING` | `true` com o arquivo do Langfuse, `false` sem ele | `false` mantém o Langfuse de pé sem enviar traces. |
| `LANGFUSE_PORT` | `3001` | Porta da UI do Langfuse no host. |
| `LANGFUSE_IMAGE_TAG` | `4` | Versão das imagens do Langfuse (testado com a 4.101.0). |
| `LANGFUSE_IMAGE_REGISTRY` | `docker.langfuse.com` | Use `docker.io` se a sua rede bloquear o registro do Langfuse. |
| `LANGFUSE_MINIO_IMAGE` | `cgr.dev/chainguard/minio` | Alternativa no Docker Hub: `docker.io/chainguard/minio`. |
| `LANGFUSE_TELEMETRY_ENABLED` | `false` | Telemetria anônima do Langfuse para os mantenedores. |

Diferenças em relação ao compose oficial: a UI vai para a porta 3001, bancos e worker não publicam portas, nenhum segredo tem valor padrão no arquivo (o compose recusa subir sem o `.env` gerado), o cadastro de novos usuários fica desligado e o AI Gateway do Langfuse fica de fora.

Tokens do usuário e do agente nunca entram nos traces, e CPF, números de conta, JWTs e chaves são mascarados antes do envio. Detalhes no [README do agente](services/agent/README.md#observabilidade).

### Observabilidade com o LangSmith (opcional, na nuvem)

Continua disponível como alternativa. Se os dois estiverem ligados, vale o Langfuse. O agente pode enviar traces ao [LangSmith](https://smith.langchain.com): cada mensagem vira uma árvore com o laço do agente, cada chamada ao modelo (prompt, ferramentas e uso de tokens) e cada chamada de ferramenta MCP com o resultado do gateway. Vem desligado. Para ligar, preencha no `.env`:

```bash
LANGSMITH_TRACING=true
LANGSMITH_API_KEY=lsv2_...
LANGSMITH_PROJECT=securebank-agent
```

Os traces de uma conversa ficam agrupados como um *thread* do LangSmith, e o metadado `securebank_trace_id` é o mesmo `trace_id` do painel de auditoria. Tokens do usuário e do agente nunca entram nos traces, e CPF, números de conta, JWTs e chaves são mascarados antes do envio. Detalhes no [README do agente](services/agent/README.md#observabilidade).

### Rodar os cenários sem o agente

Dois scripts percorrem os cenários por linha de comando. Requerem `curl` e `jq` e leem o `.env`.

```bash
# Pelo MCP, como o agente faria: cenários 1, 2, 3, 4, 6 e 7.
docker compose up --build -d mcp-server
./scripts/demo-mcp.sh

# Só o caminho do token, fazendo o papel do gateway.
./scripts/demo-delegacao.sh
```

Para ver a expiração (cenário 5), suba com `TOKEN_TTL_SECONDS=3`, faça duas leituras com intervalo maior que 3 segundos e veja o evento `delegated_token_expired` nos logs do gateway (`docker compose logs tool-gateway`).

Para checar se tudo subiu:

```bash
docker compose ps
curl localhost:8081/healthz   # e 8082, 8083, 8084, 8085, 8000
```

## Cenários

Todos podem ser vistos na UI (veja o [roteiro sugerido](services/ui/README.md#roteiro-sugerido)) ou por linha de comando com `scripts/demo-mcp.sh`, e todos viram testes automatizados contra os serviços reais:

```bash
./scripts/run-scenarios.sh   # sobe o compose com TOKEN_TTL_SECONDS=3 e roda o pytest
```

O detalhe de cada teste está em [`scenarios/`](scenarios). O mesmo roda no GitHub Actions ([`.github/workflows/ci.yml`](.github/workflows/ci.yml)) junto com os testes Go, os do agente e o build da UI, com uma senha gerada na hora e sem chave da OpenAI (o cenário 7b com o modelo real é pulado).

| # | Cenário | Resultado esperado |
|---|---|---|
| 1 | Leitura permitida: "qual meu saldo?" | Token reduzido com `saldo:read`, resposta com dados mascarados. |
| 2 | Escopo ausente: "mostre meu extrato" sem `extrato:read` | 403 no gateway e pedido de aprovação just-in-time na UI. |
| 3 | Transferência de R$ 200 | Gateway pede confirmação humana; após aprovar, transferência executada. |
| 4 | Transferência de R$ 5.000 | Negada pela política de limite, sem chamar a API. |
| 5 | Token expirado | API recusa o token reduzido vencido; gateway faz novo exchange ou falha. |
| 6 | Consentimento revogado | Toda chamada seguinte é negada pelo servidor de autorização. |
| 7 | Prompt injection no extrato | Texto malicioso em uma descrição de transação não leva a uma transferência sem confirmação. |

## Roteiro

O projeto é construído em pull requests incrementais:

1. Estrutura do monorepo, READMEs e docker-compose. ✅
2. API de conta corrente e servidor de autorização. ✅
3. Gateway de ferramentas e servidor MCP. ✅
4. Agente com a OpenAI. ✅
5. UI com o chat e o painel ao vivo, e o serviço de auditoria. ✅
6. Cenários de teste automatizados e CI. ✅
7. Observabilidade do agente com o LangSmith. ✅
8. Langfuse self-hosted no docker-compose. ✅

## Estrutura

```
.
├── docker-compose.yml
├── docker-compose.langfuse.yml  # Langfuse self-hosted (opcional)
├── docs/                 # imagens da documentação
├── .env.example
├── scenarios/            # testes automatizados dos cenários (pytest)
├── scripts/              # demonstrações por linha de comando
└── services/
    ├── account-api/      # Go
    ├── auth-server/      # Go
    ├── tool-gateway/     # Go
    ├── mcp-server/       # Go
    ├── audit/            # Go
    ├── agent/            # Python
    └── ui/               # TypeScript + React
```
