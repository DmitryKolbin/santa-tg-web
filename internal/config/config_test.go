package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeLocations(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "locations.json")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func setBaseEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TELEGRAM_BOT_TOKEN", "123:secret")
	t.Setenv("APP_URL", "https://user.github.io/santa/")
	t.Setenv("LOCATIONS_PATH", writeLocations(t, `{"a":"A","b":"B"}`))
	for _, key := range []string{"HTTP_ADDR", "DB_PATH", "UPLOADS_PATH"} {
		t.Setenv(key, "")
	}
}

func TestLoadUsesDefaults(t *testing.T) {
	setBaseEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BotToken != "123:secret" || cfg.AppURL != "https://user.github.io/santa/" {
		t.Fatalf("unexpected token or URL: %+v", cfg)
	}
	if cfg.HTTPAddr != ":8080" || cfg.DBPath != "santa-mini.db" || cfg.Uploads != "uploads" {
		t.Fatalf("defaults not applied: %+v", cfg)
	}
	if len(cfg.Locations) != 2 || cfg.Locations["a"] != "A" {
		t.Fatalf("locations = %v", cfg.Locations)
	}
}

func TestLoadReadsOverrides(t *testing.T) {
	setBaseEnv(t)
	t.Setenv("HTTP_ADDR", "127.0.0.1:9000")
	t.Setenv("DB_PATH", "/data/santa.db")
	t.Setenv("UPLOADS_PATH", "/data/uploads")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPAddr != "127.0.0.1:9000" || cfg.DBPath != "/data/santa.db" || cfg.Uploads != "/data/uploads" {
		t.Fatalf("overrides ignored: %+v", cfg)
	}
}

func TestLoadRejectsUnsafeSettings(t *testing.T) {
	tests := map[string]struct{ token, url string }{
		"missing token":     {"", "https://app.example"},
		"missing URL":       {"123:secret", ""},
		"plain HTTP":        {"123:secret", "http://app.example"},
		"no host":           {"123:secret", "https:///path"},
		"user info":         {"123:secret", "https://user:pass@app.example"},
		"query string":      {"123:secret", "https://app.example/?debug=1"},
		"fragment":          {"123:secret", "https://app.example/#top"},
		"unparseable URL":   {"123:secret", "https://app example/%zz"},
		"relative URL only": {"123:secret", "/santa"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			setBaseEnv(t)
			t.Setenv("TELEGRAM_BOT_TOKEN", test.token)
			t.Setenv("APP_URL", test.url)
			if _, err := Load(); err == nil {
				t.Fatal("unsafe configuration accepted")
			}
		})
	}
}

func TestLoadRejectsBadLocations(t *testing.T) {
	tests := map[string]func(t *testing.T) string{
		"missing file": func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent.json") },
		"invalid JSON": func(t *testing.T) string { return writeLocations(t, `{"a":`) },
		"wrong shape":  func(t *testing.T) string { return writeLocations(t, `["a","b"]`) },
		"empty object": func(t *testing.T) string { return writeLocations(t, `{}`) },
	}
	for name, path := range tests {
		t.Run(name, func(t *testing.T) {
			setBaseEnv(t)
			t.Setenv("LOCATIONS_PATH", path(t))
			if _, err := Load(); err == nil {
				t.Fatal("bad locations accepted")
			}
		})
	}
}

func TestProjectLocationsFileIsValid(t *testing.T) {
	locations, err := loadLocations(filepath.Join("..", "..", "locations.json"))
	if err != nil {
		t.Fatal(err)
	}
	for code, name := range locations {
		if code == "" || name == "" {
			t.Fatalf("blank location entry %q=%q", code, name)
		}
	}
}
