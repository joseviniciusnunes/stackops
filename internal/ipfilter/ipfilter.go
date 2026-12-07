// Package ipfilter aplica regras ordenadas de IP por path HTTP.
package ipfilter

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"path"
	"strings"
)

type clientIPContextKey struct{}

// Rule é uma regra de acesso por path e endereço IP/CIDR.
type Rule struct {
	Path   string `json:"path" yaml:"path"`
	CIDR   string `json:"cidr" yaml:"cidr"`
	Action string `json:"action" yaml:"action"`
}

// Validate verifica o path, o CIDR e a ação de uma regra.
func Validate(rule Rule) error {
	if rule.Path == "" || !strings.HasPrefix(rule.Path, "/") ||
		strings.ContainsAny(rule.Path, "?#") || strings.Contains(rule.Path, "//") {
		return fmt.Errorf("invalid path: %q", rule.Path)
	}
	if strings.Count(rule.Path, "*") > 1 || (strings.Contains(rule.Path, "*") && !strings.HasSuffix(rule.Path, "*")) {
		return fmt.Errorf("the wildcard * can only appear at the end of the path: %q", rule.Path)
	}
	pathPattern := strings.TrimSuffix(rule.Path, "*")
	cleanPattern := path.Clean(pathPattern)
	if pathPattern != "" && pathPattern != cleanPattern && pathPattern != cleanPattern+"/" && pathPattern != "/" {
		return fmt.Errorf("invalid path: %q", rule.Path)
	}
	if prefix, err := netip.ParsePrefix(rule.CIDR); err == nil {
		if prefix.Addr().Is4In6() {
			return fmt.Errorf("invalid CIDR or IP: %q", rule.CIDR)
		}
	} else {
		if addr, addrErr := netip.ParseAddr(rule.CIDR); addrErr != nil {
			return fmt.Errorf("invalid CIDR or IP: %q", rule.CIDR)
		} else if addr.Is4In6() {
			return fmt.Errorf("invalid CIDR or IP: %q", rule.CIDR)
		}
	}
	if rule.Action != "allow" && rule.Action != "deny" {
		return fmt.Errorf("invalid action: %q (use allow or deny)", rule.Action)
	}
	return nil
}

// Allows avalia as regras em ordem: a primeira regra que casar com path e IP
// vence. Um path sem regras permanece liberado; paths com regras negam por padrão.
func Allows(rules []Rule, requestPath string, addr netip.Addr) bool {
	hasPathRules := false
	for _, rule := range rules {
		pattern := strings.TrimSuffix(rule.Path, "*")
		if strings.HasSuffix(rule.Path, "*") {
			if !strings.HasPrefix(requestPath, pattern) {
				continue
			}
		} else if requestPath != rule.Path {
			continue
		}
		hasPathRules = true
		if ruleMatchesIP(rule.CIDR, addr) {
			return rule.Action == "allow"
		}
	}
	return !hasPathRules
}

func ruleMatchesIP(cidr string, addr netip.Addr) bool {
	if prefix, err := netip.ParsePrefix(cidr); err == nil {
		return prefix.Contains(addr)
	}
	ruleAddr, err := netip.ParseAddr(cidr)
	return err == nil && ruleAddr == addr
}

// New cria middleware de filtragem. TRUSTED_PROXIES é uma lista separada por
// vírgulas de IPs/CIDRs de proxies autorizados a encaminhar X-Forwarded-For.
func New(rules func() []Rule, trustedProxies string) (func(http.Handler) http.Handler, error) {
	var trusted []netip.Prefix
	for _, value := range strings.Split(trustedProxies, ",") {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			addr, addrErr := netip.ParseAddr(value)
			if addrErr != nil {
				return nil, fmt.Errorf("invalid trusted proxy %q: %w", value, addrErr)
			}
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		trusted = append(trusted, prefix.Masked())
	}

	isTrusted := func(addr netip.Addr) bool {
		for _, prefix := range trusted {
			if prefix.Contains(addr) {
				return true
			}
		}
		return false
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			clientIP := remoteIP(r.RemoteAddr)
			if clientIP.IsValid() && isTrusted(clientIP) {
				clientIP = forwardedIP(r.Header.Get("X-Forwarded-For"), clientIP, isTrusted)
			}
			if clientIP.IsValid() {
				*r = *r.WithContext(context.WithValue(r.Context(), clientIPContextKey{}, clientIP))
			}
			if !Allows(rules(), r.URL.Path, clientIP) {
				http.Error(w, "acesso negado", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}, nil
}

// ClientIP retorna o IP de origem resolvido pelo filtro de acesso.
func ClientIP(r *http.Request) (netip.Addr, bool) {
	if r == nil {
		return netip.Addr{}, false
	}
	clientIP, ok := r.Context().Value(clientIPContextKey{}).(netip.Addr)
	return clientIP, ok && clientIP.IsValid()
}

func remoteIP(remoteAddr string) netip.Addr {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}

func forwardedIP(header string, peer netip.Addr, isTrusted func(netip.Addr) bool) netip.Addr {
	parts := strings.Split(header, ",")
	current := peer
	if strings.TrimSpace(header) == "" {
		return netip.Addr{}
	}
	for i := len(parts) - 1; i >= 0 && isTrusted(current); i-- {
		addr, err := netip.ParseAddr(strings.TrimSpace(parts[i]))
		if err != nil {
			return netip.Addr{}
		}
		current = addr.Unmap()
	}
	return current
}
