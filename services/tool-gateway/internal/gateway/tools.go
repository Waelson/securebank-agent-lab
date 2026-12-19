package gateway

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// Tool é uma ferramenta exposta ao agente. O mapeamento ferramenta para
// escopo fica aqui, no gateway, e não no agente nem no MCP.
type Tool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Scope       string         `json:"scope"`
	Write       bool           `json:"write"`
	InputSchema map[string]any `json:"inputSchema"`

	build func(sub string, args map[string]any) (apiCall, error)
}

// apiCall é a chamada que a ferramenta faz na API de conta.
type apiCall struct {
	Method  string
	Path    string
	Body    map[string]any
	Amount  int64  // centavos; só para escrita
	Summary string // texto mostrado ao usuário na confirmação
}

// Tools devolve o catálogo de ferramentas.
func Tools() []Tool {
	return []Tool{
		{
			Name: "consultar_saldo", Title: "Consultar saldo", Scope: "saldo:read",
			Description: "Consulta o saldo atual da conta corrente do usuário.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
			build: func(sub string, _ map[string]any) (apiCall, error) {
				return apiCall{Method: http.MethodGet, Path: "/accounts/" + sub + "/balance"}, nil
			},
		},
		{
			Name: "consultar_extrato", Title: "Consultar extrato", Scope: "extrato:read",
			Description: "Lista os últimos lançamentos da conta corrente do usuário, do mais recente ao mais antigo.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limite": map[string]any{"type": "integer", "minimum": 1, "maximum": 50, "default": 10, "description": "Quantidade de lançamentos."},
				},
				"additionalProperties": false,
			},
			build: func(sub string, args map[string]any) (apiCall, error) {
				limit := 10
				if v, ok := args["limite"]; ok {
					f, ok := v.(float64)
					if !ok || f != float64(int(f)) || f < 1 || f > 50 {
						return apiCall{}, fmt.Errorf("limite deve ser um inteiro entre 1 e 50")
					}
					limit = int(f)
				}
				return apiCall{Method: http.MethodGet, Path: "/accounts/" + sub + "/statement?limit=" + strconv.Itoa(limit)}, nil
			},
		},
		{
			Name: "realizar_transferencia", Title: "Realizar transferência", Scope: "transferencia:write", Write: true,
			Description: "Transfere dinheiro da conta do usuário para outra conta. Sempre exige confirmação do usuário.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"valor":         map[string]any{"type": "string", "pattern": `^\d+([.,]\d{1,2})?$`, "description": "Valor em reais, por exemplo \"200.00\"."},
					"conta_destino": map[string]any{"type": "string", "description": "Número da conta de destino, por exemplo \"9999-9\"."},
					"descricao":     map[string]any{"type": "string", "maxLength": 80, "description": "Descrição opcional."},
				},
				"required":             []string{"valor", "conta_destino"},
				"additionalProperties": false,
			},
			build: func(sub string, args map[string]any) (apiCall, error) {
				valor, _ := args["valor"].(string)
				dest, _ := args["conta_destino"].(string)
				desc, _ := args["descricao"].(string)
				cents, err := parseBRL(valor)
				if err != nil || cents == 0 {
					return apiCall{}, fmt.Errorf("valor inválido: %q", valor)
				}
				dest = strings.TrimSpace(dest)
				if dest == "" || len(dest) > 20 {
					return apiCall{}, fmt.Errorf("conta_destino inválida")
				}
				if len(desc) > 80 {
					return apiCall{}, fmt.Errorf("descricao muito longa")
				}
				return apiCall{
					Method:  http.MethodPost,
					Path:    "/accounts/" + sub + "/transfers",
					Body:    map[string]any{"valor": formatBRL(cents), "conta_destino": dest, "descricao": desc},
					Amount:  cents,
					Summary: fmt.Sprintf("Transferir R$ %s para a conta %s", formatBRLHuman(cents), dest),
				}, nil
			},
		},
	}
}

func parseBRL(s string) (int64, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
	whole, frac, hasFrac := strings.Cut(s, ".")
	if whole == "" || strings.ContainsAny(whole, "+-") {
		return 0, fmt.Errorf("valor inválido")
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w > 1_000_000_000 {
		return 0, fmt.Errorf("valor inválido")
	}
	var f int64
	if hasFrac {
		if len(frac) == 0 || len(frac) > 2 {
			return 0, fmt.Errorf("valor inválido")
		}
		if len(frac) == 1 {
			frac += "0"
		}
		if f, err = strconv.ParseInt(frac, 10, 64); err != nil {
			return 0, fmt.Errorf("valor inválido")
		}
	}
	return w*100 + f, nil
}

func formatBRL(c int64) string { return fmt.Sprintf("%d.%02d", c/100, c%100) }

// formatBRLHuman formata 123456 como "1.234,56".
func formatBRLHuman(c int64) string {
	whole := strconv.FormatInt(c/100, 10)
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	return fmt.Sprintf("%s,%02d", b.String(), c%100)
}
