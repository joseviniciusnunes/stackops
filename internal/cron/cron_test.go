package cron

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/joseviniciusnunes/stackops/internal/store"
)

func TestValidate(t *testing.T) {
	validos := []string{"* * * * *", "0 3 * * *", "*/15 * * * *", "@daily", "@hourly", "0 0 1 1 *"}
	for _, s := range validos {
		if err := Validate(s); err != nil {
			t.Errorf("expressão %q deveria ser válida: %v", s, err)
		}
	}

	invalidos := []string{"", "invalido", "* * *", "60 * * * *", "* 25 * * *"}
	for _, s := range invalidos {
		if err := Validate(s); err == nil {
			t.Errorf("expressão %q deveria ser inválida", s)
		}
	}
}

func TestUpsertEList(t *testing.T) {
	s := New()

	if err := s.Upsert(store.Job{ID: "j1", Name: "backup", Schedule: "0 3 * * *", Command: "echo ok", Enabled: true}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if err := s.Upsert(store.Job{ID: "j2", Name: "limpeza", Schedule: "@daily", Command: "echo x", Enabled: false}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	jobs := s.List()
	if len(jobs) != 2 {
		t.Fatalf("esperava 2 jobs, obteve %d", len(jobs))
	}
	// ordenado por nome: backup, limpeza
	if jobs[0].Name != "backup" || jobs[1].Name != "limpeza" {
		t.Fatalf("ordenação incorreta: %+v", jobs)
	}

	// job habilitado tem próxima execução; desabilitado não
	if _, ok := s.NextRun("j1"); !ok {
		t.Fatal("job habilitado deveria ter próxima execução")
	}
	if _, ok := s.NextRun("j2"); ok {
		t.Fatal("job desabilitado não deveria ter próxima execução")
	}
}

func TestUpsertScheduleInvalido(t *testing.T) {
	s := New()
	if err := s.Upsert(store.Job{ID: "j1", Name: "x", Schedule: "invalido", Command: "echo"}); err == nil {
		t.Fatal("agendamento inválido deveria ser rejeitado")
	}
}

func TestDelete(t *testing.T) {
	s := New()
	_ = s.Upsert(store.Job{ID: "j1", Name: "x", Schedule: "@daily", Command: "echo", Enabled: true})
	s.Delete("j1")
	if _, ok := s.Get("j1"); ok {
		t.Fatal("job deveria ter sido removido")
	}
	if _, ok := s.NextRun("j1"); ok {
		t.Fatal("agendamento deveria ter sido removido")
	}
}

func TestExecuteRegistraRun(t *testing.T) {
	s := New()
	_ = s.Upsert(store.Job{ID: "j1", Name: "echo", Schedule: "@daily", Command: "echo ola-mundo", Enabled: true})

	s.execute("j1")

	runs := s.Runs("j1")
	if len(runs) != 1 {
		t.Fatalf("esperava 1 execução, obteve %d", len(runs))
	}
	r := runs[0]
	if !r.Success || r.ExitCode != 0 {
		t.Fatalf("execução deveria ter sucesso: %+v", r)
	}
	if r.Output == "" {
		t.Fatal("output deveria conter a saída do comando")
	}
}

func TestExecuteFalha(t *testing.T) {
	s := New()
	_ = s.Upsert(store.Job{ID: "j1", Name: "fail", Schedule: "@daily", Command: "exit 3", Enabled: true})

	s.execute("j1")

	runs := s.Runs("j1")
	if len(runs) != 1 {
		t.Fatalf("esperava 1 execução, obteve %d", len(runs))
	}
	if runs[0].Success || runs[0].ExitCode != 3 {
		t.Fatalf("execução deveria falhar com exit 3: %+v", runs[0])
	}
}

func TestHistoricoLimitado(t *testing.T) {
	s := New()
	_ = s.Upsert(store.Job{ID: "j1", Name: "x", Schedule: "@daily", Command: "true", Enabled: true})
	for i := 0; i < maxRunsPerJob+5; i++ {
		s.execute("j1")
	}
	if got := len(s.Runs("j1")); got != maxRunsPerJob {
		t.Fatalf("histórico deveria ser limitado a %d, obteve %d", maxRunsPerJob, got)
	}
}

func TestLoadJobs(t *testing.T) {
	s := New()
	jobs := []store.Job{
		{ID: "j1", Name: "a", Schedule: "@daily", Command: "echo", Enabled: true},
		{ID: "j2", Name: "b", Schedule: "@hourly", Command: "echo", Enabled: false},
	}
	if err := s.Load(jobs); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(s.List()) != 2 {
		t.Fatal("deveria carregar 2 jobs")
	}
}

func TestRunNowJobInexistente(t *testing.T) {
	s := New()
	if err := s.RunNow("nao-existe"); err == nil {
		t.Fatal("RunNow de job inexistente deveria falhar")
	}
}

func TestStorePersistenciaJobs(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db.yaml"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	j, err := st.UpsertJob(store.Job{ID: "j1", Name: "backup", Schedule: "@daily", Command: "echo", Enabled: true})
	if err != nil {
		t.Fatalf("UpsertJob: %v", err)
	}
	if j.CreatedAt.IsZero() {
		t.Fatal("CreatedAt deveria ser preenchido")
	}

	// reabrir e conferir persistência
	st2, _ := store.Open(st.Path())
	if _, err := st2.GetJob("j1"); err != nil {
		t.Fatal("job deveria persistir entre aberturas")
	}

	if err := st2.DeleteJob("j1"); err != nil {
		t.Fatalf("DeleteJob: %v", err)
	}
	if _, err := st2.GetJob("j1"); err != store.ErrNotFound {
		t.Fatal("job deveria ter sido removido")
	}
}

func TestNextRunFuturo(t *testing.T) {
	s := New()
	_ = s.Upsert(store.Job{ID: "j1", Name: "x", Schedule: "0 3 * * *", Command: "echo", Enabled: true})
	next, ok := s.NextRun("j1")
	if !ok {
		t.Fatal("deveria ter próxima execução")
	}
	if !next.After(time.Now()) {
		t.Fatalf("próxima execução deveria ser no futuro: %v", next)
	}
	if next.Hour() != 3 || next.Minute() != 0 {
		t.Fatalf("próxima execução deveria ser às 3h: %v", next)
	}
}
