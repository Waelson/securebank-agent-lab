package bank

import (
	"errors"
	"testing"
	"time"
)

func TestParseFormatBRL(t *testing.T) {
	for in, want := range map[string]int64{"200": 20000, "200.5": 20050, "1234,56": 123456, "0.01": 1} {
		got, err := ParseBRL(in)
		if err != nil || got != want {
			t.Errorf("ParseBRL(%q) = %d, %v; esperava %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "-10", "+10", "1.234", "abc", "10."} {
		if _, err := ParseBRL(in); err == nil {
			t.Errorf("ParseBRL(%q) deveria falhar", in)
		}
	}
	if FormatBRL(523075) != "5230.75" || FormatBRL(-1500) != "-15.00" {
		t.Error("FormatBRL")
	}
}

func TestTransfer(t *testing.T) {
	b := New(time.Now)
	tx, bal, err := b.Transfer("ana", "9999-9", 20000, "")
	if err != nil || bal != 503075 || tx.Amount != -20000 {
		t.Fatalf("%v %d %v", tx, bal, err)
	}
	if _, _, err := b.Transfer("ana", "9999-9", 99999999, ""); !errors.Is(err, ErrInsufficient) {
		t.Errorf("esperava saldo insuficiente: %v", err)
	}
	if _, _, err := b.Transfer("ana", "12345-6", 100, ""); !errors.Is(err, ErrSameAccount) {
		t.Errorf("esperava conta igual: %v", err)
	}
}
