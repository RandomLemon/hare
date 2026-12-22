package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Provider describes one configured LLM provider loaded from a YAML file.
type Provider struct {
	Name          string // provider ID = filename without .yaml/.yml
	BaseURL       string // trailing "/" already trimmed
	APIKey        string // literal, or "$ENV_VAR" resolved via getenv when used; "" allowed
	Model         string
	ContextWindow int // 0 = unset
}

type globalConfig struct {
	Provider      string `yaml:"provider"`
	Model         string `yaml:"model"`
	ContextWindow int    `yaml:"contextWindow"`
}

func configDir(getenv func(string) string) (string, error) {
	if dir := getenv("HARE_CONFIG_DIR"); dir != "" {
		return dir, nil
	}
	if xdg := getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "hare"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("determine home directory: %w", err)
	}
	return filepath.Join(home, ".config", "hare"), nil
}

func loadGlobalConfig(dir string) (globalConfig, error) {
	var zero globalConfig
	yamlPath := filepath.Join(dir, "config.yaml")
	ymlPath := filepath.Join(dir, "config.yml")
	yamlExists, err := fileExists(yamlPath)
	if err != nil {
		return zero, err
	}
	ymlExists, err := fileExists(ymlPath)
	if err != nil {
		return zero, err
	}
	if yamlExists && ymlExists {
		return zero, fmt.Errorf("config: both config.yaml and config.yml exist in %s", dir)
	}
	if !yamlExists && !ymlExists {
		return zero, nil
	}
	path := yamlPath
	if ymlExists {
		path = ymlPath
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return zero, fmt.Errorf("config: %w", err)
	}
	var g globalConfig
	if err := decodeStrictYAML(path, data, &g); err != nil {
		return zero, err
	}
	if g.ContextWindow != 0 && g.ContextWindow < 1000 {
		return zero, fmt.Errorf("config: %s: contextWindow must be at least 1000", path)
	}
	return g, nil
}

func fileExists(path string) (bool, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("config: %w", err)
	}
	return true, nil
}

func decodeStrictYAML(path string, data []byte, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		if err == io.EOF {
			return nil
		}
		return fmt.Errorf("config: %s: %w", path, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("config: %s: multiple YAML documents are not supported", path)
	}
	return nil
}

// LoadProviders reads all provider YAML files from dir, sorted by Name.
// A missing directory yields no providers and no error.
func LoadProviders(dir string) ([]Provider, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("config: read providers directory %s: %w", dir, err)
	}
	seen := map[string]string{}
	var providers []Provider
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		filename := entry.Name()
		if strings.HasPrefix(filename, ".") {
			continue
		}
		ext := filepath.Ext(filename)
		lowerExt := strings.ToLower(ext)
		if lowerExt != ".yaml" && lowerExt != ".yml" {
			continue
		}
		name := strings.TrimSuffix(filename, ext)
		path := filepath.Join(dir, filename)
		if prev, dup := seen[name]; dup {
			return nil, fmt.Errorf("config: duplicate provider %q (%s and %s)", name, prev, path)
		}
		seen[name] = path
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("config: %w", err)
		}
		var f struct {
			BaseURL       string `yaml:"baseUrl"`
			APIKey        string `yaml:"apiKey"`
			Model         string `yaml:"model"`
			ContextWindow int    `yaml:"contextWindow"`
		}
		if err := decodeStrictYAML(path, data, &f); err != nil {
			return nil, err
		}
		if f.BaseURL == "" {
			return nil, fmt.Errorf("config: %s: baseUrl is required", path)
		}
		if f.Model == "" {
			return nil, fmt.Errorf("config: %s: model is required", path)
		}
		if f.ContextWindow != 0 && f.ContextWindow < 1000 {
			return nil, fmt.Errorf("config: %s: contextWindow must be at least 1000", path)
		}
		providers = append(providers, Provider{
			Name:          name,
			BaseURL:       strings.TrimRight(f.BaseURL, "/"),
			APIKey:        f.APIKey,
			Model:         f.Model,
			ContextWindow: f.ContextWindow,
		})
	}
	sort.Slice(providers, func(i, j int) bool { return providers[i].Name < providers[j].Name })
	return providers, nil
}

// ProviderByName returns the provider with the exact given name.
func ProviderByName(providers []Provider, name string) (Provider, error) {
	for _, p := range providers {
		if p.Name == name {
			return p, nil
		}
	}
	if len(providers) == 0 {
		return Provider{}, fmt.Errorf("provider %q not found (no providers configured)", name)
	}
	names := make([]string, len(providers))
	for i, p := range providers {
		names[i] = p.Name
	}
	return Provider{}, fmt.Errorf("provider %q not found (available: %s)", name, strings.Join(names, ", "))
}

// ResolveAPIKey resolves the provider's API key, expanding "$VAR" references via getenv.
func (p Provider) ResolveAPIKey(getenv func(string) string) (string, error) {
	if p.APIKey == "" {
		return "", nil
	}
	if strings.HasPrefix(p.APIKey, "$") {
		variable := p.APIKey[1:]
		if variable == "" {
			return "", fmt.Errorf("provider %s: invalid apiKey %q", p.Name, p.APIKey)
		}
		value := getenv(variable)
		if value == "" {
			return "", fmt.Errorf("provider %s: apiKey references unset environment variable %s", p.Name, variable)
		}
		return value, nil
	}
	return p.APIKey, nil
}

// FallbackAPIKey returns HARE_API_KEY when set, otherwise OPENAI_API_KEY.
func FallbackAPIKey(getenv func(string) string) string {
	if key := getenv("HARE_API_KEY"); key != "" {
		return key
	}
	return getenv("OPENAI_API_KEY")
}
