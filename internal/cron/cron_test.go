package cron

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/joseviniciusnunes/stackops/internal/runlog"
	"github.com/joseviniciusnunes/stackops/internal/store"
)

// newTestScheduler cria um scheduler com histórico em diretório temporário.
func newTestScheduler(t *testing.T) *Scheduler {
	t.Helper()
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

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
	s := newTestScheduler(t)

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
	s := newTestScheduler(t)
	if err := s.Upsert(store.Job{ID: "j1", Name: "x", Schedule: "invalido", Command: "echo"}); err == nil {
		t.Fatal("agendamento inválido deveria ser rejeitado")
	}
}

func TestDelete(t *testing.T) {
	s := newTestScheduler(t)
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
	s := newTestScheduler(t)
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
	s := newTestScheduler(t)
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
	s := newTestScheduler(t)
	_ = s.Upsert(store.Job{ID: "j1", Name: "x", Schedule: "@daily", Command: "true", Enabled: true})
	for i := 0; i < runlog.MaxRuns+5; i++ {
		s.execute("j1")
	}
	if got := len(s.Runs("j1")); got != runlog.MaxRuns {
		t.Fatalf("histórico deveria ser limitado a %d, obteve %d", runlog.MaxRuns, got)
	}
}

func TestLoadJobs(t *testing.T) {
	s := newTestScheduler(t)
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
	s := newTestScheduler(t)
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
	s := newTestScheduler(t)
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

func TestTimeout(t *testing.T) {
	if got := Timeout(store.Job{TimeoutSeconds: 90}); got != 90*time.Second {
		t.Errorf("timeout do job deveria ser 90s, obteve %v", got)
	}
	// job sem timeout definido (criado antes do campo existir) usa o padrão
	if got := Timeout(store.Job{}); got != DefaultTimeoutSeconds*time.Second {
		t.Errorf("timeout padrão deveria ser %ds, obteve %v", DefaultTimeoutSeconds, got)
	}
}

func TestValidateTimeout(t *testing.T) {
	if err := ValidateTimeout(60); err != nil {
		t.Errorf("timeout 60 deveria ser válido: %v", err)
	}
	for _, v := range []int{0, -1} {
		if err := ValidateTimeout(v); err == nil {
			t.Errorf("timeout %d deveria ser inválido", v)
		}
	}
}

func TestExecuteRespeitaTimeout(t *testing.T) {
	s := newTestScheduler(t)
	_ = s.Upsert(store.Job{
		ID: "j1", Name: "lento", Schedule: "@daily",
		Command: "sleep 5", Enabled: true, TimeoutSeconds: 1,
	})

	start := time.Now()
	s.execute("j1")
	elapsed := time.Since(start)

	if elapsed > 3*time.Second {
		t.Fatalf("execução deveria ser interrompida pelo timeout, levou %v", elapsed)
	}
	runs := s.Runs("j1")
	if len(runs) != 1 {
		t.Fatalf("esperava 1 execução, obteve %d", len(runs))
	}
	if runs[0].Success {
		t.Fatalf("execução interrompida não deveria ter sucesso: %+v", runs[0])
	}
	if !runs[0].TimedOut {
		t.Errorf("execução deveria estar marcada como timeout: %+v", runs[0])
	}
	if !strings.Contains(runs[0].Output, "[timeout]") {
		t.Errorf("saída deveria indicar o timeout, veio: %q", runs[0].Output)
	}
}

func TestExecuteFalhaNaoMarcaTimeout(t *testing.T) {
	s := newTestScheduler(t)
	_ = s.Upsert(store.Job{
		ID: "j1", Name: "falha", Schedule: "@daily",
		Command: "exit 7", Enabled: true, TimeoutSeconds: 30,
	})

	s.execute("j1")

	runs := s.Runs("j1")
	if len(runs) != 1 {
		t.Fatalf("esperava 1 execução, obteve %d", len(runs))
	}
	if runs[0].TimedOut {
		t.Errorf("falha do comando não deveria ser marcada como timeout: %+v", runs[0])
	}
	if runs[0].ExitCode != 7 {
		t.Errorf("exit code deveria ser 7, obteve %d", runs[0].ExitCode)
	}
}
