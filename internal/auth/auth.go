// Package auth cuida da geração e validação de tokens de API (x-api-key).
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/joseviniciusnunes/stackops/internal/store"
)

// GenerateToken gera um token opaco aleatório (32 bytes, base64url).
func GenerateToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("gerar token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// HashToken calcula o hash SHA-256 de um token em texto claro.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NewID gera um identificador único para registros.
func NewID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("gerar id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// CreateToken gera e persiste um novo token sem expiração para a stack.
// Retorna o token em texto claro (exibido uma única vez) e o registro.
func CreateToken(st *store.Store, stackName string) (string, store.Token, error) {
	raw, err := GenerateToken()
	if err != nil {
		return "", store.Token{}, err
	}
	id, err := NewID()
	if err != nil {
		return "", store.Token{}, err
	}
	tk := store.Token{
		ID:        id,
		Stack:     stackName,
		TokenHash: HashToken(raw),
		CreatedAt: time.Now().UTC(),
	}
	if err := st.AddToken(tk); err != nil {
		return "", store.Token{}, err
	}
	return raw, tk, nil
}

// Validate verifica se o token informado é válido para a stack.
// A comparação é feita em tempo constante sobre os hashes.
func Validate(st *store.Store, stackName, rawToken string) bool {
	stack, ok := ResolveStack(st, rawToken)
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(stack), []byte(stackName)) == 1
}

// ResolveStack identifica a stack a partir do token (x-api-key).
// O token é a única credencial necessária: ele já determina a stack.
func ResolveStack(st *store.Store, rawToken string) (string, bool) {
	if rawToken == "" {
		return "", false
	}
	tk, err := st.FindTokenByHash(HashToken(rawToken))
	if err != nil {
		return "", false
	}
	return tk.Stack, true
}
