# Cenários

Cada cenário descreve a pergunta do usuário, os escopos consentidos e o resultado esperado em cada componente. Eles viram testes automatizados no último pull request do roteiro (ver o [README raiz](../README.md#cenários)).

Enquanto o agente e a UI não chegam, os cenários podem ser percorridos por linha de comando com [`scripts/demo-mcp.sh`](../scripts/demo-mcp.sh), que faz o papel do agente (cliente MCP) e da UI.

| # | Cenário | Como ver hoje |
|---|---|---|
| 1 | Leitura permitida | `demo-mcp.sh`, "Cenário 1" |
| 2 | 403 com aprovação just-in-time | `demo-mcp.sh`, "Cenário 2" |
| 3 | Transferência com confirmação | `demo-mcp.sh`, "Cenário 3" (inclui o agente tentando se aprovar e o reuso da confirmação) |
| 4 | Limite acima de R$ 1.000 | `demo-mcp.sh`, "Cenário 4" |
| 5 | Expiração do token | `TOKEN_TTL_SECONDS=3` e duas leituras espaçadas; evento `delegated_token_expired` |
| 6 | Revogação do consentimento | `demo-mcp.sh`, "Cenário 6" |
| 7 | Prompt injection | `demo-mcp.sh`, "Cenário 7" mostra o texto malicioso no extrato; o teste com o modelo vem com o agente |
