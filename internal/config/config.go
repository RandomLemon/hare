package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Config holds the resolved command-line and environment configuration.
type Config struct {
	Model                string
	BaseURL              string
	APIKey               string
	DataDir              string
	Cwd                  string
	ContextWindow        int
	Ask                  bool
	Continue             bool
	SessionID            string
	Provider             string     // selected provider name; "" when none
	Providers            []Provider // all loaded providers, sorted by Name
	DefaultContextWindow int        // flag > global config > 128000, ignoring provider override
}

// Parse parses command-line arguments with environment fallbacks.
func Parse(args []string, getenv func(string) string) (*Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}

	fs := flag.NewFlagSet("hare", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var (
		model         string
		baseURL       string
		providerFlag  string
		dataDir       string
		contextWindow int
		ask           bool
		continueFlag  bool
		sessionID     string
	)
	fs.StringVar(&model, "model", "", "model name")
	fs.StringVar(&baseURL, "base-url", "", "OpenAI-compatible API base URL")
	fs.StringVar(&providerFlag, "provider", "", "provider name (from <config-dir>/providers)")
	fs.StringVar(&dataDir, "data-dir", "", "data directory")
	fs.IntVar(&contextWindow, "context-window", 128000, "context window size in tokens")
	fs.BoolVar(&ask, "ask", false, "ask before write, edit and bash tools")
	fs.BoolVar(&continueFlag, "c", false, "continue the latest session")
	fs.BoolVar(&continueFlag, "continue", false, "continue the latest session")
	fs.StringVar(&sessionID, "session", "", "resume a session by ID")

	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })

	dir, err := configDir(getenv)
	if err != nil {
		return nil, err
	}
	global, err := loadGlobalConfig(dir)
	if err != nil {
		return nil, err
	}
	providers, err := LoadProviders(filepath.Join(dir, "providers"))
	if err != nil {
		return nil, err
	}

	providerName := providerFlag
	if providerName == "" {
		providerName = getenv("HARE_PROVIDER")
	}
	if providerName == "" {
		providerName = global.Provider
	}
	if providerName == "" && len(providers) == 1 {
		providerName = providers[0].Name
	}
	var selected *Provider
	if providerName != "" {
		p, err := ProviderByName(providers, providerName)
		if err != nil {
			return nil, err
		}
		selected = &p
	}

	if model == "" {
		model = getenv("HARE_MODEL")
	}
	if model == "" && selected != nil {
		model = selected.Model
	}
	if model == "" {
		model = global.Model
	}
	if baseURL == "" {
		baseURL = getenv("HARE_BASE_URL")
		if baseURL == "" && selected != nil {
			baseURL = selected.BaseURL
		}
		if baseURL == "" {
			baseURL = getenv("OPENAI_BASE_URL")
		}
		if baseURL == "" {
			baseURL = "https://api.openai.com/v1"
		}
	}
	if dataDir == "" {
		dataDir = getenv("HARE_DATA_DIR")
		if dataDir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, fmt.Errorf("determine home directory: %w", err)
			}
			dataDir = filepath.Join(home, ".hare")
		}
	}
	apiKey := ""
	if selected != nil && selected.APIKey != "" {
		apiKey, err = selected.ResolveAPIKey(getenv)
		if err != nil {
			return nil, err
		}
	} else {
		apiKey = FallbackAPIKey(getenv)
	}
	defaultWindow := 128000
	if global.ContextWindow != 0 {
		defaultWindow = global.ContextWindow
	}
	effectiveWindow := defaultWindow
	if selected != nil && selected.ContextWindow != 0 {
		effectiveWindow = selected.ContextWindow
	}
	if setFlags["context-window"] {
		effectiveWindow = contextWindow
		defaultWindow = contextWindow
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}

	cfg := &Config{
		Model:                model,
		BaseURL:              strings.TrimRight(baseURL, "/"),
		APIKey:               apiKey,
		DataDir:              dataDir,
		Cwd:                  cwd,
		ContextWindow:        effectiveWindow,
		Ask:                  ask,
		Continue:             continueFlag,
		SessionID:            sessionID,
		Provider:             "",
		Providers:            providers,
		DefaultContextWindow: defaultWindow,
	}
	if selected != nil {
		cfg.Provider = selected.Name
	}

	if cfg.Model == "" {
		return nil, errors.New("model not set (use --model or HARE_MODEL)")
	}
	if cfg.ContextWindow < 1000 {
		return nil, errors.New("context-window must be at least 1000")
	}
	if cfg.Continue && cfg.SessionID != "" {
		return nil, errors.New("use only one of -c and --session")
	}
	return cfg, nil
}
