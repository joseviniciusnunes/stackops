package runlog

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func TestAppendEList(t *testing.T) {
	s := newTestStore(t)
	base := time.Now()

	for i := 0; i < 3; i++ {
		run := Run{
			JobID:     "j1",
			StartedAt: base.Add(time.Duration(i) * time.Second),
			EndedAt:   base.Add(time.Duration(i)*time.Second + time.Millisecond),
			ExitCode:  i,
			Success:   i == 0,
			Output:    fmt.Sprintf("saida-%d", i),
		}
		if err := s.Append(run); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}

	runs, err := s.List("j1")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(runs) != 3 {
		t.Fatalf("esperava 3 execuções, obteve %d", len(runs))
	}
	// mais recentes primeiro
	if runs[0].Output != "saida-2" || runs[2].Output != "saida-0" {
		t.Fatalf("ordenação incorreta: %+v", runs)
	}
}

func TestListJobInexistente(t *testing.T) {
	s := newTestStore(t)
	runs, err := s.List("nao-existe")
	if err != nil {
		t.Fatalf("List não deveria falhar para job sem histórico: %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("esperava histórico vazio, obteve %d", len(runs))
	}
}

func TestPruneMantemApenasMaxRuns(t *testing.T) {
	s := newTestStore(t)
	base := time.Now()

	for i := 0; i < MaxRuns+10; i++ {
		run := Run{
			JobID:     "j1",
			StartedAt: base.Add(time.Duration(i) * time.Second),
			Output:    fmt.Sprintf("run-%d", i),
		}
		if err := s.Append(run); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}

	runs, err := s.List("j1")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(runs) != MaxRuns {
		t.Fatalf("histórico deveria ser limitado a %d, obteve %d", MaxRuns, len(runs))
	}
	// as mais antigas foram descartadas
	if runs[0].Output != fmt.Sprintf("run-%d", MaxRuns+9) {
		t.Errorf("execução mais recente incorreta: %q", runs[0].Output)
	}
	if runs[len(runs)-1].Output != "run-10" {
		t.Errorf("execução mais antiga deveria ser run-10, obteve %q", runs[len(runs)-1].Output)
	}
}

func TestAppendMesmoInstante(t *testing.T) {
	s := newTestStore(t)
	at := time.Now()

	for i := 0; i < 3; i++ {
		if err := s.Append(Run{JobID: "j1", StartedAt: at, Output: fmt.Sprintf("r%d", i)}); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}

	runs, err := s.List("j1")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(runs) != 3 {
		t.Fatalf("execuções no mesmo instante não deveriam se sobrescrever, obteve %d", len(runs))
	}
}

func TestDelete(t *testing.T) {
	s := newTestStore(t)
	if err := s.Append(Run{JobID: "j1", StartedAt: time.Now(), Output: "x"}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := s.Delete("j1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	runs, err := s.List("j1")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("histórico deveria ter sido removido, obteve %d", len(runs))
	}
}

func TestPersisteEntreInstancias(t *testing.T) {
	dir := t.TempDir()
	s1, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s1.Append(Run{JobID: "j1", StartedAt: time.Now(), Output: "persistido"}); err != nil {
		t.Fatalf("Append: %v", err)
	}

	// simula reinício do processo: novo store sobre o mesmo diretório
	s2, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	runs, err := s2.List("j1")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(runs) != 1 || runs[0].Output != "persistido" {
		t.Fatalf("histórico deveria persistir entre instâncias: %+v", runs)
	}
}

func TestIgnoraArquivosInvalidos(t *testing.T) {
	s := newTestStore(t)
	if err := s.Append(Run{JobID: "j1", StartedAt: time.Now(), Output: "valido"}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	dir := filepath.Join(s.dir, "j1")
	if err := os.WriteFile(filepath.Join(dir, "corrompido.json"), []byte("{nao é json"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignorar.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	runs, err := s.List("j1")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(runs) != 1 || runs[0].Output != "valido" {
		t.Fatalf("deveria ignorar arquivos inválidos: %+v", runs)
	}
}
