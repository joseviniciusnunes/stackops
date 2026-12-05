package docker

import "testing"

func TestValidateID(t *testing.T) {
	validos := []string{"abc123", "meu-container", "app_web_1", "a1b2c3d4e5f6"}
	for _, id := range validos {
		if err := ValidateID(id); err != nil {
			t.Errorf("id %q deveria ser válido: %v", id, err)
		}
	}

	invalidos := []string{"", "container;rm -rf /", "id$(whoami)", "nome com espaco", "-leading"}
	for _, id := range invalidos {
		if err := ValidateID(id); err == nil {
			t.Errorf("id %q deveria ser inválido", id)
		}
	}
}

func TestParsePerc(t *testing.T) {
	casos := map[string]float64{
		"0.00%":  0,
		"12.34%": 12.34,
		"100%":   100,
		"":       0,
	}
	for in, want := range casos {
		if got := parsePerc(in); got != want {
			t.Errorf("parsePerc(%q) = %v, esperava %v", in, got, want)
		}
	}
}

func TestParseBytes(t *testing.T) {
	casos := map[string]float64{
		"0B":       0,
		"512B":     512,
		"1KiB":     1024,
		"12.5MiB":  12.5 * (1 << 20),
		"1.944GiB": 1.944 * (1 << 30),
		"900kB":    900 * 1e3,
		"2GB":      2 * 1e9,
	}
	for in, want := range casos {
		if got := parseBytes(in); got != want {
			t.Errorf("parseBytes(%q) = %v, esperava %v", in, got, want)
		}
	}
}

func TestParseMemUsage(t *testing.T) {
	used, limit := parseMemUsage("12.5MiB / 1.944GiB")
	if used != 12.5*(1<<20) {
		t.Errorf("used incorreto: %v", used)
	}
	if limit != 1.944*(1<<30) {
		t.Errorf("limit incorreto: %v", limit)
	}

	used, limit = parseMemUsage("formato inválido")
	if used != 0 || limit != 0 {
		t.Error("formato inválido deveria retornar zeros")
	}
}
