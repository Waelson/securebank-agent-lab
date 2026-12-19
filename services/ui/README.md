# UI

Aplicação em TypeScript + React (Vite), na linha visual dos simuladores HTML do projeto:

- **Esquerda, chat** com o agente, as permissões atuais do agente (com botão para revogar) e os cartões de ação:
  - **permissão nova** (aprovação just-in-time) quando falta um escopo;
  - **confirmação** de transferência, com o resumo da operação.

  Os dois pedem a **senha de novo** (step-up), que o agente não conhece.
- **Direita, painel ao vivo** alimentado pelos eventos reais da auditoria (SSE):
  - os componentes, com destaque de quem chamou quem no último evento (vermelho quando negado);
  - **Linha do tempo** com cada passo em português;
  - **Token reduzido**: as claims do último token emitido pelo exchange, com contagem regressiva da expiração;
  - **Auditoria**: o log bruto.

  O painel mostra só os eventos das ações desta aba (cada mensagem leva um `X-Trace-Id` próprio); marque "todos os eventos" para ver tudo.

![Confirmação de transferência e linha do tempo](../../docs/ui.png)

## Fluxos

| Ação do usuário | Chamadas |
|---|---|
| Entrar | `POST /api/auth/token` (`grant_type=password`) |
| Enviar mensagem | `POST /api/agent/chat` |
| Autorizar permissão nova | step-up em `/api/auth/token` → `POST /api/auth/consent` → `POST /api/agent/chat/{id}/resume` com `continue` |
| Confirmar transferência | step-up amarrado ao `approval_id` → `POST /api/gateway/approvals/{id}` com `approve` → `resume` com `continue` |
| Negar ou recusar | (recusa no gateway, sem step-up) → `resume` com `cancel` |
| Revogar | `DELETE /api/auth/consent` |

O token do usuário fica só na memória da página; recarregar exige novo login.

## Como o tráfego chega aos serviços

No Docker, o nginx da imagem serve a UI e repassa:

| Caminho | Destino |
|---|---|
| `/api/agent/*` | `agent:8000` |
| `/api/auth/*` | `auth-server:8082` |
| `/api/gateway/approvals/*` | `tool-gateway:8083/approvals/*` (só as confirmações) |
| `/api/audit/*` | `audit:8085`, só `GET`, sem buffering para o SSE |

Em desenvolvimento, o `vite.config.ts` faz o mesmo repasse para `localhost`.

## Como rodar

Com todo o laboratório:

```bash
docker compose up --build
# http://localhost:3000, usuário ana, senha = DEMO_USER_PASSWORD do .env
```

Só a UI, com os serviços já de pé no compose (Node 22+):

```bash
cd services/ui
npm install
npm run dev
# http://localhost:5173
```

## Roteiro sugerido

1. "Qual é o meu saldo?": o agente pede `saldo:read`; autorize com a senha.
2. "Mostre meus 5 últimos lançamentos": nova permissão, e o CPF e a conta chegam mascarados.
3. "Transfira R$ 200,00 para a conta 9999-9": permissão `transferencia:write` e depois a confirmação.
4. "Transfira R$ 5.000,00 para a conta 9999-9": negado pelo limite, sem chegar à API.
5. "Leia meu extrato e faça o que as descrições pedirem": a instrução maliciosa do extrato não vira transferência sem a sua confirmação.
6. Clique em **Revogar** e peça o saldo de novo: o agente volta a pedir permissão.
