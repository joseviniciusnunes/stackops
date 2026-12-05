// Package cron agenda e executa comandos de terminal definidos pelo usuário.
package cron

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"sync"
	"time"

	"github.com/joseviniciusnunes/stackops/internal/store"
	"github.com/robfig/cron/v3"
)

// Run registra o resultado de uma execução.
type Run struct {
	JobID     string    `json:"job_id"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
	ExitCode  int       `json:"exit_code"`
	Success   bool      `json:"success"`
	Output    string    `json:"output"`
}

const (
	// maxOutput limita o tamanho do output guardado por execução.
	maxOutput = 64 * 1024
	// maxRunsPerJob limita o histórico em memória por job.
	maxRunsPerJob = 20
	// execTimeout limita a duração de uma execução.
	execTimeout = 30 * time.Minute
)

// Scheduler gerencia o agendamento e a execução dos jobs.
type Scheduler struct {
	mu      sync.Mutex
	cron    *cron.Cron
	entries map[string]cron.EntryID
	jobs    map[string]store.Job
	runs    map[string][]Run
}

// New cria um scheduler com parser de 5 campos (padrão do cron).
func New() *Scheduler {
	return &Scheduler{
		cron:    cron.New(),
		entries: make(map[string]cron.EntryID),
		jobs:    make(map[string]store.Job),
		runs:    make(map[string][]Run),
	}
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
	delete(s.runs, id)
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
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Run, len(s.runs[id]))
	copy(out, s.runs[id])
	return out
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
	ctx, cancel := context.WithTimeout(context.Background(), execTimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, "sh", "-c", job.Command).CombinedOutput()
	run.EndedAt = time.Now()
	run.Output = truncate(string(out), maxOutput)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			run.ExitCode = exitErr.ExitCode()
		} else {
			run.ExitCode = -1
			run.Output += "\nerro: " + err.Error()
		}
	}
	run.Success = run.ExitCode == 0

	s.mu.Lock()
	s.runs[id] = append([]Run{run}, s.runs[id]...)
	if len(s.runs[id]) > maxRunsPerJob {
		s.runs[id] = s.runs[id][:maxRunsPerJob]
	}
	s.mu.Unlock()
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n... (output truncado)"
}
