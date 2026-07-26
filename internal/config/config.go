package config

import (
	"bufio"
	"os"
	"strings"
)

type Config struct {
	OpenRouterAPIKey string
	DatabaseURL      string
	Port             string
	Model            string
	ImageDir         string
	Mode             string // "production" enables secure cookies; anything else is dev
	AdminUsername    string
	AdminPassword    string
}

// Load reads config from the environment, seeding it from a .env file first if present.
func Load() Config {
	loadDotEnv(".env")
	return Config{
		OpenRouterAPIKey: os.Getenv("OPENROUTER_API_KEY"),
		DatabaseURL:      envOr("DATABASE_URL", "postgres://pfa:pfa@localhost:5433/pfa?sslmode=disable"),
		Port:             envOr("PORT", "8080"),
		Model:            envOr("PFA_MODEL", "google/gemini-2.5-flash"),
		ImageDir:         envOr("PFA_IMAGE_DIR", "img"),
		Mode:             envOr("ENVIRONMENT_MODE", "development"),
		AdminUsername:    os.Getenv("PFA_ADMIN_USERNAME"),
		AdminPassword:    os.Getenv("PFA_ADMIN_PASSWORD"),
	}
}

// IsProduction reports whether secure (prod) cookie/session behavior applies.
func (c Config) IsProduction() bool { return c.Mode == "production" }

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// loadDotEnv sets any KEY=VALUE pairs from path into the environment without
// overriding variables already set in the real environment.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if _, exists := os.LookupEnv(k); !exists {
			os.Setenv(k, v)
		}
	}
	_ = sc.Err()
}
