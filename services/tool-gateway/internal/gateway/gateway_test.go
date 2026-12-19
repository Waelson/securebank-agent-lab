package gateway

import (
	"testing"
	"time"
)

func TestMask(t *testing.T) {
	in := map[string]any{
		"cpf":   "123.456.789-09",
		"conta": map[string]any{"agencia": "0001", "numero": "12345-6"},
		"lancamentos": []any{
			map[string]any{"descricao": "Mercado", "numero": "não é conta"},
		},
	}
	out, fields := mask(in)
	m := out.(map[string]any)
	if m["cpf"] != "***.456.789-**" {
		t.Errorf("cpf: %v", m["cpf"])
	}
	if m["conta"].(map[string]any)["numero"] != "***45-6" {
		t.Errorf("conta: %v", m["conta"])
	}
	if l := m["lancamentos"].([]any)[0].(map[string]any); l["numero"] != "não é conta" {
		t.Errorf("campo fora de conta não deveria ser mascarado: %v", l)
	}
	if len(fields) != 2 {
		t.Errorf("campos mascarados: %v", fields)
	}
	if in["cpf"] != "123.456.789-09" {
		t.Error("mask não pode alterar o original")
	}
}

func TestApprovals(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	a := newApprovals(5*time.Minute, func() time.Time { return now })
	args := map[string]any{"valor": "200.00", "conta_destino": "9999-9"}
	ap := a.create("ana", "agent", "realizar_transferencia", args, "Transferir")

	if got, _ := a.consume(ap.ID, "ana", "realizar_transferencia", args); got.Status != StatusPending {
		t.Fatalf("antes de aprovar deveria estar pendente: %v", got.Status)
	}
	if _, err := a.decide(ap.ID, "bruno", true); err == nil {
		t.Error("outro usuário não pode decidir")
	}
	if _, err := a.decide(ap.ID, "ana", true); err != nil {
		t.Fatal(err)
	}
	other := map[string]any{"valor": "900.00", "conta_destino": "9999-9"}
	if _, err := a.consume(ap.ID, "ana", "realizar_transferencia", other); err != errApprovalMismatch {
		t.Errorf("argumentos diferentes deveriam ser recusados: %v", err)
	}
	if got, err := a.consume(ap.ID, "ana", "realizar_transferencia", args); err != nil || got.Status != StatusApproved {
		t.Fatalf("consumo: %v %v", got.Status, err)
	}
	if got, _ := a.consume(ap.ID, "ana", "realizar_transferencia", args); got.Status != StatusUsed {
		t.Errorf("uso único: %v", got.Status)
	}

	ap2 := a.create("ana", "agent", "realizar_transferencia", args, "Transferir")
	now = now.Add(6 * time.Minute)
	if _, err := a.decide(ap2.ID, "ana", true); err == nil {
		t.Error("confirmação expirada não pode ser aprovada")
	}
}

func TestTransferBuild(t *testing.T) {
	var tool Tool
	for _, x := range Tools() {
		if x.Name == "realizar_transferencia" {
			tool = x
		}
	}
	call, err := tool.build("ana", map[string]any{"valor": "1234,5", "conta_destino": " 9999-9 "})
	if err != nil {
		t.Fatal(err)
	}
	if call.Amount != 123450 || call.Path != "/accounts/ana/transfers" || call.Body["conta_destino"] != "9999-9" {
		t.Errorf("%+v", call)
	}
	if call.Summary != "Transferir R$ 1.234,50 para a conta 9999-9" {
		t.Errorf("resumo: %q", call.Summary)
	}
	for _, bad := range []map[string]any{
		{"valor": "-10", "conta_destino": "1"},
		{"valor": "0", "conta_destino": "1"},
		{"valor": "10", "conta_destino": ""},
		{"valor": 10.0, "conta_destino": "1"},
	} {
		if _, err := tool.build("ana", bad); err == nil {
			t.Errorf("deveria recusar %v", bad)
		}
	}
}

func TestExtratoLimite(t *testing.T) {
	tool := Tools()[1]
	if c, err := tool.build("ana", map[string]any{"limite": 3.0}); err != nil || c.Path != "/accounts/ana/statement?limit=3" {
		t.Errorf("%v %v", c.Path, err)
	}
	for _, bad := range []any{0.0, 51.0, 2.5, "3"} {
		if _, err := tool.build("ana", map[string]any{"limite": bad}); err == nil {
			t.Errorf("deveria recusar limite %v", bad)
		}
	}
}
