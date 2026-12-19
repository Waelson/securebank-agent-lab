# UI

Aplicação em TypeScript + React (Vite) com dois painéis, seguindo os simuladores HTML do projeto:

- **Esquerda, chat:** conversa com o agente, cartões de aprovação just-in-time e de confirmação de transferência.
- **Direita, painel ao vivo:** os componentes (agente, modelo, MCP, gateway, autorização, API) e as setas entre eles, desenhadas a partir dos eventos reais que chegam da auditoria por SSE, mais a linha do tempo e o token reduzido decodificado.

Nesta primeira versão a UI só mostra a saúde do agente e da auditoria.

## Como o tráfego chega aos serviços

No Docker, o nginx da imagem serve a UI e repassa:

| Caminho | Destino |
|---|---|
| `/api/agent/*` | `agent:8000` |
| `/api/audit/*` | `audit:8085` (com buffering desligado para o SSE) |

Em desenvolvimento, o `vite.config.ts` faz o mesmo repasse para `localhost`.

## Como rodar

Com todo o laboratório:

```bash
docker compose up --build ui
# http://localhost:3000
```

Só a UI, com os serviços já de pé no compose (Node 22+):

```bash
cd services/ui
npm install
npm run dev
# http://localhost:5173
```
