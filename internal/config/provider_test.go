package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func writeProviderFixture(t *testing.T, configDir, name, content string) {
	t.Helper()
	writeFixture(t, filepath.Join(configDir, "providers", name), content)
}

func TestParseProviderAndGlobalConfig(t *testing.T) {
	dir := t.TempDir()
	writeProviderFixture(t, dir, "alpha.yaml", "baseUrl: https://alpha.example/v1/\napiKey: alpha-key\nmodel: alpha-model\ncontextWindow: 64000\n")
	writeProviderFixture(t, dir, "beta.yaml", "baseUrl: https://beta.example/v1\napiKey: $BETA_KEY\nmodel: beta-model\ncontextWindow: 32000\n")
	writeFixture(t, filepath.Join(dir, "config.yaml"), "provider: beta\nmodel: global-model\ncontextWindow: 16000\n")

	baseEnv := map[string]string{
		"HARE_CONFIG_DIR": dir,
		"BETA_KEY":        "beta-secret",
	}

	wantProviders := []Provider{
		{Name: "alpha", BaseURL: "https://alpha.example/v1", APIKey: "alpha-key", Model: "alpha-model", ContextWindow: 64000},
		{Name: "beta", BaseURL: "https://beta.example/v1", APIKey: "$BETA_KEY", Model: "beta-model", ContextWindow: 32000},
	}

	t.Run("global provider selection", func(t *testing.T) {
		cfg, err := Parse(nil, mapGetenv(baseEnv))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if cfg.Provider != "beta" {
			t.Errorf("Provider = %q, want beta", cfg.Provider)
		}
		if cfg.BaseURL != "https://beta.example/v1" {
			t.Errorf("BaseURL = %q", cfg.BaseURL)
		}
		if cfg.APIKey != "beta-secret" {
			t.Errorf("APIKey = %q", cfg.APIKey)
		}
		if cfg.Model != "beta-model" {
			t.Errorf("Model = %q", cfg.Model)
		}
		if cfg.ContextWindow != 32000 {
			t.Errorf("ContextWindow = %d, want 32000", cfg.ContextWindow)
		}
		if cfg.DefaultContextWindow != 16000 {
			t.Errorf("DefaultContextWindow = %d, want 16000", cfg.DefaultContextWindow)
		}
		if !reflect.DeepEqual(cfg.Providers, wantProviders) {
			t.Errorf("Providers = %+v, want %+v", cfg.Providers, wantProviders)
		}
	})

	t.Run("provider flag", func(t *testing.T) {
		cfg, err := Parse([]string{"--provider", "alpha"}, mapGetenv(baseEnv))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if cfg.Provider != "alpha" || cfg.BaseURL != "https://alpha.example/v1" || cfg.APIKey != "alpha-key" || cfg.Model != "alpha-model" {
			t.Errorf("cfg = %+v", cfg)
		}
		if cfg.ContextWindow != 64000 || cfg.DefaultContextWindow != 16000 {
			t.Errorf("ContextWindow = %d, DefaultContextWindow = %d", cfg.ContextWindow, cfg.DefaultContextWindow)
		}
	})

	t.Run("flags win over provider", func(t *testing.T) {
		cfg, err := Parse([]string{
			"--provider", "alpha",
			"--model", "flag-model",
			"--base-url", "http://flag/v1/",
			"--context-window", "2000",
		}, mapGetenv(baseEnv))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if cfg.Model != "flag-model" || cfg.BaseURL != "http://flag/v1" || cfg.APIKey != "alpha-key" {
			t.Errorf("cfg = %+v", cfg)
		}
		if cfg.ContextWindow != 2000 || cfg.DefaultContextWindow != 2000 {
			t.Errorf("ContextWindow = %d, DefaultContextWindow = %d", cfg.ContextWindow, cfg.DefaultContextWindow)
		}
	})

	t.Run("env provider and model win but provider key stays", func(t *testing.T) {
		env := map[string]string{
			"HARE_CONFIG_DIR": dir,
			"BETA_KEY":        "beta-secret",
			"HARE_PROVIDER":   "alpha",
			"HARE_MODEL":      "env-model",
			"HARE_BASE_URL":   "http://env/v1/",
			"HARE_API_KEY":    "env-key",
		}
		cfg, err := Parse(nil, mapGetenv(env))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if cfg.Provider != "alpha" {
			t.Errorf("Provider = %q, want alpha", cfg.Provider)
		}
		if cfg.Model != "env-model" || cfg.BaseURL != "http://env/v1" {
			t.Errorf("Model = %q, BaseURL = %q", cfg.Model, cfg.BaseURL)
		}
		if cfg.APIKey != "alpha-key" {
			t.Errorf("APIKey = %q, want alpha-key", cfg.APIKey)
		}
	})
}

func TestParseSingleProviderAutoSelect(t *testing.T) {
	t.Run("single provider auto-selected", func(t *testing.T) {
		dir := t.TempDir()
		writeProviderFixture(t, dir, "only.yaml", "baseUrl: https://only.example/v1\napiKey: only-key\nmodel: only-model\ncontextWindow: 4000\n")
		env := map[string]string{"HARE_CONFIG_DIR": dir}

		cfg, err := Parse(nil, mapGetenv(env))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if cfg.Provider != "only" || cfg.BaseURL != "https://only.example/v1" || cfg.APIKey != "only-key" || cfg.Model != "only-model" || cfg.ContextWindow != 4000 {
			t.Errorf("cfg = %+v", cfg)
		}

		cfg, err = Parse([]string{"--model", "x"}, mapGetenv(env))
		if err != nil {
			t.Fatalf("Parse with --model: %v", err)
		}
		if cfg.Model != "x" {
			t.Errorf("Model = %q, want x", cfg.Model)
		}
		if cfg.Provider != "only" || cfg.BaseURL != "https://only.example/v1" || cfg.APIKey != "only-key" {
			t.Errorf("cfg = %+v", cfg)
		}
	})

	t.Run("two providers without selection falls back", func(t *testing.T) {
		dir := t.TempDir()
		writeProviderFixture(t, dir, "alpha.yaml", "baseUrl: https://alpha.example/v1\nmodel: alpha-model\n")
		writeProviderFixture(t, dir, "beta.yaml", "baseUrl: https://beta.example/v1\nmodel: beta-model\n")
		env := map[string]string{
			"HARE_CONFIG_DIR": dir,
			"HARE_API_KEY":    "hare-key",
			"OPENAI_API_KEY":  "openai-key",
		}

		cfg, err := Parse([]string{"--model", "m"}, mapGetenv(env))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if cfg.Provider != "" {
			t.Errorf("Provider = %q, want empty", cfg.Provider)
		}
		if cfg.BaseURL != "https://api.openai.com/v1" {
			t.Errorf("BaseURL = %q", cfg.BaseURL)
		}
		if cfg.APIKey != FallbackAPIKey(mapGetenv(env)) {
			t.Errorf("APIKey = %q, want %q", cfg.APIKey, FallbackAPIKey(mapGetenv(env)))
		}
		if cfg.APIKey != "hare-key" {
			t.Errorf("APIKey = %q, want hare-key", cfg.APIKey)
		}
		if cfg.Model != "m" {
			t.Errorf("Model = %q, want m", cfg.Model)
		}
		if len(cfg.Providers) != 2 {
			t.Errorf("len(Providers) = %d, want 2", len(cfg.Providers))
		}

		_, err = Parse(nil, mapGetenv(env))
		if err == nil || err.Error() != "model not set (use --model or HARE_MODEL)" {
			t.Fatalf("err = %v, want missing model error", err)
		}

		_, err = Parse([]string{"--provider", "nope", "--model", "m"}, mapGetenv(env))
		if err == nil || err.Error() != `provider "nope" not found (available: alpha, beta)` {
			t.Fatalf("err = %v, want not found with available", err)
		}
	})

	t.Run("unknown provider with no providers", func(t *testing.T) {
		env := map[string]string{
			"HARE_CONFIG_DIR": t.TempDir(),
			"HARE_PROVIDER":   "x",
		}
		_, err := Parse(nil, mapGetenv(env))
		if err == nil || err.Error() != `provider "x" not found (no providers configured)` {
			t.Fatalf("err = %v, want no providers configured", err)
		}
	})

	t.Run("provider without apiKey uses env fallbacks", func(t *testing.T) {
		dir := t.TempDir()
		writeProviderFixture(t, dir, "p.yaml", "baseUrl: https://p.example/v1\nmodel: p-model\n")

		cfg, err := Parse(nil, mapGetenv(map[string]string{
			"HARE_CONFIG_DIR": dir,
			"HARE_API_KEY":    "hare-key",
		}))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if cfg.APIKey != "hare-key" {
			t.Errorf("APIKey = %q, want hare-key", cfg.APIKey)
		}

		cfg, err = Parse(nil, mapGetenv(map[string]string{
			"HARE_CONFIG_DIR": dir,
			"OPENAI_API_KEY":  "openai-key",
		}))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if cfg.APIKey != "openai-key" {
			t.Errorf("APIKey = %q, want openai-key", cfg.APIKey)
		}
	})
}

func TestParseProviderConfigErrors(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, dir string)
		args  []string
		want  func(dir string) string
	}{
		{
			name: "missing baseUrl",
			setup: func(t *testing.T, dir string) {
				writeProviderFixture(t, dir, "p.yaml", "model: m\n")
			},
			want: func(dir string) string {
				return "config: " + filepath.Join(dir, "providers", "p.yaml") + ": baseUrl is required"
			},
		},
		{
			name: "missing model",
			setup: func(t *testing.T, dir string) {
				writeProviderFixture(t, dir, "p.yaml", "baseUrl: https://p.example/v1\n")
			},
			want: func(dir string) string {
				return "config: " + filepath.Join(dir, "providers", "p.yaml") + ": model is required"
			},
		},
		{
			name: "provider contextWindow too small",
			setup: func(t *testing.T, dir string) {
				writeProviderFixture(t, dir, "p.yaml", "baseUrl: https://p.example/v1\nmodel: m\ncontextWindow: 500\n")
			},
			want: func(dir string) string {
				return "config: " + filepath.Join(dir, "providers", "p.yaml") + ": contextWindow must be at least 1000"
			},
		},
		{
			name: "duplicate provider files",
			setup: func(t *testing.T, dir string) {
				writeProviderFixture(t, dir, "alpha.yaml", "baseUrl: https://a/v1\nmodel: a\n")
				writeProviderFixture(t, dir, "alpha.yml", "baseUrl: https://a2/v1\nmodel: a2\n")
			},
			want: func(dir string) string {
				return `config: duplicate provider "alpha" (` +
					filepath.Join(dir, "providers", "alpha.yaml") + " and " +
					filepath.Join(dir, "providers", "alpha.yml") + ")"
			},
		},
		{
			name: "global contextWindow too small",
			setup: func(t *testing.T, dir string) {
				writeFixture(t, filepath.Join(dir, "config.yaml"), "contextWindow: 10\n")
			},
			args: []string{"--model", "m"},
			want: func(dir string) string {
				return "config: " + filepath.Join(dir, "config.yaml") + ": contextWindow must be at least 1000"
			},
		},
		{
			name: "both config files",
			setup: func(t *testing.T, dir string) {
				writeFixture(t, filepath.Join(dir, "config.yaml"), "model: m\n")
				writeFixture(t, filepath.Join(dir, "config.yml"), "model: m\n")
			},
			args: []string{"--model", "m"},
			want: func(dir string) string {
				return "config: both config.yaml and config.yml exist in " + dir
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.setup(t, dir)
			args := tc.args
			if args == nil {
				args = []string{"--model", "m"}
			}
			_, err := Parse(args, mapGetenv(map[string]string{"HARE_CONFIG_DIR": dir}))
			want := tc.want(dir)
			if err == nil || err.Error() != want {
				t.Fatalf("err = %v, want %q", err, want)
			}
		})
	}

	t.Run("malformed provider YAML", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "providers", "bad.yaml")
		writeFixture(t, path, "baseUrl: \"unterminated\nmodel: m\n")
		_, err := Parse([]string{"--model", "m"}, mapGetenv(map[string]string{"HARE_CONFIG_DIR": dir}))
		if err == nil || !strings.HasPrefix(err.Error(), "config: ") || !strings.Contains(err.Error(), path) {
			t.Fatalf("err = %v, want config: prefix containing %s", err, path)
		}
	})

	t.Run("unknown provider YAML key", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "providers", "bad.yaml")
		writeFixture(t, path, "baseUrl: https://p.example/v1\nmodel: m\nnope: 1\n")
		_, err := Parse([]string{"--model", "m"}, mapGetenv(map[string]string{"HARE_CONFIG_DIR": dir}))
		if err == nil || !strings.HasPrefix(err.Error(), "config: ") || !strings.Contains(err.Error(), path) {
			t.Fatalf("err = %v, want config: prefix containing %s", err, path)
		}
	})

	t.Run("ignored files and directories", func(t *testing.T) {
		dir := t.TempDir()
		providersDir := filepath.Join(dir, "providers")
		writeFixture(t, filepath.Join(providersDir, "README.md"), "readme\n")
		writeFixture(t, filepath.Join(providersDir, "notes.txt"), "notes\n")
		writeFixture(t, filepath.Join(providersDir, ".hidden.yaml"), "baseUrl: https://x/v1\nmodel: x\n")
		writeFixture(t, filepath.Join(providersDir, "sub", "inner.yaml"), "baseUrl: https://y/v1\nmodel: y\n")
		cfg, err := Parse([]string{"--model", "m"}, mapGetenv(map[string]string{"HARE_CONFIG_DIR": dir}))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(cfg.Providers) != 0 || cfg.Provider != "" {
			t.Fatalf("Providers = %+v, Provider = %q", cfg.Providers, cfg.Provider)
		}
	})

	t.Run("missing providers directory", func(t *testing.T) {
		dir := t.TempDir()
		cfg, err := Parse([]string{"--model", "m"}, mapGetenv(map[string]string{"HARE_CONFIG_DIR": dir}))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(cfg.Providers) != 0 {
			t.Fatalf("Providers = %+v, want empty", cfg.Providers)
		}
	})
}

func TestProviderResolveAPIKey(t *testing.T) {
	env := func(k string) string {
		switch k {
		case "VAR":
			return "resolved-value"
		}
		return ""
	}

	t.Run("literal passthrough", func(t *testing.T) {
		p := Provider{Name: "alpha", APIKey: "literal-key"}
		got, err := p.ResolveAPIKey(env)
		if err != nil || got != "literal-key" {
			t.Fatalf("got %q, %v; want literal-key, nil", got, err)
		}
	})

	t.Run("env reference resolved", func(t *testing.T) {
		p := Provider{Name: "alpha", APIKey: "$VAR"}
		got, err := p.ResolveAPIKey(env)
		if err != nil || got != "resolved-value" {
			t.Fatalf("got %q, %v; want resolved-value, nil", got, err)
		}
	})

	t.Run("env reference missing", func(t *testing.T) {
		p := Provider{Name: "alpha", APIKey: "$VAR"}
		_, err := p.ResolveAPIKey(mapGetenv(nil))
		want := "provider alpha: apiKey references unset environment variable VAR"
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
	})

	t.Run("bare dollar sign", func(t *testing.T) {
		p := Provider{Name: "alpha", APIKey: "$"}
		_, err := p.ResolveAPIKey(env)
		want := `provider alpha: invalid apiKey "$"`
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
	})

	t.Run("empty key", func(t *testing.T) {
		p := Provider{Name: "alpha"}
		got, err := p.ResolveAPIKey(env)
		if err != nil || got != "" {
			t.Fatalf("got %q, %v; want empty, nil", got, err)
		}
	})

	t.Run("Parse fails on unset env reference", func(t *testing.T) {
		dir := t.TempDir()
		writeProviderFixture(t, dir, "p.yaml", "baseUrl: https://p.example/v1\nmodel: p-model\napiKey: $UNSET\n")
		_, err := Parse(nil, mapGetenv(map[string]string{"HARE_CONFIG_DIR": dir}))
		want := "provider p: apiKey references unset environment variable UNSET"
		if err == nil || err.Error() != want {
			t.Fatalf("err = %v, want %q", err, want)
		}
	})
}

func TestConfigDirResolution(t *testing.T) {
	t.Run("HARE_CONFIG_DIR overrides XDG_CONFIG_HOME", func(t *testing.T) {
		hareDir := t.TempDir()
		writeProviderFixture(t, hareDir, "fromenv.yaml", "baseUrl: https://env/v1\nmodel: fromenv-model\n")
		xdg := t.TempDir()
		writeFixture(t, filepath.Join(xdg, "hare", "providers", "xdg.yaml"), "baseUrl: https://xdg/v1\nmodel: xdg-model\n")

		cfg, err := Parse(nil, mapGetenv(map[string]string{
			"HARE_CONFIG_DIR": hareDir,
			"XDG_CONFIG_HOME": xdg,
		}))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if cfg.Provider != "fromenv" {
			t.Fatalf("Provider = %q, want fromenv", cfg.Provider)
		}
		if len(cfg.Providers) != 1 || cfg.Providers[0].Name != "fromenv" {
			t.Fatalf("Providers = %+v", cfg.Providers)
		}
	})

	t.Run("XDG_CONFIG_HOME used when HARE_CONFIG_DIR unset", func(t *testing.T) {
		xdg := t.TempDir()
		writeFixture(t, filepath.Join(xdg, "hare", "providers", "x.yaml"), "baseUrl: https://xdg/v1\nmodel: xdg-model\n")

		cfg, err := Parse(nil, mapGetenv(map[string]string{"XDG_CONFIG_HOME": xdg}))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if cfg.Provider != "x" {
			t.Fatalf("Provider = %q, want x", cfg.Provider)
		}
	})

	t.Run("home config dir when both unset", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		writeFixture(t, filepath.Join(tmpHome, ".config", "hare", "providers", "home.yaml"), "baseUrl: https://home/v1\nmodel: home-model\n")

		cfg, err := Parse(nil, mapGetenv(map[string]string{}))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if cfg.Provider != "home" {
			t.Fatalf("Provider = %q, want home", cfg.Provider)
		}
	})
}
