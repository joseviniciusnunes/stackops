// Package store implementa o banco de dados da aplicação em arquivo YAML.
package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/joseviniciusnunes/stackops/internal/ipfilter"
	"gopkg.in/yaml.v3"
)

// Stack representa uma aplicação gerenciada (um projeto docker compose).
type Stack struct {
	Name    string `yaml:"name"`
	Content string `yaml:"content"`
	// EnvContent é o conteúdo do arquivo stack.env gravado na raiz da stack.
	EnvContent string `yaml:"env_content,omitempty"`
	// Category agrupa stacks na listagem (ex.: "web", "api", "banco").
	Category string `yaml:"category,omitempty"`
	// Icon é o slug do ícone de tecnologia escolhido para a stack (ex.: "nginx").
	Icon string `yaml:"icon,omitempty"`
	// Active controla se a stack pode subir containers.
	// Inativa: deploys podem atualizar a imagem (pull), mas não sobem a stack.
	Active    bool      `yaml:"active"`
	CreatedAt time.Time `yaml:"created_at"`
	UpdatedAt time.Time `yaml:"updated_at"`
}

// Token representa uma credencial de API (x-api-key) vinculada a uma stack.
// Tokens não expiram.
type Token struct {
	ID         string     `yaml:"id"`
	Stack      string     `yaml:"stack"`
	TokenHash  string     `yaml:"token_hash"`
	CreatedAt  time.Time  `yaml:"created_at"`
	LastUsedAt *time.Time `yaml:"last_used_at,omitempty"`
}

// User representa um usuário da interface web.
type User struct {
	Username     string    `yaml:"username"`
	PasswordHash string    `yaml:"password_hash"` // bcrypt
	CreatedAt    time.Time `yaml:"created_at"`
}

// Job representa uma tarefa agendada (cron) com um comando de terminal.
type Job struct {
	ID       string `yaml:"id"`
	Name     string `yaml:"name"`
	Schedule string `yaml:"schedule"`
	Command  string `yaml:"command"`
	Enabled  bool   `yaml:"enabled"`
	// TimeoutSeconds limita a duração da execução. Obrigatório e maior que zero.
	TimeoutSeconds int       `yaml:"timeout_seconds"`
	CreatedAt      time.Time `yaml:"created_at"`
	UpdatedAt      time.Time `yaml:"updated_at"`
}

// DB é a estrutura raiz persistida em disco.
type DB struct {
	Stacks []Stack `yaml:"stacks"`
	Tokens []Token `yaml:"tokens"`
	Users  []User  `yaml:"users"`
	Jobs   []Job   `yaml:"jobs,omitempty"`
	// IPRules são regras ordenadas de acesso por path e IP/CIDR.
	IPRules    []ipfilter.Rule `yaml:"ip_rules,omitempty"`
	Registries []Registry      `yaml:"registries,omitempty"`
}

// Store gerencia a leitura e escrita do banco YAML com segurança de concorrência.
type Store struct {
	mu     sync.RWMutex
	path   string
	db     DB
}

// Open abre (ou cria) o banco de dados no caminho informado.
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("creating database directory: %w", err)
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := s.saveLocked(); err != nil {
			return nil, err
		}
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ler banco: %w", err)
	}
	if len(data) > 0 {
		if err := yaml.Unmarshal(data, &s.db); err != nil {
			return nil, fmt.Errorf("decodificar banco yaml: %w", err)
		}
	}
	return s, nil
}

func (s *Store) saveLocked() error {
	data, err := yaml.Marshal(&s.db)
	if err != nil {
		return fmt.Errorf("codificar banco yaml: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("gravar banco: %w", err)
	}
	// fsync do arquivo temporário: garante que os dados foram gravados em disco
	// antes do rename, evitando perda da última operação em caso de crash.
	tmpFd, err := os.OpenFile(tmp, os.O_RDONLY, 0)
	if err == nil {
		_ = tmpFd.Sync()
		tmpFd.Close()
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("renomear banco: %w", err)
	}
	// fsync do diretório pai: garante que o rename seja persistido
	// antes de retornar.
	if dirFd, err := os.OpenFile(filepath.Dir(s.path), os.O_RDONLY, 0); err == nil {
		_ = dirFd.Sync()
		dirFd.Close()
	}
	return nil
}

// ErrNotFound indica que o recurso solicitado não existe.
var ErrNotFound = errors.New("record not found")

// ErrConflict indica violação de unicidade (ex.: nome de stack duplicado).
var ErrConflict = errors.New("record already exists")

// UpsertStack cria ou atualiza uma stack.
// Na criação, a stack nasce ativa; na atualização, o estado ativo é preservado.
func (s *Store) UpsertStack(st Stack) (Stack, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	for i := range s.db.Stacks {
		if s.db.Stacks[i].Name == st.Name {
			s.db.Stacks[i].Content = st.Content
			s.db.Stacks[i].EnvContent = st.EnvContent
			s.db.Stacks[i].Category = st.Category
			s.db.Stacks[i].Icon = st.Icon
			s.db.Stacks[i].UpdatedAt = now
			out := s.db.Stacks[i]
			return out, s.saveLocked()
		}
	}
	st.Active = true
	st.CreatedAt = now
	st.UpdatedAt = now
	s.db.Stacks = append(s.db.Stacks, st)
	return st, s.saveLocked()
}

// SetStackActive altera o estado ativo/inativo de uma stack.
func (s *Store) SetStackActive(name string, active bool) (Stack, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Stacks {
		if s.db.Stacks[i].Name == name {
			s.db.Stacks[i].Active = active
			s.db.Stacks[i].UpdatedAt = time.Now().UTC()
			out := s.db.Stacks[i]
			return out, s.saveLocked()
		}
	}
	return Stack{}, ErrNotFound
}

// GetStack retorna uma stack pelo nome.
func (s *Store) GetStack(name string) (Stack, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, st := range s.db.Stacks {
		if st.Name == name {
			return st, nil
		}
	}
	return Stack{}, ErrNotFound
}

// ListStacks retorna todas as stacks ordenadas por nome.
func (s *Store) ListStacks() []Stack {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Stack, len(s.db.Stacks))
	copy(out, s.db.Stacks)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// RenameStack renomeia uma stack, migrando os tokens vinculados.
func (s *Store) RenameStack(oldName, newName string) (Stack, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, st := range s.db.Stacks {
		if st.Name == newName {
			return Stack{}, ErrConflict
		}
	}
	for i := range s.db.Stacks {
		if s.db.Stacks[i].Name == oldName {
			s.db.Stacks[i].Name = newName
			s.db.Stacks[i].UpdatedAt = time.Now().UTC()
			for j := range s.db.Tokens {
				if s.db.Tokens[j].Stack == oldName {
					s.db.Tokens[j].Stack = newName
				}
			}
			out := s.db.Stacks[i]
			return out, s.saveLocked()
		}
	}
	return Stack{}, ErrNotFound
}

// DeleteStack remove uma stack e os tokens vinculados a ela.
func (s *Store) DeleteStack(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	found := false
	stacks := s.db.Stacks[:0]
	for _, st := range s.db.Stacks {
		if st.Name == name {
			found = true
			continue
		}
		stacks = append(stacks, st)
	}
	if !found {
		return ErrNotFound
	}
	s.db.Stacks = stacks
	tokens := s.db.Tokens[:0]
	for _, tk := range s.db.Tokens {
		if tk.Stack != name {
			tokens = append(tokens, tk)
		}
	}
	s.db.Tokens = tokens
	return s.saveLocked()
}

// AddToken registra um novo token.
func (s *Store) AddToken(tk Token) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.db.Tokens {
		if t.ID == tk.ID {
			return ErrConflict
		}
	}
	s.db.Tokens = append(s.db.Tokens, tk)
	return s.saveLocked()
}

// ListTokens retorna os tokens (hashes) de uma stack.
func (s *Store) ListTokens(stack string) []Token {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Token
	for _, tk := range s.db.Tokens {
		if tk.Stack == stack {
			out = append(out, tk)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// ListAllTokens retorna todos os tokens de todas as stacks, ordenados por stack e criação.
func (s *Store) ListAllTokens() []Token {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Token, len(s.db.Tokens))
	copy(out, s.db.Tokens)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Stack != out[j].Stack {
			return out[i].Stack < out[j].Stack
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

// DeleteToken remove um token pelo ID.
func (s *Store) DeleteToken(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, tk := range s.db.Tokens {
		if tk.ID == id {
			s.db.Tokens = append(s.db.Tokens[:i], s.db.Tokens[i+1:]...)
			return s.saveLocked()
		}
	}
	return ErrNotFound
}

// FindTokenByHash localiza um token pelo hash SHA-256 do valor em texto claro.
func (s *Store) FindTokenByHash(hash string) (Token, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.findTokenByHashLocked(hash)
}

// TouchToken atualiza a data do último uso de um token identificado pelo hash.
func (s *Store) TouchToken(hash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Tokens {
		if s.db.Tokens[i].TokenHash == hash {
			now := time.Now().UTC()
			s.db.Tokens[i].LastUsedAt = &now
			return s.saveLocked()
		}
	}
	return ErrNotFound
}

func (s *Store) findTokenByHashLocked(hash string) (Token, error) {
	for _, tk := range s.db.Tokens {
		if tk.TokenHash == hash {
			return tk, nil
		}
	}
	return Token{}, ErrNotFound
}

// Path retorna o caminho do arquivo do banco de dados.
func (s *Store) Path() string { return s.path }

// --- jobs (cron) ---

// UpsertJob cria ou atualiza um job.
func (s *Store) UpsertJob(j Job) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	for i := range s.db.Jobs {
		if s.db.Jobs[i].ID == j.ID {
			s.db.Jobs[i].Name = j.Name
			s.db.Jobs[i].Schedule = j.Schedule
			s.db.Jobs[i].Command = j.Command
			s.db.Jobs[i].Enabled = j.Enabled
			s.db.Jobs[i].TimeoutSeconds = j.TimeoutSeconds
			s.db.Jobs[i].UpdatedAt = now
			out := s.db.Jobs[i]
			return out, s.saveLocked()
		}
	}
	j.CreatedAt = now
	j.UpdatedAt = now
	s.db.Jobs = append(s.db.Jobs, j)
	return j, s.saveLocked()
}

// ListJobs retorna todos os jobs.
func (s *Store) ListJobs() []Job {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Job, len(s.db.Jobs))
	copy(out, s.db.Jobs)
	return out
}

// GetJob retorna um job pelo ID.
func (s *Store) GetJob(id string) (Job, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, j := range s.db.Jobs {
		if j.ID == id {
			return j, nil
		}
	}
	return Job{}, ErrNotFound
}

// DeleteJob remove um job pelo ID.
func (s *Store) DeleteJob(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, j := range s.db.Jobs {
		if j.ID == id {
			s.db.Jobs = append(s.db.Jobs[:i], s.db.Jobs[i+1:]...)
			return s.saveLocked()
		}
	}
	return ErrNotFound
}

// --- usuários ---

// HasUsers indica se já existe algum usuário cadastrado.
func (s *Store) HasUsers() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.db.Users) > 0
}

// AddUser registra um novo usuário.
func (s *Store) AddUser(u User) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.db.Users {
		if existing.Username == u.Username {
			return ErrConflict
		}
	}
	s.db.Users = append(s.db.Users, u)
	return s.saveLocked()
}

// GetUser retorna um usuário pelo username.
func (s *Store) GetUser(username string) (User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, u := range s.db.Users {
		if u.Username == username {
			return u, nil
		}
	}
	return User{}, ErrNotFound
}

// UpdateUserPassword altera a senha de um usuário.
func (s *Store) UpdateUserPassword(username, passwordHash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Users {
		if s.db.Users[i].Username == username {
			s.db.Users[i].PasswordHash = passwordHash
			return s.saveLocked()
		}
	}
	return ErrNotFound
}

// --- regras de IP ---

// ReplaceIPRules substitui todas as regras de acesso por path/IP.
func (s *Store) ReplaceIPRules(rules []ipfilter.Rule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.db.IPRules
	out := make([]ipfilter.Rule, len(rules))
	copy(out, rules)
	s.db.IPRules = out
	if err := s.saveLocked(); err != nil {
		s.db.IPRules = previous
		return err
	}
	return nil
}

// ListIPRules devolve uma cópia das regras de acesso na ordem configurada.
func (s *Store) ListIPRules() []ipfilter.Rule {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ipfilter.Rule, len(s.db.IPRules))
	copy(out, s.db.IPRules)
	return out
}

// --- registries ---

// Registry representa um registry de imagens autenticado pela aplicação.
// A senha/token fica apenas no config do Docker CLI (DOCKER_CONFIG, no volume
// /data com permissão restrita); aqui guardamos só host e usuário.
type Registry struct {
	Host      string    `yaml:"host"`
	Username  string    `yaml:"username"`
	CreatedAt time.Time `yaml:"created_at"`
	UpdatedAt time.Time `yaml:"updated_at"`
}

// UpsertRegistry cria ou atualiza o registro de um registry autenticado.
func (s *Store) UpsertRegistry(r Registry) (Registry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	for i := range s.db.Registries {
		if s.db.Registries[i].Host == r.Host {
			s.db.Registries[i].Username = r.Username
			s.db.Registries[i].UpdatedAt = now
			out := s.db.Registries[i]
			return out, s.saveLocked()
		}
	}
	r.CreatedAt = now
	r.UpdatedAt = now
	s.db.Registries = append(s.db.Registries, r)
	return r, s.saveLocked()
}

// GetRegistry retorna o registro de um registry pelo host.
func (s *Store) GetRegistry(host string) (Registry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.db.Registries {
		if r.Host == host {
			return r, nil
		}
	}
	return Registry{}, ErrNotFound
}

// ListRegistries retorna os registries cadastrados ordenados por host.
func (s *Store) ListRegistries() []Registry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Registry, len(s.db.Registries))
	copy(out, s.db.Registries)
	sort.Slice(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	return out
}

// DeleteRegistry remove o registro de um registry pelo host.
func (s *Store) DeleteRegistry(host string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, r := range s.db.Registries {
		if r.Host == host {
			s.db.Registries = append(s.db.Registries[:i], s.db.Registries[i+1:]...)
			return s.saveLocked()
		}
	}
	return ErrNotFound
}
