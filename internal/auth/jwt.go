// Package auth - tokens JWT (HS256) para sessões da interface web.
// Diferente das sessões em memória, o JWT é stateless e sobrevive
// a reinícios do container: o segredo fica persistido no banco YAML.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/joseviniciusnunes/stackops/internal/store"
)

// SessionCookie é o nome do cookie de sessão.
const SessionCookie = "stackops_session"

// sessionTTL é a duração do token de sessão.
const sessionTTL = 7 * 24 * time.Hour

// ErrInvalidToken indica token ausente, malformado, adulterado ou expirado.
var ErrInvalidToken = errors.New("token de sessão inválido ou expirado")

// claims são os dados carregados no JWT.
type claims struct {
	Sub string `json:"sub"` // username
	Iat int64  `json:"iat"`
	Exp int64  `json:"exp"`
}

// ParseSecret valida o segredo JWT fornecido via variável de ambiente.
// Exige ao menos 32 caracteres para garantir entropia suficiente para HS256.
func ParseSecret(secret string) ([]byte, error) {
	if len(secret) < 32 {
		return nil, fmt.Errorf("JWT_SECRET deve ter ao menos 32 caracteres (atual: %d)", len(secret))
	}
	return []byte(secret), nil
}

// IssueJWT emite um token de sessão assinado (HS256) para o usuário.
func IssueJWT(secret []byte, username string) (string, error) {
	now := time.Now()
	c := claims{Sub: username, Iat: now.Unix(), Exp: now.Add(sessionTTL).Unix()}

	header, _ := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	payload, _ := json.Marshal(c)

	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	sig := sign(secret, unsigned)
	return unsigned + "." + sig, nil
}

// ValidateJWT valida assinatura e expiração do token, retornando o username.
func ValidateJWT(secret []byte, token string) (string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", ErrInvalidToken
	}
	unsigned := parts[0] + "." + parts[1]
	expected := sign(secret, unsigned)
	if !hmac.Equal([]byte(expected), []byte(parts[2])) {
		return "", ErrInvalidToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", ErrInvalidToken
	}
	var c claims
	if err := json.Unmarshal(payload, &c); err != nil {
		return "", ErrInvalidToken
	}
	if c.Sub == "" || time.Now().Unix() >= c.Exp {
		return "", ErrInvalidToken
	}
	return c.Sub, nil
}

func sign(secret []byte, data string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(data))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// SessionTTL expõe a duração da sessão para configuração do cookie.
func SessionTTL() time.Duration { return sessionTTL }

// UsernameFromRequest extrai o JWT do cookie e confirma que o usuário ainda existe.
func UsernameFromRequest(secret []byte, st *store.Store, r *http.Request) (string, bool) {
	if st == nil {
		return "", false
	}
	cookie, err := r.Cookie(SessionCookie)
	if err != nil {
		return "", false
	}
	username, err := ValidateJWT(secret, cookie.Value)
	if err != nil {
		return "", false
	}
	if _, err := st.GetUser(username); err != nil {
		return "", false
	}
	return username, true
}

// RequireAuth protege handlers exigindo JWT válido no cookie.
// A rota pública de update via x-api-key NÃO passa por este middleware.
func RequireAuth(secret []byte, st *store.Store, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := UsernameFromRequest(secret, st, r); !ok {
			http.Error(w, `{"error":"não autenticado"}`, http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
