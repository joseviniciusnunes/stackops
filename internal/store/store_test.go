package store

import (
	"path/filepath"
	"testing"

	"github.com/joseviniciusnunes/stackops/internal/ipfilter"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "db.yaml"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

func TestUpsertAndGetStack(t *testing.T) {
	s := openTemp(t)

	st, err := s.UpsertStack(Stack{Name: "app", Content: "services: {}"})
	if err != nil {
		t.Fatalf("UpsertStack: %v", err)
	}
	if st.CreatedAt.IsZero() || st.UpdatedAt.IsZero() {
		t.Fatal("timestamps devem ser preenchidos")
	}

	got, err := s.GetStack("app")
	if err != nil {
		t.Fatalf("GetStack: %v", err)
	}
	if got.Content != "services: {}" {
		t.Fatalf("conteúdo inesperado: %q", got.Content)
	}

	// atualização preserva CreatedAt
	if _, err := s.UpsertStack(Stack{Name: "app", Content: "v2"}); err != nil {
		t.Fatalf("UpsertStack update: %v", err)
	}
	got, _ = s.GetStack("app")
	if got.Content != "v2" {
		t.Fatalf("conteúdo não atualizado: %q", got.Content)
	}
	if got.CreatedAt != st.CreatedAt {
		t.Fatal("CreatedAt não deve mudar em atualização")
	}
}

func TestStackCategoriaPersiste(t *testing.T) {
	s := openTemp(t)

	st, err := s.UpsertStack(Stack{Name: "app", Content: "v1", Category: "web"})
	if err != nil {
		t.Fatalf("UpsertStack: %v", err)
	}
	if st.Category != "web" {
		t.Fatalf("categoria inesperada: %q", st.Category)
	}

	// atualização preserva a categoria informada
	st, _ = s.UpsertStack(Stack{Name: "app", Content: "v2", Category: "api"})
	if st.Category != "api" {
		t.Fatalf("categoria não atualizada: %q", st.Category)
	}

	got, _ := s.GetStack("app")
	if got.Category != "api" {
		t.Fatalf("categoria não persistiu: %q", got.Category)
	}
}

func TestStackIconPersiste(t *testing.T) {
	s := openTemp(t)

	st, err := s.UpsertStack(Stack{Name: "app", Content: "v1", Icon: "nginx"})
	if err != nil {
		t.Fatalf("UpsertStack: %v", err)
	}
	if st.Icon != "nginx" {
		t.Fatalf("ícone inesperado: %q", st.Icon)
	}

	// atualização preserva o ícone informado
	st, _ = s.UpsertStack(Stack{Name: "app", Content: "v2", Icon: "postgresql"})
	if st.Icon != "postgresql" {
		t.Fatalf("ícone não atualizado: %q", st.Icon)
	}

	got, _ := s.GetStack("app")
	if got.Icon != "postgresql" {
		t.Fatalf("ícone não persistiu: %q", got.Icon)
	}
}

func TestGetStackNotFound(t *testing.T) {
	s := openTemp(t)
	if _, err := s.GetStack("inexistente"); err != ErrNotFound {
		t.Fatalf("esperava ErrNotFound, obteve %v", err)
	}
}

func TestDeleteStackRemoveTokensVinculados(t *testing.T) {
	s := openTemp(t)
	_, _ = s.UpsertStack(Stack{Name: "app", Content: "x"})
	_ = s.AddToken(Token{ID: "t1", Stack: "app", TokenHash: "h1"})
	_ = s.AddToken(Token{ID: "t2", Stack: "outra", TokenHash: "h2"})

	if err := s.DeleteStack("app"); err != nil {
		t.Fatalf("DeleteStack: %v", err)
	}
	if _, err := s.GetStack("app"); err != ErrNotFound {
		t.Fatal("stack deveria ter sido removida")
	}
	if got := s.ListTokens("app"); len(got) != 0 {
		t.Fatalf("tokens da stack deveriam ser removidos, restaram %d", len(got))
	}
	if got := s.ListTokens("outra"); len(got) != 1 {
		t.Fatalf("tokens de outras stacks devem ser preservados")
	}
}

func TestPersistenciaEmDisco(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "db.yaml")

	s1, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	_, _ = s1.UpsertStack(Stack{Name: "app", Content: "yaml"})
	_ = s1.AddToken(Token{ID: "t1", Stack: "app", TokenHash: "hash"})

	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reabrir: %v", err)
	}
	if _, err := s2.GetStack("app"); err != nil {
		t.Fatal("stack deveria persistir entre aberturas")
	}
	if _, err := s2.FindTokenByHash("hash"); err != nil {
		t.Fatal("token deveria persistir entre aberturas")
	}
}

func TestRenameStack(t *testing.T) {
	s := openTemp(t)
	_, _ = s.UpsertStack(Stack{Name: "app", Content: "v1"})
	_ = s.AddToken(Token{ID: "t1", Stack: "app", TokenHash: "h1"})

	st, err := s.RenameStack("app", "novo-nome")
	if err != nil {
		t.Fatalf("RenameStack: %v", err)
	}
	if st.Name != "novo-nome" || st.Content != "v1" {
		t.Fatalf("stack renomeada incorreta: %+v", st)
	}
	if _, err := s.GetStack("app"); err != ErrNotFound {
		t.Fatal("nome antigo não deve mais existir")
	}
	if got := s.ListTokens("novo-nome"); len(got) != 1 {
		t.Fatal("tokens devem migrar para o novo nome")
	}
	if got := s.ListTokens("app"); len(got) != 0 {
		t.Fatal("nome antigo não deve ter tokens")
	}
}

func TestRenameStackConflito(t *testing.T) {
	s := openTemp(t)
	_, _ = s.UpsertStack(Stack{Name: "app", Content: "v1"})
	_, _ = s.UpsertStack(Stack{Name: "existente", Content: "v2"})

	if _, err := s.RenameStack("app", "existente"); err != ErrConflict {
		t.Fatalf("esperava ErrConflict, obteve %v", err)
	}
	if _, err := s.RenameStack("inexistente", "novo"); err != ErrNotFound {
		t.Fatalf("esperava ErrNotFound, obteve %v", err)
	}
}

func TestStackAtivaPorPadraoEToggle(t *testing.T) {
	s := openTemp(t)

	st, _ := s.UpsertStack(Stack{Name: "app", Content: "v1"})
	if !st.Active {
		t.Fatal("stack nova deve nascer ativa")
	}

	// desativar
	st, err := s.SetStackActive("app", false)
	if err != nil {
		t.Fatalf("SetStackActive: %v", err)
	}
	if st.Active {
		t.Fatal("stack deveria estar inativa")
	}

	// atualizar conteúdo preserva o estado inativo
	st, _ = s.UpsertStack(Stack{Name: "app", Content: "v2"})
	if st.Active {
		t.Fatal("atualização de conteúdo não deve reativar a stack")
	}

	// reativar
	st, _ = s.SetStackActive("app", true)
	if !st.Active {
		t.Fatal("stack deveria estar ativa")
	}

	if _, err := s.SetStackActive("inexistente", true); err != ErrNotFound {
		t.Fatalf("esperava ErrNotFound, obteve %v", err)
	}
}

func TestListAllTokens(t *testing.T) {
	s := openTemp(t)
	_, _ = s.UpsertStack(Stack{Name: "app", Content: "v1"})
	_, _ = s.UpsertStack(Stack{Name: "web", Content: "v2"})
	_ = s.AddToken(Token{ID: "t1", Stack: "app", TokenHash: "h1"})
	_ = s.AddToken(Token{ID: "t2", Stack: "web", TokenHash: "h2"})

	all := s.ListAllTokens()
	if len(all) != 2 {
		t.Fatalf("esperava 2 tokens, obteve %d", len(all))
	}
	// ordem: app antes de web
	if all[0].Stack != "app" || all[1].Stack != "web" {
		t.Fatalf("ordem inesperada: %+v", all)
	}
}

func TestTokenDuplicado(t *testing.T) {
	s := openTemp(t)
	_ = s.AddToken(Token{ID: "t1", Stack: "app", TokenHash: "h"})
	if err := s.AddToken(Token{ID: "t1", Stack: "app", TokenHash: "h2"}); err != ErrConflict {
		t.Fatalf("esperava ErrConflict, obteve %v", err)
	}
}

func TestIPRulesPersistemNaOrdem(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "db.yaml")
	first, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	rules := []ipfilter.Rule{
		{Path: "/api/deploy", CIDR: "203.0.113.1", Action: "allow"},
		{Path: "/api/deploy", CIDR: "0.0.0.0/0", Action: "deny"},
	}
	if err := first.ReplaceIPRules(rules); err != nil {
		t.Fatalf("ReplaceIPRules: %v", err)
	}

	got := first.ListIPRules()
	got[0].Action = "deny"
	if first.ListIPRules()[0].Action != "allow" {
		t.Fatal("ListIPRules deve retornar uma cópia")
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reabrir banco: %v", err)
	}
	got = reopened.ListIPRules()
	if len(got) != 2 || got[0] != rules[0] || got[1] != rules[1] {
		t.Fatalf("regras ou ordem não persistiram: %+v", got)
	}
}

func TestRegistryPersisteESobreviveAReabertura(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "db.yaml")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	reg, err := s.UpsertRegistry(Registry{Host: "ghcr.io", Username: "user"})
	if err != nil {
		t.Fatalf("UpsertRegistry: %v", err)
	}
	if reg.CreatedAt.IsZero() {
		t.Fatal("CreatedAt deve ser preenchido")
	}
	// atualizar o usuário preserva o registro e não duplica
	if _, err := s.UpsertRegistry(Registry{Host: "ghcr.io", Username: "novo"}); err != nil {
		t.Fatalf("UpsertRegistry update: %v", err)
	}
	if got := s.ListRegistries(); len(got) != 1 || got[0].Username != "novo" {
		t.Fatalf("registries inesperados: %+v", got)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reabrir: %v", err)
	}
	if got, err := reopened.GetRegistry("ghcr.io"); err != nil || got.Username != "novo" {
		t.Fatalf("registry deveria persistir: %+v, %v", got, err)
	}
	if err := reopened.DeleteRegistry("ghcr.io"); err != nil {
		t.Fatalf("DeleteRegistry: %v", err)
	}
	if err := reopened.DeleteRegistry("ghcr.io"); err != ErrNotFound {
		t.Fatalf("esperava ErrNotFound, obteve %v", err)
	}
	if open, _ := Open(path); len(open.ListRegistries()) != 0 {
		t.Fatal("remoção deveria persistir")
	}
}
