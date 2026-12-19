package gateway

import "strings"

// mask esconde dados sensíveis antes de o resultado voltar ao modelo.
// Devolve os campos mascarados, para a auditoria.
func mask(v any) (any, []string) {
	var masked []string
	var walk func(path string, v any) any
	walk = func(path string, v any) any {
		switch t := v.(type) {
		case map[string]any:
			out := make(map[string]any, len(t))
			for k, x := range t {
				p := k
				if path != "" {
					p = path + "." + k
				}
				switch {
				case k == "cpf":
					if s, ok := x.(string); ok {
						out[k] = maskCPF(s)
						masked = append(masked, p)
						continue
					}
				case k == "numero" && strings.HasSuffix(path, "conta"):
					if s, ok := x.(string); ok {
						out[k] = maskAccount(s)
						masked = append(masked, p)
						continue
					}
				}
				out[k] = walk(p, x)
			}
			return out
		case []any:
			out := make([]any, len(t))
			for i, x := range t {
				out[i] = walk(path+"[]", x)
			}
			return out
		}
		return v
	}
	return walk("", v), dedupe(masked)
}

// maskCPF transforma "123.456.789-09" em "***.456.789-**".
func maskCPF(s string) string {
	if len(s) == 14 && s[3] == '.' && s[7] == '.' && s[11] == '-' {
		return "***" + s[3:12] + "**"
	}
	return "***"
}

// maskAccount mantém só os três últimos caracteres: "12345-6" vira "***45-6".
func maskAccount(s string) string {
	if len(s) <= 3 {
		return "***"
	}
	return "***" + s[len(s)-4:]
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
