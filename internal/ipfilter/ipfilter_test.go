package ipfilter

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestAllowsOrdenaRegrasEIsolaPaths(t *testing.T) {
	rules := []Rule{
		{Path: "/api/deploy", CIDR: "203.0.113.0/24", Action: "allow"},
		{Path: "/api/deploy", CIDR: "0.0.0.0/0", Action: "deny"},
		{Path: "/api/admin*", CIDR: "203.0.113.8", Action: "allow"},
	}

	cases := []struct {
		name string
		path string
		ip   string
		want bool
	}{
		{"allow da primeira regra", "/api/deploy", "203.0.113.8", true},
		{"deny após regra sem match de IP", "/api/deploy", "198.51.100.1", false},
		{"path exato não casa subpath", "/api/deploy/extra", "203.0.113.8", true},
		{"path exato não casa com barra final", "/api/deploy/", "198.51.100.1", true},
		{"prefixo com wildcard", "/api/admin/users", "203.0.113.8", true},
		{"path sem regras continua liberado", "/api/health-check", "198.51.100.1", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ip := netip.MustParseAddr(tc.ip)
			if got := Allows(rules, tc.path, ip); got != tc.want {
				t.Fatalf("Allows(%q, %s) = %t, esperado %t", tc.path, ip, got, tc.want)
			}
		})
	}
}

func TestValidateRules(t *testing.T) {
	valid := []Rule{
		{Path: "/api/deploy", CIDR: "192.0.2.1", Action: "allow"},
		{Path: "/api/*", CIDR: "2001:db8::/32", Action: "deny"},
		{Path: "/*", CIDR: "::1/128", Action: "allow"},
	}
	for _, rule := range valid {
		if err := Validate(rule); err != nil {
			t.Errorf("regra deveria ser válida (%+v): %v", rule, err)
		}
	}

	invalid := []Rule{
		{Path: "api/deploy", CIDR: "192.0.2.1", Action: "allow"},
		{Path: "/api/*/deploy", CIDR: "192.0.2.1", Action: "allow"},
		{Path: "/api/../deploy", CIDR: "192.0.2.1", Action: "allow"},
		{Path: "/api", CIDR: "invalid", Action: "allow"},
		{Path: "/api", CIDR: "192.0.2.1", Action: "block"},
	}
	for _, rule := range invalid {
		if err := Validate(rule); err == nil {
			t.Errorf("regra deveria ser inválida: %+v", rule)
		}
	}
}

func TestMiddlewareConfiancaNoProxy(t *testing.T) {
	rules := []Rule{{Path: "/api/deploy", CIDR: "203.0.113.8", Action: "allow"}}
	middleware, err := New(func() []Rule { return rules }, "10.0.0.0/8")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clientIP, ok := ClientIP(r)
		if !ok {
			t.Error("IP de origem deveria estar disponível no contexto")
		}
		r.Header.Set("X-Test-Client-IP", clientIP.String())
		w.WriteHeader(http.StatusNoContent)
	})
	handler := middleware(next)

	cases := []struct {
		name       string
		remoteAddr string
		forwarded  string
		want       int
	}{
		{"IP encaminhado de proxy confiável", "10.0.0.2:1234", "203.0.113.8", http.StatusNoContent},
		{"header ignorado de origem não confiável", "198.51.100.2:1234", "203.0.113.8", http.StatusForbidden},
		{"header inválido falha fechado", "10.0.0.2:1234", "invalid", http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/deploy", nil)
			req.RemoteAddr = tc.remoteAddr
			req.Header.Set("X-Forwarded-For", tc.forwarded)
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != tc.want {
				t.Fatalf("status = %d, esperado %d", res.Code, tc.want)
			}
		})
	}
}

func TestRuleCIDRPublicoAcessadoAtrasDoTraefik(t *testing.T) {
	rules := []Rule{{Path: "/*", CIDR: "131.100.60.0/22", Action: "allow"}}
	middleware, err := New(func() []Rule { return rules }, "172.29.0.0/16")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := middleware(next)

	req := httptest.NewRequest(http.MethodGet, "/api/ip-rules", nil)
	req.RemoteAddr = "172.29.0.2:4567"
	req.Header.Set("X-Forwarded-For", "131.100.62.4")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusNoContent {
		t.Fatalf("IP autorizado deveria passar pelo Traefik; status = %d", res.Code)
	}
}

func TestNewRejeitaProxyConfiavelInvalido(t *testing.T) {
	if _, err := New(func() []Rule { return nil }, "not-an-ip"); err == nil {
		t.Fatal("New deveria rejeitar proxy confiável inválido")
	}
}
