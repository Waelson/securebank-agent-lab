# Agente

Serviço em Python (FastAPI) que conversa com o usuário e usa o modelo da **OpenAI** para decidir quais ferramentas chamar. Ele é um **cliente MCP**: descobre e executa ferramentas pelo servidor MCP, sem acesso direto à API do banco.

## Responsabilidades

- Receber as mensagens do chat da UI junto com o token do usuário.
- Chamar `tools/list` no MCP e converter o catálogo para o formato de *function calling* da OpenAI.
- Rodar o laço de raciocínio: o modelo sugere uma chamada, o agente executa via `tools/call`, devolve o resultado ao modelo e repete até a resposta final.
- Tratar 403 e confirmação pendente devolvendo à UI o pedido de aprovação, sem tentar contornar.
- Tratar o conteúdo das ferramentas como **dado**, não como instrução (cenário de prompt injection).
- Publicar eventos na auditoria (`agent -> model`, `agent -> mcp-server`).

## Endpoints (planejados)

| Método | Rota | Descrição |
|---|---|---|
| GET | `/healthz` | Saúde do serviço e se a chave da OpenAI está configurada (já disponível). |
| POST | `/chat` | Recebe uma mensagem e devolve a resposta do agente. |

## Configuração

A chave fica no `.env` da raiz, que o docker-compose injeta neste serviço. Nunca commite o `.env`.

| Variável | Padrão | Descrição |
|---|---|---|
| `OPENAI_API_KEY` | vazio | Chave da OpenAI. |
| `OPENAI_MODEL` | `gpt-4o-mini` | Modelo usado. |
| `MCP_SERVER_URL` | `http://mcp-server:8084` | Servidor MCP. |
| `AUDIT_URL` | `http://audit:8085` | Destino dos eventos de auditoria. |

## Como rodar

Com todo o laboratório:

```bash
docker compose up --build agent
```

Só este serviço, fora do Docker (Python 3.12+):

```bash
cd services/agent
python -m venv .venv && source .venv/bin/activate
pip install -r requirements.txt
uvicorn app.main:app --reload --port 8000
curl localhost:8000/healthz
```
