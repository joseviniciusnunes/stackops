// Package auth - autenticação de usuários com senhas bcrypt.
package auth

import (
	"errors"
	"fmt"

	"github.com/joseviniciusnunes/stackops/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// HashPassword gera o hash bcrypt de uma senha.
func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash de senha: %w", err)
	}
	return string(hash), nil
}

// CheckPassword compara uma senha em texto claro com o hash bcrypt.
func CheckPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// ErrInvalidCredentials indica falha de autenticação.
var ErrInvalidCredentials = errors.New("invalid username or password")

// Login autentica um usuário e retorna o registro.
func Login(st *store.Store, username, password string) (store.User, error) {
	u, err := st.GetUser(username)
	if err != nil {
		// executa uma comparação bcrypt mesmo sem usuário para não vazar
		// (via tempo de resposta) se o usuário existe ou não
		_ = CheckPassword("$2a$10$7EqJtq98hPqEX7fNZaFWoOhi5s5h5d5f5g5h5j5k5l5m5n5p5q5r5s", password)
		return store.User{}, ErrInvalidCredentials
	}
	if !CheckPassword(u.PasswordHash, password) {
		return store.User{}, ErrInvalidCredentials
	}
	return u, nil
}
