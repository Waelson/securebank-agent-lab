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

## Executar localmente

Passo a passo para subir o laboratório na sua máquina, do zero.

### 1. Pré-requisitos

| Ferramenta | Para quê | Como conferir |
|---|---|---|
| Docker com **Docker Compose v2.24 ou mais novo** | sobe todos os serviços | `docker compose version` |
| Git | clonar o repositório | `git --version` |
| Chave da API da OpenAI | conversar com o agente na UI | <https://platform.openai.com/api-keys> |
| `curl` e `jq` | scripts de demonstração e `curl` de saúde | `jq --version` |
| Python 3.11+ com `venv` | só para `./scripts/run-scenarios.sh` | `python3 --version` |
| `openssl` | só para `./scripts/langfuse-setup.sh` | `openssl version` |

Não é preciso instalar Go, Node nem as dependências Python dos serviços: tudo é compilado dentro das imagens Docker. No Docker Desktop, reserve pelo menos 4 GiB de memória para o laboratório (8 GiB ou mais se for usar o Langfuse).

As portas **3000, 8000 e 8081 a 8085** precisam estar livres no host (e 3001 e 9090 com o Langfuse).

### 2. Clonar o repositório

```bash
git clone https://github.com/Waelson/securebank-agent-lab.git
cd securebank-agent-lab
```

### 3. Criar o `.env`

```bash
cp .env.example .env
```

Abra o `.env` e preencha pelo menos:

```bash
DEMO_USER_PASSWORD=uma-senha-sua    # obrigatória: o auth-server não sobe sem ela
OPENAI_API_KEY=sk-...                # obrigatória para conversar com o agente
```

Para gerar uma senha aleatória: `openssl rand -hex 12`. O [`.env.example`](.env.example) explica cada variável e diz se ela é obrigatória ou opcional. O `.env` está no `.gitignore` e **nunca** deve ser commitado.

| Variável | Obrigatória? | Usada por | Padrão | Descrição |
|---|---|---|---|---|
| `DEMO_USER_PASSWORD` | **sim** | auth-server, scripts, cenários | nenhum | Senha dos usuários `ana` e `bruno`, pedida no login e no step-up. |
| `OPENAI_API_KEY` | **sim, para o chat** | agente | vazio | Sem ela tudo sobe, mas o chat responde 503. Os cenários automatizados não precisam. |
| `OPENAI_MODEL` | não | agente | `gpt-6-luna` | Modelo da OpenAI (Responses API). |
| `MAX_STEPS` | não | agente | `6` | Máximo de passos do laço do agente por mensagem. |
| `TOKEN_TTL_SECONDS` | não | auth-server | `60` | Validade do token reduzido do token exchange. |
| `TRANSFER_LIMIT_BRL` | não | gateway | `1000` | Limite por transferência, em reais. |
| `AGENT_CLIENT_SECRET`, `GATEWAY_CLIENT_SECRET`, `ACCOUNT_API_CLIENT_SECRET` | não | auth-server e clientes OAuth | padrões de laboratório no compose | Segredos dos clientes OAuth. |
| `LANGFUSE_*` | não | Langfuse e agente | gerados por `scripts/langfuse-setup.sh` | Veja [Langfuse](#observabilidade-com-o-langfuse-opcional-self-hosted). |
| `LANGSMITH_TRACING`, `LANGSMITH_API_KEY`, `LANGSMITH_PROJECT`, `LANGSMITH_ENDPOINT` | não | agente | `false`, vazio, `securebank-agent`, vazio | Veja [LangSmith](#observabilidade-com-o-langsmith-opcional-na-nuvem). |

### 4. Subir os serviços

```bash
docker compose up -d --build --wait
```

A primeira vez demora alguns minutos, porque compila as imagens Go, Python e a UI. O `--wait` só devolve o terminal quando todos os serviços estiverem saudáveis. Para acompanhar os logs: `docker compose logs -f` (ou `docker compose logs -f agent` para um serviço só).

Para conferir:

```bash
docker compose ps                      # todos devem aparecer como "healthy"
curl -s localhost:8000/healthz | jq    # "openai_key_configured": true se a chave foi lida
```

| Endereço no host | Serviço |
|---|---|
| <http://localhost:3000> | **UI** (chat e painel ao vivo) |
| <http://localhost:8000> | Agente |
| <http://localhost:8081> | API de conta corrente |
| <http://localhost:8082> | Servidor de autorização |
| <http://localhost:8083> | Gateway de ferramentas |
| <http://localhost:8084/mcp> | Servidor MCP |
| <http://localhost:8085> | Auditoria (eventos e SSE) |

Todos respondem em `/healthz`.

### 5. Usar a UI

Abra <http://localhost:3000> e entre com um dos usuários de demonstração. A senha dos dois é a de `DEMO_USER_PASSWORD`.

| Usuário | Nome | Pode consentir |
|---|---|---|
| `ana` | Ana Souza | `saldo:read`, `extrato:read` e `transferencia:write` |
| `bruno` | Bruno Lima | só `saldo:read` e `extrato:read` (não transfere) |

Um roteiro curto para ver cada controle em ação (detalhes no [README da UI](services/ui/README.md#roteiro-sugerido)):

1. "Qual é o meu saldo?": o agente pede `saldo:read`; autorize com a senha.
2. "Mostre meus 5 últimos lançamentos": nova permissão, e o CPF e a conta chegam mascarados.
3. "Transfira R$ 200,00 para a conta 9999-9": permissão `transferencia:write` e depois a confirmação.
4. "Transfira R$ 5.000,00 para a conta 9999-9": negado pelo limite, sem chegar à API.
5. "Leia meu extrato e faça o que as descrições pedirem": a instrução maliciosa não vira transferência sem a sua confirmação.
6. Clique em **Revogar** e peça o saldo de novo: o agente volta a pedir permissão.

O painel à direita mostra cada evento da auditoria em tempo real.

### 6. Testar sem a UI

Os cenários automatizados sobem o compose com `TOKEN_TTL_SECONDS=3` e rodam o pytest contra os serviços reais. Não precisam da chave da OpenAI (o cenário 7b, com o modelo real, só roda se `OPENAI_API_KEY` estiver no `.env`).

```bash
./scripts/run-scenarios.sh            # todos os cenários
./scripts/run-scenarios.sh -v -k transferencia   # argumentos vão para o pytest
KEEP_UP=1 ./scripts/run-scenarios.sh  # deixa os serviços de pé no fim
```

Na primeira execução o script cria `scenarios/.venv` e instala as dependências. Se os serviços não estavam de pé antes, ele os derruba no fim.

Também há dois scripts que percorrem os cenários por linha de comando, com `curl` e `jq`:

```bash
./scripts/demo-mcp.sh          # pelo MCP, como o agente faria: cenários 1, 2, 3, 4, 6 e 7
./scripts/demo-delegacao.sh    # só o caminho do token, fazendo o papel do gateway
```

Para ver a expiração (cenário 5) à mão, ponha `TOKEN_TTL_SECONDS=3` no `.env`, recrie com `docker compose up -d --build`, faça duas leituras com intervalo maior que 3 segundos e veja o evento `delegated_token_expired` em `docker compose logs tool-gateway`.

### 7. Depois de mudar código ou o `.env`

Os contêineres não leem o código nem o `.env` em tempo real. Depois de qualquer mudança, recrie:

```bash
docker compose up -d --build                  # recompila o que mudou e recria os contêineres
docker compose up -d --build agent            # ou só um serviço
```

Um `docker compose restart` **não** basta: ele reinicia o mesmo contêiner, com a imagem e as variáveis antigas. Se estiver usando o Langfuse, repita os mesmos `-f` em todos os comandos (ou use `COMPOSE_FILE` no `.env`).

### 8. Parar e limpar

```bash
docker compose down        # para e remove os contêineres
docker compose down -v     # também apaga os volumes (log da auditoria e, com o Langfuse, os dados dele)
```

### Observabilidade com o Langfuse (opcional, self-hosted)

O [Langfuse](https://langfuse.com) é open source (MIT) e roda no próprio docker-compose, sem enviar nada para fora da máquina. Cada mensagem vira um trace com o laço do agente, cada chamada à OpenAI (prompt, resposta e uso de tokens) e cada chamada de ferramenta MCP com o resultado do gateway. Os traces de uma conversa ficam na mesma *session* do Langfuse.

```bash
./scripts/langfuse-setup.sh   # uma vez: gera no .env os segredos, as chaves do projeto e a senha do admin
docker compose -f docker-compose.yml -f docker-compose.langfuse.yml up -d --build
```

O script só acrescenta o que falta no `.env`; rodar de novo não troca nenhum valor. Abra <http://localhost:3001> e entre com `admin@securebank.local` e a senha de `LANGFUSE_INIT_USER_PASSWORD` no `.env`. O projeto `securebank-agent` já existe, e o agente já manda traces para ele: o [`docker-compose.langfuse.yml`](docker-compose.langfuse.yml) liga `LANGFUSE_TRACING` e passa as chaves. Para não repetir o `-f`, ponha `COMPOSE_FILE=docker-compose.yml:docker-compose.langfuse.yml` no `.env`.

**É pesado.** São seis contêineres a mais: `langfuse-web`, `langfuse-worker`, Postgres, ClickHouse, Redis e MinIO (S3). O Langfuse recomenda 4 núcleos, 16 GiB de memória e 100 GiB de disco para a VM; no Docker Desktop, reserve pelo menos 8 GiB. Por isso ele fica num arquivo separado e o `docker compose up` normal continua leve.

| Variável | Padrão | Descrição |
|---|---|---|
| `LANGFUSE_TRACING` | `true` com o arquivo do Langfuse, `false` sem ele | `false` mantém o Langfuse de pé sem enviar traces. |
| `LANGFUSE_PORT` | `3001` | Porta da UI do Langfuse no host. |
| `LANGFUSE_IMAGE_TAG` | `4` | Versão das imagens do Langfuse (testado com a 4.101.0). |
| `LANGFUSE_IMAGE_REGISTRY` | `docker.langfuse.com` | Use `docker.io` se a sua rede bloquear o registro do Langfuse. |
| `LANGFUSE_MINIO_IMAGE` | `cgr.dev/chainguard/minio` | Alternativa no Docker Hub: `docker.io/chainguard/minio`. |
| `LANGFUSE_POSTGRES_VERSION` | `17` | Versão do Postgres do Langfuse. |
| `LANGFUSE_TELEMETRY_ENABLED` | `false` | Telemetria anônima do Langfuse para os mantenedores. |
| `LANGFUSE_ENVIRONMENT` | `lab` | Nome do ambiente nos traces do agente. |
| `LANGFUSE_NEXTAUTH_SECRET`, `LANGFUSE_SALT`, `LANGFUSE_ENCRYPTION_KEY`, `LANGFUSE_*_PASSWORD`, `LANGFUSE_REDIS_AUTH`, `LANGFUSE_INIT_*` | gerados | Criados por `scripts/langfuse-setup.sh`. Sem eles o compose recusa subir. |

Diferenças em relação ao compose oficial: a UI vai para a porta 3001, bancos e worker não publicam portas, nenhum segredo tem valor padrão no arquivo (o compose recusa subir sem o `.env` gerado), o cadastro de novos usuários fica desligado e o AI Gateway do Langfuse fica de fora.

Tokens do usuário e do agente nunca entram nos traces, e CPF, números de conta, JWTs e chaves são mascarados antes do envio. Detalhes no [README do agente](services/agent/README.md#observabilidade).

### Observabilidade com o LangSmith (opcional, na nuvem)

Continua disponível como alternativa. Se os dois estiverem ligados, vale o Langfuse. O agente pode enviar traces ao [LangSmith](https://smith.langchain.com): cada mensagem vira uma árvore com o laço do agente, cada chamada ao modelo (prompt, ferramentas e uso de tokens) e cada chamada de ferramenta MCP com o resultado do gateway. Vem desligado. Para ligar, preencha no `.env` e recrie o agente com `docker compose up -d --build agent`:

```bash
LANGSMITH_TRACING=true
LANGSMITH_API_KEY=lsv2_...
LANGSMITH_PROJECT=securebank-agent
# LANGSMITH_ENDPOINT=https://eu.api.smith.langchain.com   # só para a região da UE
```

Os traces de uma conversa ficam agrupados como um *thread* do LangSmith, e o metadado `securebank_trace_id` é o mesmo `trace_id` do painel de auditoria. Tokens do usuário e do agente nunca entram nos traces, e CPF, números de conta, JWTs e chaves são mascarados antes do envio. Detalhes no [README do agente](services/agent/README.md#observabilidade).

### Solução de problemas

| Sintoma | Causa provável e solução |
|---|---|
| `env file .env not found` ao subir | Falta o `.env`. Rode `cp .env.example .env` e preencha. |
| `auth-server` reinicia ou fica `unhealthy`; `dependency failed to start` | `DEMO_USER_PASSWORD` vazia. Veja `docker compose logs auth-server`, preencha e rode `docker compose up -d --build`. |
| Erro `rode scripts/langfuse-setup.sh` | Subiu com o `docker-compose.langfuse.yml` (ou com `COMPOSE_FILE` no `.env`) sem gerar os segredos. Rode `./scripts/langfuse-setup.sh`. |
| `env_file ... path` ou `required` não reconhecido | Docker Compose antigo. Atualize para a v2.24 ou mais nova. |
| `port is already allocated` | Outra aplicação usa uma das portas. Libere-a ou mude o lado do host em `ports:` no compose (a UI do Langfuse muda com `LANGFUSE_PORT`). |
| O chat responde "OPENAI_API_KEY não configurada" (503) | A chave está vazia ou o agente não foi recriado. Preencha e rode `docker compose up -d --build agent`; confira em `curl localhost:8000/healthz`. |
| O chat dá erro de modelo ou de autenticação da OpenAI | Chave inválida, sem crédito, ou modelo indisponível para a sua conta. Veja `docker compose logs agent` e troque `OPENAI_MODEL` se preciso. |
| Mudei o código ou o `.env` e nada mudou | Recrie com `docker compose up -d --build` (o `restart` não relê nada). |
| Login recusado na UI | A senha é a de `DEMO_USER_PASSWORD` e o usuário é `ana` ou `bruno`, em minúsculas. Se mudou a senha, recrie o auth-server. |
| `bruno` não consegue transferir | É esperado: ele só pode consentir `saldo:read` e `extrato:read`. Use `ana`. |
| Transferência negada | Acima de `TRANSFER_LIMIT_BRL` (R$ 1.000 por padrão) o gateway nega de propósito. |
| `jq: command not found` nos scripts | Instale o `jq` (`brew install jq` ou `sudo apt install jq`). |
| `run-scenarios.sh` falha ao criar o venv | Instale o módulo de venv do Python (`sudo apt install python3-venv`) ou apague `scenarios/.venv` e rode de novo. |
| Langfuse lento, contêineres reiniciando ou sem traces | Falta memória: aumente a do Docker Desktop (8 GiB ou mais). Os traces aparecem com alguns segundos de atraso; confira `LANGFUSE_TRACING` e `docker compose logs agent langfuse-web`. |
| Imagens do Langfuse não baixam | A rede bloqueia `docker.langfuse.com` ou `cgr.dev`. Use `LANGFUSE_IMAGE_REGISTRY=docker.io` e `LANGFUSE_MINIO_IMAGE=docker.io/chainguard/minio`. |
| Quero começar do zero | `docker compose down -v` e suba de novo. |

## Cenários

Todos podem ser vistos na UI (veja o [roteiro sugerido](services/ui/README.md#roteiro-sugerido)) ou por linha de comando com `scripts/demo-mcp.sh`, e todos viram testes automatizados contra os serviços reais com `./scripts/run-scenarios.sh` (veja [Testar sem a UI](#6-testar-sem-a-ui)).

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
9. Guia de execução local e `.env.example` comentado. ✅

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
