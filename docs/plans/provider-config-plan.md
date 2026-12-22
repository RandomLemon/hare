# Config files: global config + per-provider YAML + `/provider` switching

## Context

hare currently configures the model endpoint only through flags (`--model`, `--base-url`, `--context-window`) and env vars (`HARE_MODEL`, `HARE_BASE_URL`, `HARE_API_KEY`, `OPENAI_*`). Add file-based configuration: a global `~/.config/hare/config.yaml` choosing the default provider/model/context window, and one YAML file per provider in `~/.config/hare/providers/` holding `baseUrl`, `apiKey`, `model`, `contextWindow`. At runtime the TUI gets `/provider [name]` to list and switch providers (updating base URL, key, model, context window, and the header). Files are YAML via `gopkg.in/yaml.v3`; nothing else new.

## Approach

### 1. YAML dependency

At repo root run `go get gopkg.in/yaml.v3@v3.0.1` then `go mod tidy` (v3.0.1 is already in the local module cache). `gopkg.in/yaml.v3` becomes the only new dependency.

### 2. Provider and global config loader (`internal/config/provider.go`, new file)

All config-file rules live here; `Parse` calls these helpers.

- **`type Provider struct`** — exported fields:
  ```go
  Name          string // provider ID = filename without .yaml/.yml
  BaseURL       string // trailing "/" already trimmed
  APIKey        string // literal, or "$ENV_VAR" resolved via getenv when used; "" allowed
  Model         string
  ContextWindow int    // 0 = unset
  ```
- **`func configDir(getenv func(string) string) (string, error)`** (unexported): return `getenv("HARE_CONFIG_DIR")` if non-empty; else `filepath.Join(getenv("XDG_CONFIG_HOME"), "hare")` if `XDG_CONFIG_HOME` non-empty; else `filepath.Join(os.UserHomeDir(), ".config", "hare")`; home error → `determine home directory: %w`.
- **`func loadGlobalConfig(dir string) (globalConfig, error)`** (unexported; `type globalConfig struct { Provider string \`yaml:"provider"\`; Model string \`yaml:"model"\`; ContextWindow int \`yaml:"contextWindow"\` }`):
  - Candidates `filepath.Join(dir, "config.yaml")`, then `config.yml`. `os.Stat` both; errors other than `fs.ErrNotExist` wrapped as `config: %w`. Both exist → `config: both config.yaml and config.yml exist in <dir>`. Neither exists → zero value, nil error. Exactly one exists → read + strict decode it.
  - Validation: `ContextWindow != 0 && ContextWindow < 1000` → `config: <path>: contextWindow must be at least 1000`.
- **`func decodeStrictYAML(path string, data []byte, v any) error`** (unexported): `yaml.NewDecoder(bytes.NewReader(data))` with `dec.KnownFields(true)`. First `Decode(v)`: `io.EOF` (empty/comment-only file) → nil, leaving `v` zero. Any other error → `config: <path>: %w`. Then `var extra any; if err := dec.Decode(&extra); err != io.EOF` → `config: <path>: multiple YAML documents are not supported`. Unknown YAML keys therefore fail via `KnownFields`.
- **`func LoadProviders(dir string) ([]Provider, error)`**:
  - `os.ReadDir(dir)`: `errors.Is(err, fs.ErrNotExist)` → `nil, nil`; other error → `config: read providers directory <dir>: %w`.
  - Iterate entries (ReadDir order): skip directories, names starting with `.`, and any extension whose lowercase form is not `.yaml`/`.yml`. Name = filename minus extension (`foo.bar.yaml` → `foo.bar`).
  - Duplicate name across two files → `config: duplicate provider %q (%s and %s)` with the two paths (first seen, current).
  - Read error → `config: %w`; decode via `decodeStrictYAML` into `struct { BaseURL string \`yaml:"baseUrl"\`; APIKey string \`yaml:"apiKey"\`; Model string \`yaml:"model"\`; ContextWindow int \`yaml:"contextWindow"\` }`.
  - Validate in order, prefixing path: empty `baseUrl` → `config: <path>: baseUrl is required`; empty `model` → `config: <path>: model is required`; `contextWindow != 0 && < 1000` → `config: <path>: contextWindow must be at least 1000`.
  - Store `BaseURL: strings.TrimRight(f.BaseURL, "/")`; sort result by `Name` (`sort.Slice`); return.
- **`func ProviderByName(providers []Provider, name string) (Provider, error)`**: exact match. Not found: no providers → `provider %q not found (no providers configured)`; otherwise `provider %q not found (available: %s)` with names in slice order.
- **`func (p Provider) ResolveAPIKey(getenv func(string) string) (string, error)`**: `""` → `"", nil`. If `APIKey` starts with `$`: variable = `APIKey[1:]`; empty variable → `provider <Name>: invalid apiKey "<raw>"`; `getenv(variable) == ""` → `provider <Name>: apiKey references unset environment variable <variable>`; else return value. Non-`$` values returned literally (no escaping; a literal key must not start with `$`).
- **`func FallbackAPIKey(getenv func(string) string) string`**: `HARE_API_KEY` if non-empty, else `OPENAI_API_KEY` (may be `""`).

### 3. Resolution in `config.Parse` (`internal/config/config.go`)

Extend `Config`:
```go
Provider             string     // selected provider name; "" when none
Providers            []Provider // all loaded providers, sorted by Name
DefaultContextWindow int        // flag > global config > 128000, ignoring provider override
```
(add doc comments; other fields unchanged).

Parse changes, after `fs.Parse` / positional-arg check:

1. Add flag: `fs.StringVar(&providerFlag, "provider", "", "provider name (from <config-dir>/providers)")`.
2. Record explicit flags: `setFlags := map[string]bool{}; fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })`. Keep the `fs.IntVar(&contextWindow, "context-window", 128000, ...)` default; `setFlags["context-window"]` decides whether the flag value is used.
3. Resolve dir via `configDir(getenv)`, then `global, err := loadGlobalConfig(dir)` and `providers, err := LoadProviders(filepath.Join(dir, "providers"))`; return errors as-is.
4. **Provider selection**: name = `--provider` flag, else `getenv("HARE_PROVIDER")`, else `global.Provider`; if still empty and `len(providers) == 1`, use `providers[0].Name` (auto-select single file). If name non-empty, `selected, err := ProviderByName(providers, name)`; return error as-is. Otherwise `selected == nil`.
5. **Field precedence** (each level used only when all higher levels are empty/unset):
   - Model: `--model` → `HARE_MODEL` → `selected.Model` → `global.Model` → existing error `model not set (use --model or HARE_MODEL)` (string unchanged).
   - BaseURL: `--base-url` → `HARE_BASE_URL` → `selected.BaseURL` → `OPENAI_BASE_URL` → `https://api.openai.com/v1`; existing trailing-`/` trim unchanged.
   - APIKey: if `selected != nil && selected.APIKey != ""` → `selected.ResolveAPIKey(getenv)` (error fails `Parse`); else `FallbackAPIKey(getenv)`. Provider credential wins over env keys; env keys are fallback only.
   - ContextWindow:
     ```go
     defaultWindow := 128000
     if global.ContextWindow != 0 { defaultWindow = global.ContextWindow }
     effectiveWindow := defaultWindow
     if selected != nil && selected.ContextWindow != 0 { effectiveWindow = selected.ContextWindow }
     if setFlags["context-window"] { effectiveWindow = contextWindow; defaultWindow = contextWindow }
     ```
     Validate `effectiveWindow < 1000` → existing error `context-window must be at least 1000`.
   - DataDir, Cwd, `-c`/`--session` handling and validation unchanged.
6. Populate `Config{..., Provider: selected.Name (or "" when nil), Providers: providers, DefaultContextWindow: defaultWindow}`.

No providers dir / no global config reproduces today's behavior exactly (including the missing-model message).

### 4. Config tests (`internal/config/config_test.go`, new `internal/config/provider_test.go`)

Isolate every existing test from the real user config: add `"HARE_CONFIG_DIR": t.TempDir()` to env maps in `TestParseFlagPrecedence`, `TestParseEnvPrecedenceOverDefaults`, `TestParseOpenAIFallbacks`, `TestParseBuiltInDefaults`, `TestParseContinueFlags`; in `TestParseValidationErrors` merge it into each subtest's env map (nil → single-entry map); `TestParseUnknownFlag` uses `mapGetenv(map[string]string{"HARE_CONFIG_DIR": t.TempDir()})`.

New tests in `provider_test.go` (write fixture files under `t.TempDir()` with `os.MkdirAll`/`os.WriteFile`):

- `TestParseProviderAndGlobalConfig`: config dir with `providers/alpha.yaml` (`baseUrl: https://alpha.example/v1/`, `apiKey: alpha-key`, `model: alpha-model`, `contextWindow: 64000`), `providers/beta.yaml` (`baseUrl: https://beta.example/v1`, `apiKey: $BETA_KEY`, `model: beta-model`, `contextWindow: 32000`), `config.yaml` (`provider: beta`, `model: global-model`, `contextWindow: 16000`), env `{HARE_CONFIG_DIR: dir, BETA_KEY: "beta-secret"}`. Assert `Parse(nil, env)` yields `Provider=="beta"`, `BaseURL=="https://beta.example/v1"`, `APIKey=="beta-secret"`, `Model=="beta-model"`, `ContextWindow==32000`, `DefaultContextWindow==16000`, `Providers` = `[alpha, beta]`. With `--provider alpha`: alpha fields + `ContextWindow==64000`, `DefaultContextWindow==16000`. With `--provider alpha --model flag-model --base-url http://flag/v1/ --context-window 2000`: flag values win (`BaseURL=="http://flag/v1"`, `ContextWindow==2000`, `DefaultContextWindow==2000`), `APIKey=="alpha-key"`. With env `HARE_PROVIDER=alpha`, `HARE_MODEL=env-model`, `HARE_BASE_URL=http://env/v1/`, `HARE_API_KEY=env-key`: `Model=="env-model"`, `BaseURL=="http://env/v1"`, `APIKey=="alpha-key"` (provider key still wins).
- `TestParseSingleProviderAutoSelect`: only `providers/only.yaml` → `Parse(nil, env)` selects `"only"` and uses its fields; `--model x` overrides just the model. Two providers + `--model m` and no selection → `Provider==""`, `BaseURL=="https://api.openai.com/v1"`, `APIKey==FallbackAPIKey` (HARE_API_KEY/OPENAI_API_KEY), model `m`; without `--model` → `model not set (use --model or HARE_MODEL)`. Unknown `--provider nope` with two providers → `provider "nope" not found (available: alpha, beta)`; `HARE_PROVIDER=x` with no providers → `provider "x" not found (no providers configured)`. Provider without `apiKey` + env `HARE_API_KEY=hare-key` → `APIKey=="hare-key"`; with only `OPENAI_API_KEY=openai-key` → `"openai-key"`.
- `TestParseProviderConfigErrors` table asserting exact strings (paths from `filepath.Join(configDir, ...)`):
  - missing `baseUrl` / missing `model` / `contextWindow: 500` in a provider file → messages above.
  - duplicate `alpha.yaml` + `alpha.yml` → `config: duplicate provider "alpha" (<alpha.yaml path> and <alpha.yml path>)`.
  - `config.yaml` with `contextWindow: 10` → `config: <path>: contextWindow must be at least 1000`.
  - both `config.yaml` and `config.yml` → `config: both config.yaml and config.yml exist in <dir>`.
  - malformed YAML and unknown key (`nope: 1`) → error starts `config: ` and contains the file path (`strings.Contains`; yaml wording is library-defined).
  - non-YAML files (`README.md`, `notes.txt`), dotfiles (`.hidden.yaml`), and subdirectories under `providers/` are ignored (no error, no providers).
  - missing `providers/` dir → no error, `Providers` empty.
- `TestProviderResolveAPIKey`: literal passthrough; `$VAR` with value; `$VAR` missing → `provider alpha: apiKey references unset environment variable VAR`; `$` → `provider alpha: invalid apiKey "$"`; empty → `""`, nil. Also `Parse` with selected provider using `$UNSET` fails with the same unset-variable error.
- `TestConfigDirResolution`: `HARE_CONFIG_DIR` takes precedence over `XDG_CONFIG_HOME` (fixture only in HARE_CONFIG_DIR loads); with HARE_CONFIG_DIR unset, `<XDG_CONFIG_HOME>/hare/providers/x.yaml` is loaded; with both unset, `t.Setenv("HOME", tmp)` + `<tmp>/.config/hare/providers/home.yaml` is loaded.

### 5. Agent provider switching (`internal/agent/agent.go`)

Add to `agent.Config` (with doc comments):
```go
DefaultContextWindow int
Providers            []config.Provider
Provider             string
Getenv               func(string) string // defaults to os.Getenv when nil
```
Add to `Agent`: `provider string`, `providers []config.Provider` (copy of `cfg.Providers`, sorted by `Name` via `sort.Slice`), `defaultContextWindow int`, `getenv func(string) string`. In `New`: default nil `Getenv` to `os.Getenv`, store all fields.

New methods (near `Model`/`SetModel`):
```go
func (a *Agent) Provider() string            // active provider name, "" when none
func (a *Agent) ProviderNames() []string     // names in sorted catalog order
func (a *Agent) SetProvider(name string) error
```
`SetProvider`:
1. `p, err := config.ProviderByName(a.providers, name)`; error → return it.
2. Compute key before mutating: if `p.APIKey != ""` → `p.ResolveAPIKey(a.getenv)` (error → return it); else `config.FallbackAPIKey(a.getenv)`.
3. Apply atomically (only after step 2 succeeds): `a.client.BaseURL = strings.TrimRight(p.BaseURL, "/")`, `a.client.APIKey = key`, `a.client.Model = p.Model`, `a.provider = p.Name`, and `a.contextWindow = p.ContextWindow` when non-zero, else `a.defaultContextWindow`. Failure leaves client, provider, and context window untouched.

Imports added: `os`, `sort`, `github.com/RandomLemon/hare/internal/config` (`strings`/`fmt` already imported). No cycle: `config` imports only stdlib + yaml.

Tests in `internal/agent/agent_test.go` — `TestSetProvider` (package-internal test accesses `a.client`, `a.contextWindow`):
- Agent built with `llm.New("http://a/v1", "key-a", "model-a")`, `ContextWindow: 64000`, `DefaultContextWindow: 128000`, `Provider: "a"`, `Getenv` backed by a map, and `Providers`: `a` (baseUrl `http://a/v1`, key `key-a`, model `model-a`, ctx 64000), `b` (baseUrl `http://b/v1/`, key `key-b`, model `model-b`, ctx 32000), `c` (baseUrl `http://c/v1`, no key, model `model-c`, no ctx), `d` (key `$MISSING`).
- Assert initial `Provider()=="a"`, `Model()=="model-a"`, `ProviderNames()==[a b c d]`.
- `SetProvider("b")`: nil error; `Provider()=="b"`, `Model()=="model-b"`, `a.client.BaseURL=="http://b/v1"`, `a.client.APIKey=="key-b"`, `a.contextWindow==32000`.
- `SetProvider("c")`: `a.contextWindow==128000`, `a.client.APIKey=="hare-key"` (from `Getenv["HARE_API_KEY"]`), model `model-c`.
- `SetProvider("nope")`: error `provider "nope" not found (available: a, b, c, d)`; state still provider `c`, model `model-c`.
- `SetProvider("d")`: error `provider d: apiKey references unset environment variable MISSING`; state unchanged.

### 6. TUI command and header (`internal/tui/commands.go`, `internal/tui/view.go`) + wiring (`cmd/hare/main.go`)

`commands.go`:
- `/help` notice becomes `"Commands: /help /new /resume /tree /compact /model [name] /provider [name] /quit\nKeys: enter send, ctrl+j newline, ctrl+o expand tools, pgup/pgdn scroll, esc abort/cancel, ctrl+c quit"`.
- Add `case "/provider":` (before `/quit`):
  - `arg == ""`: show notice. Current name `cur := m.agent.Provider()`; if empty use `"none"`. `names := m.agent.ProviderNames()`. If `len(names)==0` → `"provider: " + cur + " (no providers configured)"`; else `fmt.Sprintf("provider: %s (available: %s)", cur, strings.Join(names, ", "))`.
  - `arg != ""`: `if err := m.agent.SetProvider(arg); err != nil { m.notices = append(m.notices, "error: "+err.Error()) }`. On success no notice (header updates on the next render, mirroring `/model`).
- Commands only execute in `stateIdle` (existing `submit` path), so no concurrency guard is needed. Catalog is the startup snapshot; no file reload.

`view.go` `View()`: compute `modelLabel := m.agent.Model()`; when `p := m.agent.Provider(); p != ""` set `modelLabel = p + "/" + modelLabel`; use it in the existing header `fmt.Sprintf("hare  %s  session %s  %s", modelLabel, m.sessionID, m.statusText())`. No provider → header unchanged.

`cmd/hare/main.go` `agent.New(agent.Config{...})`: add
```go
DefaultContextWindow: cfg.DefaultContextWindow,
Providers:            cfg.Providers,
Provider:             cfg.Provider,
Getenv:               os.Getenv,
```
No changes to `llm.New`, `tui.NewModel`, or their call sites.

### 7. E2E coverage (`e2e/e2e_test.go`)

- `fakeRequest`: add `Authorization string` (no JSON tag); in `fakeServer.handle`, after unmarshaling the body set `req.Authorization = r.Header.Get("Authorization")`.
- Split `startTUI` into env-based helper so new tests can control env:
  - `func startTUIEnv(t *testing.T, bin, workspace, dataDir string, env map[string]string, extraArgs ...string) string`: copy env; if `HARE_CONFIG_DIR` absent set `t.TempDir()`; if `HARE_DATA_DIR` absent set `dataDir`; build `env K=V ... <quoted bin> <quoted args>` (keys fixed identifiers, values via existing `shellQuote`), `tmux new-session` as today.
  - `startTUI(...)` keeps its signature and calls `startTUIEnv` with `HARE_MODEL=test`, `HARE_BASE_URL=server.srv.URL`, `HARE_API_KEY=test`, `HARE_DATA_DIR=dataDir`.
- New `TestTUIProviderSwitch` (skip if tmux missing, `buildBinary`):
  - `configDir := t.TempDir()`, write `providers/alpha.yaml` (`baseUrl: <server.srv.URL>`, `apiKey: alpha-key`, `model: alpha-model`, `contextWindow: 128000`), `providers/beta.yaml` (`baseUrl: <server.srv.URL>`, `apiKey: beta-key`, `model: beta-model`, `contextWindow: 128000`), and `config.yaml` (`provider: alpha`).
  - `server := newFakeServer(t, e2eResponse{Text: "alpha reply"}, e2eResponse{Text: "beta reply"})`.
  - Env map: `HARE_CONFIG_DIR=configDir`, `HARE_DATA_DIR=dataDir`, and explicitly empty `HARE_MODEL`, `HARE_BASE_URL`, `HARE_API_KEY`, `HARE_PROVIDER`, `OPENAI_API_KEY`, `OPENAI_BASE_URL` to mask inherited shell env; no extra args.
  - Steps: wait for pane `alpha/alpha-model` and `ready`; send `hi`, wait `alpha reply`; send `/provider`, wait for notice `provider: alpha (available: alpha, beta)`; send `/provider beta`, wait `beta/beta-model`; send `again`, wait `beta reply`; send `/provider nope`, wait pane contains `provider "nope" not found (available: alpha, beta)`.
  - Assert `server.snapshot()` has 2 requests: `[0].Model=="alpha-model"`, `[0].Authorization=="Bearer alpha-key"`; `[1].Model=="beta-model"`, `[1].Authorization=="Bearer beta-key"`.

## Critical files & anchors

- `internal/config/config.go` — `Config`, `Parse`: flag parsing and precedence resolution; `setFlags` via `fs.Visit` for `context-window`.
- `internal/config/provider.go` — new: `Provider`, `LoadProviders`, `loadGlobalConfig`, `ProviderByName`, `ResolveAPIKey`, `FallbackAPIKey`, `configDir`, `decodeStrictYAML`.
- `internal/agent/agent.go` — `Config`, `Agent`, `New`, `Model`/`SetModel` region: provider fields, `Provider`, `ProviderNames`, `SetProvider`.
- `internal/tui/commands.go` — `runCommand` switch (`/model`, `/quit`) and `/help` text; `/provider` case.
- `e2e/e2e_test.go` — `startTUI`, `fakeServer.handle`/`fakeRequest`, new `TestTUIProviderSwitch`.

## Verification

Run in repo root (`/home/int16/code/hare`); `go` and `tmux` are on PATH in the dev shell.

1. `go get gopkg.in/yaml.v3@v3.0.1 && go mod tidy && go build ./...` — dependency added, all packages compile.
2. `go test ./internal/config` — existing tests (with `HARE_CONFIG_DIR` isolation) plus new loader/precedence tests pass. Spot checks: config dir with `alpha.yaml`/`beta.yaml`/`config.yaml` → `Parse(nil, env)` yields `Provider=="beta"`, `Model=="beta-model"`, `APIKey=="beta-secret"`, `ContextWindow==32000`, `DefaultContextWindow==16000`; malformed provider file → error prefixed `config: ` and naming the file; empty config dir + `--model m` → today's defaults (`BaseURL=="https://api.openai.com/v1"`, `ContextWindow==128000`).
3. `go test ./internal/agent` — `TestSetProvider` passes (switch updates `client.BaseURL`/`APIKey`/`Model` and `contextWindow`, unknown/unset-env failures leave state unchanged); existing agent tests pass unchanged.
4. `go test ./e2e` — existing TUI tests pass with the isolated `HARE_CONFIG_DIR`; `TestTUIProviderSwitch` proves the real binary: header shows `alpha/alpha-model`, first request carries `model=alpha-model` + `Authorization: Bearer alpha-key`; `/provider beta` changes header to `beta/beta-model`, second request carries `model=beta-model` + `Authorization: Bearer beta-key`; `/provider nope` shows the not-found error notice.

Contingency: if `go get` cannot reach the proxy, run `GOPROXY=off go get gopkg.in/yaml.v3@v3.0.1` (zip and mod are already in the local module cache). If `tmux` is missing, step 4 skips; verify the TUI manually by creating a temp dir with `providers/` and `config.yaml`, then `HARE_CONFIG_DIR=<dir> HARE_DATA_DIR=<tmp> go run ./cmd/hare` and checking the header after `/provider alpha`, `/provider`, and `/provider nope`.

## Assumptions & contingencies

- **Provider `apiKey` beats env keys**: when a selected provider declares `apiKey` (literal or `$VAR`), `HARE_API_KEY`/`OPENAI_API_KEY` are ignored; they only fall back when the provider has no `apiKey` or no provider is active. This keeps a fresh startup and `/provider` switch using the same credential rule and makes provider switches actually switch credentials.
- **Single-file auto-select**: when no `--provider`, `HARE_PROVIDER`, or `config.yaml` `provider` is set and exactly one provider file exists, that provider is selected. With two or more files and no selection, no provider is active and legacy CLI/env/default resolution applies (not an error).
- **Config directory**: `HARE_CONFIG_DIR` overrides; else `$XDG_CONFIG_HOME/hare`; else `~/.config/hare` (so the default provider directory is literally `~/.config/hare/providers/`).
- **Startup snapshot**: `/provider` switches among providers loaded at startup; editing files requires a restart. `/provider <name>` replaces baseUrl/apiKey/model with the provider's values and resets context window to the provider's `contextWindow` or, when omitted, to the startup default from flag/global config/128000 (`DefaultContextWindow`).
- **YAML strictness**: unknown fields in `config.yaml` and provider files are errors; empty global config is allowed; `apiKey` values starting with `$` are always env references.
