package store

import (
	"bufio"
	"os"
	"path/filepath"
	"testing"
)

func TestAddQuerySubscribe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	s, err := New(path, 3)
	if err != nil {
		t.Fatal(err)
	}
	ch, cancel := s.Subscribe()
	defer cancel()
	for i, tr := range []string{"a", "b", "a", "a"} {
		s.Add(Event{TraceID: tr, Source: "x", Type: "t", Detail: map[string]any{"i": i}})
	}
	if got := len(s.Query("", 0, 0)); got != 3 {
		t.Errorf("anel deveria guardar 3, tem %d", got)
	}
	if got := s.Query("a", 2, 0); len(got) != 2 || got[0].ID != 3 {
		t.Errorf("filtro por trace e after: %+v", got)
	}
	if e := <-ch; e.ID != 1 {
		t.Errorf("assinante recebeu %d", e.ID)
	}
	f, _ := os.Open(path)
	defer f.Close()
	n := 0
	for sc := bufio.NewScanner(f); sc.Scan(); n++ {
	}
	if n != 4 {
		t.Errorf("arquivo deveria ter 4 linhas, tem %d", n)
	}
}

func TestValidate(t *testing.T) {
	for _, e := range []Event{{Type: "t"}, {Source: "s"}, {Source: "s", Type: "t", Decision: "talvez"}} {
		if e.Validate() == nil {
			t.Errorf("deveria recusar %+v", e)
		}
	}
	if (&Event{Source: "s", Type: "t", Decision: "denied"}).Validate() != nil {
		t.Error("evento válido recusado")
	}
}
