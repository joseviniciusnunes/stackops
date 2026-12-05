package auth

import (
	"strings"
	"testing"
	"time"
)

var testSecret = []byte("segredo-de-teste-com-32-caracteres!")

func TestJWTRoundTrip(t *testing.T) {
	token, err := IssueJWT(testSecret, "admin")
	if err != nil {
		t.Fatalf("IssueJWT: %v", err)
	}
	if len(strings.Split(token, ".")) != 3 {
		t.Fatal("token deve ter 3 partes (header.payload.signature)")
	}

	username, err := ValidateJWT(testSecret, token)
	if err != nil {
		t.Fatalf("ValidateJWT: %v", err)
	}
	if username != "admin" {
		t.Fatalf("username incorreto: %q", username)
	}
}

func TestJWTSegredoErrado(t *testing.T) {
	token, _ := IssueJWT(testSecret, "admin")
	outro := []byte("outro-segredo-com-32-caracteres!!")
	if _, err := ValidateJWT(outro, token); err != ErrInvalidToken {
		t.Fatalf("esperava ErrInvalidToken com segredo errado, obteve %v", err)
	}
}

func TestJWTAdulterado(t *testing.T) {
	token, _ := IssueJWT(testSecret, "admin")
	parts := strings.Split(token, ".")

	// payload adulterado (troca de usuário sem assinatura válida)
	payload := base64URL(`{"sub":"outro","iat":1,"exp":9999999999}`)
	adulterado := parts[0] + "." + payload + "." + parts[2]
	if _, err := ValidateJWT(testSecret, adulterado); err != ErrInvalidToken {
		t.Fatalf("esperava ErrInvalidToken para token adulterado, obteve %v", err)
	}

	// formato inválido
	if _, err := ValidateJWT(testSecret, "nao-e-jwt"); err != ErrInvalidToken {
		t.Fatalf("esperava ErrInvalidToken para formato inválido, obteve %v", err)
	}
}

func TestJWTExpirado(t *testing.T) {
	// emite token já expirado manipulando claims diretamente
	header := base64URL(`{"alg":"HS256","typ":"JWT"}`)
	exp := time.Now().Add(-time.Hour).Unix()
	payload := base64URL(`{"sub":"admin","iat":1,"exp":` + itoa(exp) + `}`)
	unsigned := header + "." + payload
	token := unsigned + "." + sign(testSecret, unsigned)

	if _, err := ValidateJWT(testSecret, token); err != ErrInvalidToken {
		t.Fatalf("esperava ErrInvalidToken para token expirado, obteve %v", err)
	}
}

func TestParseSecret(t *testing.T) {
	if _, err := ParseSecret("curto"); err == nil {
		t.Fatal("segredo curto deveria ser rejeitado")
	}
	secret, err := ParseSecret("segredo-com-mais-de-32-caracteres-ok")
	if err != nil {
		t.Fatalf("segredo válido rejeitado: %v", err)
	}
	if len(secret) < 32 {
		t.Fatal("segredo deveria ter ao menos 32 bytes")
	}
}

// helpers

func base64URL(s string) string {
	return strings.TrimRight(strings.NewReplacer("+", "-", "/", "_").Replace(
		base64Std(s)), "=")
}

func base64Std(s string) string {
	const chars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	var b strings.Builder
	data := []byte(s)
	for i := 0; i < len(data); i += 3 {
		var n uint32
		rem := len(data) - i
		n = uint32(data[i]) << 16
		if rem > 1 {
			n |= uint32(data[i+1]) << 8
		}
		if rem > 2 {
			n |= uint32(data[i+2])
		}
		b.WriteByte(chars[(n>>18)&63])
		b.WriteByte(chars[(n>>12)&63])
		if rem > 1 {
			b.WriteByte(chars[(n>>6)&63])
		} else {
			b.WriteByte('=')
		}
		if rem > 2 {
			b.WriteByte(chars[n&63])
		} else {
			b.WriteByte('=')
		}
	}
	return b.String()
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
