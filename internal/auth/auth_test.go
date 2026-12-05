package auth

import (
	"path/filepath"
	"testing"

	"github.com/joseviniciusnunes/stackops/internal/store"
)

func openTemp(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "db.yaml"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

func TestCreateAndValidateToken(t *testing.T) {
	s := openTemp(t)

	raw, tk, err := CreateToken(s, "app")
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	if raw == "" || tk.ID == "" {
		t.Fatal("token e id devem ser gerados")
	}
	if tk.TokenHash == raw {
		t.Fatal("token não deve ser armazenado em texto claro")
	}

	if !Validate(s, "app", raw) {
		t.Fatal("token válido deve ser aceito para a stack correta")
	}
	if Validate(s, "outra-stack", raw) {
		t.Fatal("token não deve ser aceito para outra stack")
	}
	if Validate(s, "app", "token-errado") {
		t.Fatal("token inválido deve ser rejeitado")
	}
	if Validate(s, "app", "") {
		t.Fatal("token vazio deve ser rejeitado")
	}
}

func TestTokensUnicos(t *testing.T) {
	s := openTemp(t)
	raw1, _, _ := CreateToken(s, "app")
	raw2, _, _ := CreateToken(s, "app")
	if raw1 == raw2 {
		t.Fatal("tokens gerados devem ser únicos")
	}
}
