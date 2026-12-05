// Package cron agenda e executa comandos de terminal definidos pelo usuário.
package cron

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"sync"
	"syscall"
	"time"

	"github.com/joseviniciusnunes/stackops/internal/runlog"
	"github.com/joseviniciusnunes/stackops/internal/store"
	"github.com/robfig/cron/v3"
)

// Run é o registro de uma execução, persistido em disco pelo runlog.
type Run = runlog.Run

const (
	// maxOutput limita o tamanho do output guardado por execução.
	maxOutput = 64 * 1024
	// DefaultTimeoutSeconds é o timeout padrão de execução de um job.
	DefaultTimeoutSeconds = 60
)

// Timeout devolve a duração limite de execução do job. Jobs sem timeout
// definido (criados antes deste campo existir) usam o padrão.
func Timeout(j store.Job) time.Duration {
	if j.TimeoutSeconds <= 0 {
		return DefaultTimeoutSeconds * time.Second
	}
	return time.Duration(j.TimeoutSeconds) * time.Second
}

// ValidateTimeout verifica se o timeout informado é válido (obrigatório e > 0).
func ValidateTimeout(seconds int) error {
	if seconds <= 0 {
		return errors.New("timeout é obrigatório e deve ser maior que zero")
	}
	return nil
}

// Scheduler gerencia o agendamento e a execução dos jobs.
type Scheduler struct {
	mu      sync.Mutex
	cron    *cron.Cron
	entries map[string]cron.EntryID
	jobs    map[string]store.Job
	runs    *runlog.Store
}

// New cria um scheduler com parser de 5 campos (padrão do cron). O histórico de
// execuções é persistido em runsDir (um diretório por job).
func New(runsDir string) (*Scheduler, error) {
	runs, err := runlog.New(runsDir)
	if err != nil {
		return nil, err
	}
	return &Scheduler{
		cron:    cron.New(),
		entries: make(map[string]cron.EntryID),
		jobs:    make(map[string]store.Job),
		runs:    runs,
	}, nil
}

// Start inicia o loop do scheduler.
func (s *Scheduler) Start() { s.cron.Start() }

// Stop encerra o scheduler aguardando execuções em andamento.
func (s *Scheduler) Stop() context.Context { return s.cron.Stop() }

// Validate verifica se a expressão cron é válida.
func Validate(schedule string) error {
	if _, err := cron.ParseStandard(schedule); err != nil {
		return fmt.Errorf("expressão cron inválida: %w", err)
	}
	return nil
}

// Load registra os jobs carregados do banco, agendando os habilitados.
func (s *Scheduler) Load(jobs []store.Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range jobs {
		s.jobs[j.ID] = j
		if j.Enabled {
			if err := s.scheduleLocked(j); err != nil {
				return fmt.Errorf("job %q: %w", j.Name, err)
			}
		}
	}
	return nil
}

// Upsert cria ou atualiza um job e reajusta o agendamento.
func (s *Scheduler) Upsert(j store.Job) error {
	if err := Validate(j.Schedule); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.entries[j.ID]; ok {
		s.cron.Remove(id)
		delete(s.entries, j.ID)
	}
	s.jobs[j.ID] = j
	if j.Enabled {
		return s.scheduleLocked(j)
	}
	return nil
}

// Delete remove um job e seu agendamento.
func (s *Scheduler) Delete(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry, ok := s.entries[id]; ok {
		s.cron.Remove(entry)
		delete(s.entries, id)
	}
	delete(s.jobs, id)
	_ = s.runs.Delete(id)
}

// List retorna os jobs ordenados por nome.
func (s *Scheduler) List() []store.Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]store.Job, 0, len(s.jobs))
	for _, j := range s.jobs {
		out = append(out, j)
	}
	sort.Slice(out, func(i, k int) bool { return out[i].Name < out[k].Name })
	return out
}

// Get retorna um job pelo ID.
func (s *Scheduler) Get(id string) (store.Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[id]
	return j, ok
}

// NextRun retorna o próximo horário agendado de um job.
func (s *Scheduler) NextRun(id string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[id]
	if !ok {
		return time.Time{}, false
	}
	// Entry.Next só é preenchido depois de Start(); antes disso calculamos
	// a partir da própria expressão para o valor estar sempre disponível
	if next := s.cron.Entry(entry).Next; !next.IsZero() {
		return next, true
	}
	job, ok := s.jobs[id]
	if !ok {
		return time.Time{}, false
	}
	sched, err := cron.ParseStandard(job.Schedule)
	if err != nil {
		return time.Time{}, false
	}
	return sched.Next(time.Now()), true
}

// Runs retorna o histórico de execuções de um job (mais recentes primeiro).
func (s *Scheduler) Runs(id string) []Run {
	runs, err := s.runs.List(id)
	if err != nil {
		return nil
	}
	return runs
}

func (s *Scheduler) scheduleLocked(j store.Job) error {
	id := j.ID
	entry, err := s.cron.AddFunc(j.Schedule, func() { s.execute(id) })
	if err != nil {
		return err
	}
	s.entries[id] = entry
	return nil
}

// RunNow executa um job imediatamente (fora do agendamento).
func (s *Scheduler) RunNow(id string) error {
	s.mu.Lock()
	_, ok := s.jobs[id]
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("job não encontrado")
	}
	go s.execute(id)
	return nil
}

func (s *Scheduler) execute(id string) {
	s.mu.Lock()
	job, ok := s.jobs[id]
	s.mu.Unlock()
	if !ok {
		return
	}

	run := Run{JobID: id, StartedAt: time.Now()}
	ctx, cancel := context.WithTimeout(context.Background(), Timeout(job))
	defer cancel()

	// O comando roda em seu próprio grupo de processos para que o timeout
	// encerre também os filhos: `sh -c "sleep 5"` deixa o sleep segurando os
	// pipes, e sem matar o grupo o Wait bloquearia até ele terminar.
	cmd := exec.CommandContext(ctx, "sh", "-c", job.Command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	run.EndedAt = time.Now()
	run.Output = truncate(string(out), maxOutput)

	// ctx.Err() distingue o timeout de uma falha do próprio comando: sem isso o
	// encerramento apareceria apenas como "exit -1", sem indicar o motivo.
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		run.TimedOut = true
		run.ExitCode = -1
		run.Output += fmt.Sprintf("\n[timeout] execução encerrada após %s (limite do job)", Timeout(job))
	} else if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			run.ExitCode = exitErr.ExitCode()
		} else {
			run.ExitCode = -1
			run.Output += "\nerro: " + err.Error()
		}
	}
	run.Success = run.ExitCode == 0 && !run.TimedOut

	if err := s.runs.Append(run); err != nil {
		// falha ao persistir não deve derrubar o scheduler
		fmt.Printf("erro ao gravar histórico do job %s: %v\n", id, err)
	}
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n... (output truncado)"
}
