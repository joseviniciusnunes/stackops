// Package runlog persiste o histórico de execuções dos jobs de cron em disco,
// um diretório por job, mantendo apenas as execuções mais recentes.
//
// O histórico em memória se perderia a cada reinício do processo; gravar cada
// execução em arquivo mantém o histórico entre reinícios e permite inspecionar
// a saída dos comandos diretamente no sistema de arquivos.
package runlog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// MaxRuns é o número de execuções mantidas por job.
const MaxRuns = 30

// Run registra o resultado de uma execução.
type Run struct {
	JobID     string    `json:"job_id"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
	ExitCode  int       `json:"exit_code"`
	Success   bool      `json:"success"`
	// TimedOut indica que a execução foi encerrada por estourar o timeout.
	TimedOut bool   `json:"timed_out"`
	Output   string `json:"output"`
}

// Store grava e lê o histórico de execuções em disco.
type Store struct {
	dir string
}

// New cria o store no diretório informado, criando-o se necessário.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("criando diretório de histórico: %w", err)
	}
	return &Store{dir: dir}, nil
}

// Append grava uma execução e descarta as mais antigas além de MaxRuns.
func (s *Store) Append(run Run) error {
	dir := s.jobDir(run.JobID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("criando diretório do job: %w", err)
	}
	data, err := json.Marshal(run)
	if err != nil {
		return fmt.Errorf("serializando execução: %w", err)
	}
	if err := os.WriteFile(s.uniquePath(dir, run.StartedAt), data, 0o644); err != nil {
		return fmt.Errorf("gravando execução: %w", err)
	}
	return s.prune(dir)
}

// List devolve as execuções do job, mais recentes primeiro.
func (s *Store) List(jobID string) ([]Run, error) {
	dir := s.jobDir(jobID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("lendo histórico: %w", err)
	}
	runs := make([]Run, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var r Run
		if err := json.Unmarshal(data, &r); err != nil {
			continue
		}
		runs = append(runs, r)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].StartedAt.After(runs[j].StartedAt) })
	return runs, nil
}

// Delete remove o histórico de um job.
func (s *Store) Delete(jobID string) error {
	if err := os.RemoveAll(s.jobDir(jobID)); err != nil {
		return fmt.Errorf("removendo histórico: %w", err)
	}
	return nil
}

func (s *Store) jobDir(jobID string) string {
	return filepath.Join(s.dir, jobID)
}

// uniquePath devolve um caminho livre para a execução. O nome começa com o
// timestamp em nanossegundos para que a ordenação lexicográfica corresponda à
// cronológica; o sufixo numérico cobre execuções iniciadas no mesmo instante.
func (s *Store) uniquePath(dir string, startedAt time.Time) string {
	base := strconv.FormatInt(startedAt.UnixNano(), 10)
	path := filepath.Join(dir, base+".json")
	for i := 1; ; i++ {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return path
		}
		path = filepath.Join(dir, fmt.Sprintf("%s-%d.json", base, i))
	}
}

// prune mantém apenas as MaxRuns execuções mais recentes.
func (s *Store) prune(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("lendo histórico: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	if len(names) <= MaxRuns {
		return nil
	}
	sort.Strings(names)
	for _, name := range names[:len(names)-MaxRuns] {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return fmt.Errorf("removendo execução antiga: %w", err)
		}
	}
	return nil
}
