package config

import (
	"os"
	"path/filepath"
	"testing"
)

func mapGetenv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestParseFlagPrecedence(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "http://openai/v1/")
	t.Setenv("OPENAI_API_KEY", "openai-key")
	env := map[string]string{
		"HARE_CONFIG_DIR": t.TempDir(),
		"HARE_MODEL":      "env-model",
		"HARE_BASE_URL":   "http://env/v1/",
		"HARE_API_KEY":    "hare-key",
		"OPENAI_API_KEY":  "openai-key",
		"HARE_DATA_DIR":   "/env/data",
	}
	cfg, err := Parse([]string{
		"--model", "flag-model",
		"--base-url", "http://flag/v1//",
		"--data-dir", "/flag/data",
		"--context-window", "2000",
		"--ask",
		"--session", "sess-1",
	}, mapGetenv(env))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Model != "flag-model" {
		t.Errorf("Model = %q", cfg.Model)
	}
	if cfg.BaseURL != "http://flag/v1" {
		t.Errorf("BaseURL = %q, want http://flag/v1", cfg.BaseURL)
	}
	if cfg.APIKey != "hare-key" {
		t.Errorf("APIKey = %q", cfg.APIKey)
	}
	if cfg.DataDir != "/flag/data" {
		t.Errorf("DataDir = %q", cfg.DataDir)
	}
	if cfg.ContextWindow != 2000 {
		t.Errorf("ContextWindow = %d", cfg.ContextWindow)
	}
	if !cfg.Ask || cfg.Continue || cfg.SessionID != "sess-1" {
		t.Errorf("flags: Ask=%v Continue=%v SessionID=%q", cfg.Ask, cfg.Continue, cfg.SessionID)
	}
	wantCwd, _ := os.Getwd()
	if cfg.Cwd != wantCwd {
		t.Errorf("Cwd = %q, want %q", cfg.Cwd, wantCwd)
	}
}

func TestParseEnvPrecedenceOverDefaults(t *testing.T) {
	env := map[string]string{
		"HARE_CONFIG_DIR": t.TempDir(),
		"HARE_MODEL":      "env-model",
		"HARE_BASE_URL":   "http://env/v1/",
		"HARE_API_KEY":    "hare-key",
		"HARE_DATA_DIR":   "/env/data",
	}
	cfg, err := Parse(nil, mapGetenv(env))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Model != "env-model" || cfg.BaseURL != "http://env/v1" || cfg.APIKey != "hare-key" || cfg.DataDir != "/env/data" {
		t.Fatalf("cfg = %+v", cfg)
	}
	if cfg.ContextWindow != 128000 || cfg.Ask || cfg.Continue || cfg.SessionID != "" {
		t.Fatalf("defaults changed: %+v", cfg)
	}
}

func TestParseOpenAIFallbacks(t *testing.T) {
	env := map[string]string{
		"HARE_CONFIG_DIR": t.TempDir(),
		"HARE_MODEL":      "m",
		"OPENAI_BASE_URL": "http://openai/v1/",
		"OPENAI_API_KEY":  "openai-key",
	}
	cfg, err := Parse(nil, mapGetenv(env))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.BaseURL != "http://openai/v1" {
		t.Errorf("BaseURL = %q", cfg.BaseURL)
	}
	if cfg.APIKey != "openai-key" {
		t.Errorf("APIKey = %q", cfg.APIKey)
	}
}

func TestParseBuiltInDefaults(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home dir: %v", err)
	}
	cfg, err := Parse([]string{"--model", "m"}, mapGetenv(map[string]string{"HARE_CONFIG_DIR": t.TempDir()}))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.BaseURL != "https://api.openai.com/v1" {
		t.Errorf("BaseURL = %q", cfg.BaseURL)
	}
	if cfg.DataDir != filepath.Join(home, ".hare") {
		t.Errorf("DataDir = %q, want %q", cfg.DataDir, filepath.Join(home, ".hare"))
	}
	if cfg.APIKey != "" {
		t.Errorf("APIKey = %q, want empty", cfg.APIKey)
	}
}

func TestParseContinueFlags(t *testing.T) {
	for _, args := range [][]string{
		{"--model", "m", "-c"},
		{"--model", "m", "--continue"},
	} {
		env := map[string]string{"HARE_CONFIG_DIR": t.TempDir()}
		cfg, err := Parse(args, mapGetenv(env))
		if err != nil {
			t.Fatalf("Parse(%v): %v", args, err)
		}
		if !cfg.Continue {
			t.Errorf("Parse(%v) Continue = false", args)
		}
	}
}

func TestParseValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		env  map[string]string
		want string
	}{
		{
			name: "missing model",
			args: nil,
			want: "model not set (use --model or HARE_MODEL)",
		},
		{
			name: "context window too small",
			args: []string{"--model", "m", "--context-window", "999"},
			want: "context-window must be at least 1000",
		},
		{
			name: "clash -c and session",
			args: []string{"--model", "m", "-c", "--session", "s1"},
			want: "use only one of -c and --session",
		},
		{
			name: "clash --continue and session",
			args: []string{"--model", "m", "--continue", "--session", "s1"},
			want: "use only one of -c and --session",
		},
		{
			name: "unexpected args",
			args: []string{"--model", "m", "foo", "bar"},
			want: "unexpected arguments: foo bar",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"HARE_CONFIG_DIR": t.TempDir()}
			for k, v := range tc.env {
				env[k] = v
			}
			_, err := Parse(tc.args, mapGetenv(env))
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestParseUnknownFlag(t *testing.T) {
	if _, err := Parse([]string{"--nope"}, mapGetenv(map[string]string{"HARE_CONFIG_DIR": t.TempDir()})); err == nil {
		t.Fatal("expected error for unknown flag")
	}
}
