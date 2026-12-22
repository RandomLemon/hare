# hare — minimal pi-style coding agent in Go

## Context

`/home/int16/code/hare` contains only `LICENSE` (MIT) and a git remote (`github.com/RandomLemon/hare`). Build `hare`, a minimal terminal coding agent modeled on pi:

- Go executable, OpenAI-compatible Chat Completions API (streaming + tool calls), base URL / model / key configurable.
- Full-screen Bubble Tea TUI.
- Four built-in tools: `read`, `write`, `edit`, `bash`; sequential execution; no approval prompts by default (`--ask` gates write/edit/bash only).
- Agent loop with append-only JSONL tree sessions (`id`/`parentId`), resume, in-session branching via `/tree`, automatic + manual context compaction, layered system prompt with `AGENTS.md` walk-up, small slash-command set.
- Reproducible environment via a Nix flake devShell (`nix develop`).

Do not build: extension API, MCP, subagents, non-interactive/print mode, mid-stream steering, parallel tool execution, session sharing, mouse support. Dependencies: standard library + `charmbracelet` TUI packages only.

## Approach

### 1. Nix dev shell and Go module

Create `flake.nix`:

```nix
{
  description = "hare - minimal pi-style coding agent";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in {
      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [ go gopls gotools tmux ];
        };
      });
    };
}
```

- `nixpkgs` Go is currently 1.27.4 (verified with `nix eval --raw nixpkgs#go.version`). Do not add a `packages` output (avoids `vendorHash`).
- `git add -A` after creating files: Nix flakes in a git repo only see staged/tracked files. Then `nix develop -c go version` materializes `flake.lock`.
- `go mod init github.com/RandomLemon/hare`; keep the generated `go` directive.
- Pin TUI deps (all verified present on `proxy.golang.org`): `go get github.com/charmbracelet/bubbletea@v1.3.11 github.com/charmbracelet/bubbles@v1.0.1 github.com/charmbracelet/lipgloss@v1.1.1`. Run `go mod tidy`.
- Verified API surface (confirm with `nix develop -c go doc <pkg>` before use):
  - bubbletea: `NewProgram(Model, ...ProgramOption) *Program`, `WithAltScreen()`, `Program.Send(Msg)`, `Program.Quit()`, `Program.Run()`, `tea.KeyMsg.String()`, constants `KeyCtrlJ`, `KeyEsc`, `KeyPgUp`, `KeyPgDown`, `tea.Quit`.
  - bubbles/textarea (`v1.0.1`): `New()`, `SetValue`, `Value`, `SetWidth`, `SetHeight`, `Focus`, `Blur`, `CursorEnd`, `Reset`, `Update`, `View`, exported `KeyMap` with `InsertNewline` (`key.NewBinding(key.WithKeys(...))` from `github.com/charmbracelet/bubbles/key`).
  - bubbles/viewport (`v1.0.1`): `New(w,h)`, exported `Width`/`Height` fields, `SetContent`, `GotoBottom`, `Update`, `View`.
- Package layout:

```
cmd/hare/main.go
internal/config/config.go
internal/llm/types.go        client.go
internal/session/session.go  store.go
internal/prompt/prompt.go
internal/tools/tools.go      read.go write.go edit.go bash.go
internal/agent/agent.go      events.go compact.go
internal/tui/model.go        view.go styles.go commands.go
e2e/e2e_test.go
```

Never write to stdout/stderr while the TUI runs (Bubble Tea owns the terminal); surface runtime errors as TUI notices, startup errors to stderr before exit code 1 with prefix `hare: `.

### 2. Session storage (`internal/session`)

Append-only JSONL tree. One file per session at `<dataDir>/sessions/<encoded-cwd>/<session-id>.jsonl`.

```go
type EntryType string
const (
    EntryUser       EntryType = "user"
    EntryAssistant  EntryType = "assistant"
    EntryTool       EntryType = "tool"
    EntryCompaction EntryType = "compaction"
)

type ToolCall struct {
    ID   string `json:"id"`
    Name string `json:"name"`
    Args string `json:"args"` // raw JSON object text exactly as produced by the model
}

type Entry struct {
    ID         string     `json:"id"`
    ParentID   string     `json:"parentId,omitempty"`
    Timestamp  string     `json:"timestamp"` // UTC RFC3339
    Type       EntryType  `json:"type"`
    Content    string     `json:"content,omitempty"`    // user text, assistant text, tool result
    ToolCalls  []ToolCall `json:"toolCalls,omitempty"`  // assistant only
    ToolCallID string     `json:"toolCallId,omitempty"` // tool only
    ToolName   string     `json:"toolName,omitempty"`   // tool only
    Summary    string     `json:"summary,omitempty"`    // compaction only
}
```

Line 1 is the header: `{"type":"header","version":1,"id":"<id>","cwd":"<abs cwd>","createdAt":"<RFC3339>"}`.

- `EncodeCwd(cwd string) string`: `filepath.Clean(cwd)`, replace every `/` with `-`; if result is `""` or `"-"` use `"-root"`. `/home/int16/code/hare` → `-home-int16-code-hare`.
- Session ID: `time.Now().Format("20060102-150405")` + `"-"` + 4 lowercase hex chars from `crypto/rand`. On `O_CREATE|O_EXCL` collision retry up to 5 times with fresh random suffix.
- `PathFor(dataDir, cwd, id string) string` → `filepath.Join(dataDir, "sessions", EncodeCwd(cwd), id+".jsonl")`.
- `Create(dataDir, cwd string) (*Session, error)`: `MkdirAll(dir, 0o755)`, write header, keep file open for append (`O_APPEND|O_WRONLY`).
- `Load(path string) (*Session, error)`: parse header (must have `type=="header"` and `version==1` else error `session: invalid header in <path>`); parse subsequent non-empty lines. A JSON error on the final line (possibly truncated by a crash) is ignored. Any other malformed line or an entry whose non-empty `ParentID` is unknown returns `session: <path> line <n>: <reason>`. Reject duplicate IDs. Open the file for append. `leafID` = last entry ID, or `""` when no entries.
- `(*Session) Append(e Entry) (Entry, error)`: sets `ID = "e" + strconv.Itoa(len(entries)+1)`, `ParentID = leafID`, `Timestamp = time.Now().UTC().Format(time.RFC3339)`; one JSON line + `\n`; updates in-memory entries/byID/leafID; returns stored entry. Append failures (write error) return the error and leave state unchanged.
- `(*Session) SetLeaf(id string) error`: `""` allowed (root); otherwise ID must exist else `unknown entry "<id>"`. Not persisted: on reload the leaf is the last entry in the file (a pure `/tree` jump followed by quit is not remembered).
- `(*Session) Branch() []Entry`: walk `leafID` → `ParentID` to root, reverse. Empty slice if `leafID == ""`.
- `(*Session) All() []Entry`: copy in file order. `(*Session) LeafID() string`. `(*Session) Close() error`.
- `Summary{ID, Path, CreatedAt string; EntryCount int; FirstUserPreview string; ModTime time.Time}`.
- `List(dataDir, cwd string) ([]Summary, error)`: missing dir → `nil, nil`. For each `*.jsonl`: parse header, count entries, preview = first user entry `Content` with newlines replaced by spaces, truncated to 50 runes + `…`. Files that fail to parse are skipped. Sort by `ModTime` descending.
- `Latest(dataDir, cwd string) (Summary, bool, error)`.

Tests (`session_test.go`): create→append→reload preserves entries/leaf; truncated final line ignored and subsequent append works; invalid header errors; unknown parent errors; SetLeaf+Branch walks the chosen path while `All` keeps both branches; List sorting/skip malformed; EncodeCwd cases.

### 3. System prompt (`internal/prompt`)

`Build(cwd string) (string, error)` returns the base prompt with AGENTS.md files appended.

Base prompt (verbatim, `<cwd>` replaced by absolute path):

```
You are hare, a coding agent working in the repository at <cwd>.

Use the provided tools to inspect and change the workspace:
- read: read a file with line numbers; use offset and limit for large files.
- edit: replace an exact, unique string in an existing file; read the file first.
- write: create or overwrite a file; parent directories are created automatically.
- bash: run a bash command in the working directory and return its output and exit code.

Rules:
- Make minimal, focused changes that match the existing code style.
- Verify your work with bash (tests, builds) when possible.
- When a tool returns an error, read it and adjust; do not repeat the same failing call.
- Keep replies concise and end with a short summary of what you changed.
```

- Walk from `cwd` upward to `/`; collect every existing `AGENTS.md`. Append in root→cwd order (most specific last), each as `"\n\n# AGENTS.md (" + absPath + ")\n" + content`.
- Missing file: skip. Read error (exists but unreadable): return `prompt: read <path>: <err>`.

Test: temp dir with AGENTS.md at parent and child → child appears after parent and both after base prompt; no files → base prompt only.

### 4. OpenAI-compatible client (`internal/llm`)

```go
type ToolCall struct{ ID, Name, Args string } // Args = raw JSON text
type ToolDef struct{ Name, Description string; Parameters json.RawMessage } // JSON Schema object
type Message struct {
    Role       string // "system" | "user" | "assistant" | "tool"
    Content    string
    ToolCalls  []ToolCall // assistant
    ToolCallID string     // tool
}
type Usage struct {
    PromptTokens     int `json:"prompt_tokens"`
    CompletionTokens int `json:"completion_tokens"`
}
type Event struct {
    TextDelta      string
    ReasoningDelta string
    Usage          *Usage
}
type Completion struct {
    Text, Reasoning string
    ToolCalls       []ToolCall
    Usage           *Usage
    FinishReason    string
}
type Client struct {
    BaseURL, APIKey, Model string // BaseURL has trailing "/" trimmed
    HTTP                   *http.Client
}
func New(baseURL, apiKey, model string) *Client // http.Client with no Timeout (streams are long)
func (c *Client) Stream(ctx context.Context, messages []Message, tools []ToolDef, onEvent func(Event)) (*Completion, error)
func (c *Client) Complete(ctx context.Context, messages []Message) (string, error)
```

Wire request (`POST BaseURL + "/chat/completions"`):

- `Content-Type: application/json`; `Accept: text/event-stream` for Stream; `Authorization: Bearer <APIKey>` only when APIKey is non-empty.
- Body: `{"model":..., "messages":[...], "tools":[...], "stream":true, "stream_options":{"include_usage":true}}` for Stream; `{"model":..., "messages":[...], "stream":false}` (no tools, no stream_options) for Complete. Never send temperature.
- Message mapping: system/user/tool → `{"role":"<role>","content":"..."}` plus `"tool_call_id"` for tool (never send a `name` field); assistant → `{"role":"assistant","content":"<text, may be empty>","tool_calls":[{"id":"...","type":"function","function":{"name":"...","arguments":"<raw Args string>"}}]}` (omit `tool_calls` when none).
- Tool mapping: `{"type":"function","function":{"name":...,"description":...,"parameters":<Parameters raw JSON>}}`.
- Non-2xx response: read up to 64 KiB body, return `llm: HTTP <status>: <trimmed body>`.
- Stream decoding with `bufio.Reader.ReadString('\n')` (no line-length cap). For each line starting with `data:`: payload = `strings.TrimSpace(strings.TrimPrefix(line, "data:"))`; `[DONE]` ends the stream; otherwise unmarshal chunk:
  - `{"error":{"message":"..."}}` → return `llm: stream error: <message>`.
  - `choices[0].delta.content` → append to Text, call `onEvent(Event{TextDelta: delta})`.
  - `choices[0].delta.reasoning_content` → append to Reasoning, call `onEvent(Event{ReasoningDelta: delta})`.
  - `choices[0].delta.tool_calls[]`: accumulate by `index` (ascending order): `ID` = first non-empty `id`; `Name += function.name`; `Args += function.arguments`.
  - `choices[0].finish_reason` (non-empty string) → record.
  - top-level `usage` non-nil → record and call `onEvent(Event{Usage: usage})`.
  - `io.EOF` is a normal stream end (some providers omit `[DONE]`). Other read errors: return `ctx.Err()` if non-nil, else `llm: read stream: <err>`.
  - After the loop: if `ctx.Err() != nil` return it. Assemble tool calls in index order; missing ID → `fmt.Sprintf("call_%d", index)`; drop a call whose final `Name` is empty.
- Complete: parse JSON response `choices[0].message.content`; top-level `error.message` → error; non-2xx as above; fewer than one choice → `llm: empty response`. Return content string.

Tests (`httptest.Server`): SSE text + split tool-call fragments + usage + `[DONE]` → assembled Completion and callback deltas; tool-call name/args split across chunks; missing id synthesized; `data: {"error":...}` fails; non-200 fails with status/body; `Complete` parses content and errors; request JSON matches wire format (assistant `tool_calls`, tool `tool_call_id`, `stream_options`); canceled context returns `context.Canceled`.

### 5. Tools (`internal/tools`)

```go
type Tool interface {
    Name() string
    Description() string
    Parameters() json.RawMessage // JSON Schema object
    // progress receives incremental output chunks for streaming display (only bash emits any).
    Execute(ctx context.Context, args json.RawMessage, progress func(chunk string)) (string, error)
}
func All(workspace string) []Tool // [read, write, edit, bash]
```

Agent-facing error convention: `Execute` returns `(content, err)`; the agent turns `err` into tool result content `"error: " + err.Error()` (and `"error: aborted"` when `ctx` was canceled). Tools never write to stdout/stderr. Paths: `resolve(workspace, p)`: empty → error; absolute → `filepath.Clean(p)`; relative → `filepath.Join(workspace, p)`. No sandbox: absolute paths and `..` are allowed. Args unmarshal failure → error `invalid arguments: <err>`.

Exact schemas and behavior:

**read** — description: `Read a text file from the workspace. Returns numbered lines. Use offset and limit to page through large files.`
Schema: required `["path"]`; properties `path` string, `offset` integer (`1-based line number to start reading from (default 1)`), `limit` integer (`maximum number of lines to read (default 1000)`).
- Empty path → `path is required`; `offset < 0` or `limit < 0` → `offset/limit must be >= 1` (0 or absent = default).
- Stat: directory → `<resolve> is a directory`; other stat error returned.
- Binary detection: NUL byte in first 8192 bytes → `binary file: <resolve> (<N> bytes)`.
- Split content on `\n`; drop one trailing empty element if the file ends with `\n`. Empty file → result `empty file: <resolve>`.
- `offset > len(lines)` → `offset <offset> is past end of file (<len> lines)`.
- Emit lines from `offset` for at most `limit` lines, each `fmt.Sprintf("%6d\t%s\n", lineNo, line)`, stopping before the 64 KiB (65536-byte) output cap is exceeded.
- If not all remaining lines were shown: append `[showing lines <first>-<last> of <total>; use offset=<last+1> to continue]` (the numbered lines already end with `\n`, so the trailer is its own line). No trailer when the whole remainder fit.

**write** — description: `Create or overwrite a file with the given content. Creates parent directories as needed.`
Schema: required `["path"]`; properties `path` string, `content` string (absent = empty file).
- Empty path → `path is required`. Existing directory at path → `is a directory: <resolve>`. `MkdirAll(filepath.Dir(resolve), 0o755)` then `os.WriteFile(resolve, []byte(content), 0o644)`; errors wrapped as `write <resolve>: <err>`.
- Success: `wrote <len(content)> bytes to <resolve>`.

**edit** — description: `Replace one exact occurrence of oldText with newText in an existing file. oldText must match exactly once.`
Schema: required `["path", "oldText"]`; properties `path`, `oldText`, `newText` (absent = delete) strings.
- Empty path/oldText → `path is required` / `oldText must not be empty`.
- `os.ReadFile` error → `read <resolve>: <err>`.
- `n := strings.Count(content, oldText)`: 0 → `oldText not found in <resolve>`; `n > 1` → `oldText occurs <n> times in <resolve>; include more context so it matches exactly once`; 1 → `strings.Replace(content, oldText, newText, 1)` written via `os.WriteFile(resolve, data, 0o644)` (existing mode preserved); error → `write <resolve>: <err>`. Success: `edited <resolve>`.

**bash** — description: `Run a shell command with bash in the workspace. Returns combined stdout/stderr and the exit code.`
Schema: required `["command"]`; properties `command` string, `timeout` integer (`timeout in seconds (default 120, max 600)`).
- Empty command → `command is required`; `timeout == 0` → 120; `< 0 || > 600` → `timeout must be between 1 and 600 seconds`.
- Execute: `ctx2, cancel := context.WithTimeout(ctx, timeout)`; `exec.CommandContext(ctx2, "bash", "-c", command)`; `Dir = workspace`; `Env = os.Environ()`; `SysProcAttr = &syscall.SysProcAttr{Setpgid: true}`; `cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }`; `cmd.WaitDelay = 2 * time.Second`.
- Single `os.Pipe` for both `Stdout` and `Stderr`; after `Start()` close the write end in the parent; read chunks (4 KiB) until EOF, appending to the captured output and calling `progress(string(chunk))` when non-nil; close read end; `cmd.Wait()`.
- Cancel handling: if parent `ctx.Err() != nil` return `"", ctx.Err()`. Output cap 40,000 bytes: keep first 20,000 + `\n...[truncated <total-40000> bytes]...\n` + last 20,000.
- Footer: if `errors.Is(ctx2.Err(), context.DeadlineExceeded)` → `[timed out after <timeout>s]`; else if `cmd.ProcessState.ExitCode() < 0` → `[terminated by signal]`; else `[exit code: <code>]`. Content = captured output (ensure it ends with `\n` when non-empty) + footer; if output empty, content = footer alone.

Tests in temp dirs: read numbering/offset/limit/truncation trailer, binary, directory; write mkdir + overwrite; edit 0/1/many occurrences + delete via empty newText; bash `echo hi` → `hi\n[exit code: 0]`, `exit 3` → `[exit code: 3]`, timeout `sleep 5` timeout 1 → contains `[timed out after 1s]`, progress receives chunks for `echo a; echo b`, output >40,000 bytes truncated with marker; relative path resolution; errors match exact strings above.

### 6. Agent loop, context, compaction (`internal/agent`)

```go
type EventType int
const (
    EventEntry EventType = iota // Entry != nil: an entry appended to the session
    EventTextDelta              // Delta
    EventReasoningDelta         // Delta
    EventToolStart              // ToolCallID, ToolName, ToolArgs
    EventToolProgress           // ToolCallID, Chunk
    EventCompactionStart
    EventUsage                  // Usage
    EventNotice                 // Text: non-fatal warning
)

type Event struct {
    Type       EventType
    Entry      *session.Entry
    Delta      string
    ToolCallID string
    ToolName   string
    ToolArgs   string
    Chunk      string
    Usage      *llm.Usage
    Text       string
}

type Config struct {
    Client        *llm.Client
    Session       *session.Session
    DataDir       string
    Cwd           string
    SystemPrompt  string
    Tools         []tools.Tool
    ContextWindow int
    Ask           bool
    Approve       func(ctx context.Context, toolName, argsJSON string) (bool, error)
    Emit          func(Event)
}
func New(cfg Config) *Agent
```

Agent stores tools in a `map[string]tools.Tool`. `maxToolRounds = 50` LLM requests per turn.

**Methods**

```go
func (a *Agent) RunTurn(ctx context.Context, userText string) error
func (a *Agent) Compact(ctx context.Context) (compacted bool, err error)
func (a *Agent) Branch() []session.Entry       // copy of active branch
func (a *Agent) Entries() []session.Entry      // copy in file order
func (a *Agent) LeafID() string
func (a *Agent) SetLeaf(id string) error
func (a *Agent) NewSession() (id string, err error) // create file, swap, close old
func (a *Agent) LoadSession(id string) error        // session.Load(PathFor(DataDir, Cwd, id)), swap, close old
func (a *Agent) ListSessions() ([]session.Summary, error)
func (a *Agent) SessionID() string
func (a *Agent) Model() string
func (a *Agent) SetModel(name string)
func (a *Agent) Close() error
```

Concurrency contract: `Session` is touched only by (a) the single worker goroutine running `RunTurn`/`Compact` and (b) the TUI's synchronous Update handler while idle (no worker running). The TUI never starts a second worker before `workerDoneMsg` for the previous one; `RunTurn`/`Compact` are never called concurrently.

**Events**: every `session.Append` emits `EventEntry` with a copy of the stored entry (user, assistant, tool, compaction). Deltas/progress/usage/notices are emitted as they occur. `EventEntry` for a tool result is the only "tool finished" signal.

**RunTurn** (exact order):

1. Append user entry `{Type: EntryUser, Content: userText}`; emit `EventEntry`. Append error → return it.
2. `rounds := 0`. Loop:
   1. If `rounds >= 50` → return `reached max tool rounds (50)`. If `ctx.Err() != nil` → return `ctx.Err()`.
   2. `msgs := a.contextMessages()`.
   3. If `a.estimateTokens(msgs) > a.contextWindow*3/4`: call `a.compact(ctx)`. On error: if `ctx.Err() != nil` return it; else emit `EventNotice{Text: "compaction failed: " + err.Error()}` and keep `msgs`. On success rebuild `msgs = a.contextMessages()`. At most one compaction attempt per LLM request, never loop.
   4. `comp, err := a.client.Stream(ctx, msgs, toolDefs, onEvent)` where `onEvent` forwards `TextDelta`→`EventTextDelta`, `ReasoningDelta`→`EventReasoningDelta`, `Usage`→`EventUsage`. On error return `err`. `rounds++`.
   5. If `len(comp.ToolCalls) == 0 && strings.TrimSpace(comp.Text) == ""` → return `empty response from model` (no assistant entry appended).
   6. Append assistant entry `{Type: EntryAssistant, Content: comp.Text, ToolCalls: converted comp.ToolCalls}`; emit `EventEntry`.
   7. If no tool calls → return `nil`.
   8. For `i, call := range comp.ToolCalls`:
      - If `ctx.Err() != nil`: for `rest` in `comp.ToolCalls[i:]` append tool entry `{Type: EntryTool, ToolCallID: rest.ID, ToolName: rest.Name, Content: "error: aborted"}` and emit `EventEntry`; return `ctx.Err()`.
      - Execute `call` via `executeCall` (below); if `ctx.Err() != nil` after it: append tool entry for `call` with `"error: aborted"`, then the same for `comp.ToolCalls[i+1:]`, emit each, return `ctx.Err()`.
      - Append tool entry `{Type: EntryTool, ToolCallID: call.ID, ToolName: call.Name, Content: result}`; emit `EventEntry`.
   9. Continue loop.

Invariant: an assistant entry containing tool calls is always followed in the branch by one tool entry per call (even on abort), so the OpenAI tool-call protocol stays valid.

`executeCall(ctx, call) string`:
- Unknown tool name → `fmt.Sprintf("error: unknown tool %q", call.Name)`.
- If `Ask` and `call.Name != "read"` and `Approve != nil`: call `Approve(ctx, call.Name, call.Args)`; error → `"error: " + err.Error()`; false → `"error: denied by user"`.
- Emit `EventToolStart{ToolCallID, ToolName, ToolArgs}`.
- `out, err := tool.Execute(ctx, json.RawMessage(call.Args), func(chunk string){ emit(EventToolProgress{ToolCallID: call.ID, Chunk: chunk}) })`.
- If `err != nil`: if `ctx.Err() != nil` → `"error: aborted"`; else `"error: " + err.Error()`. Else return `out`. (Invalid JSON args surface as the tool's `invalid arguments: ...` error.)

**contextMessages()** (LLM message list from active branch):

- `branch := a.session.Branch()`. Find last index `idx` with `Type == EntryCompaction` (`-1` if none).
- Start with `{Role:"system", Content: a.systemPrompt}`.
- If `idx >= 0`: append `{Role:"user", Content: "Summary of the conversation so far:\n\n" + branch[idx].Summary}` and start iterating at `idx+1`.
- Map entries: user → `{Role:"user", Content}`; assistant → `{Role:"assistant", Content, ToolCalls: converted}`; tool → `{Role:"tool", ToolCallID, Content}`. (No compaction entry can appear after `idx`.)
- Repair dangling tool calls: track pending tool-call IDs from the most recent assistant message. When the next message would be non-tool (or at end) while pending IDs remain, insert `{Role:"tool", ToolCallID: id, Content: "error: interrupted"}` for each pending ID (ascending call order) before it. A tool message whose ID matches a pending ID removes it. This keeps crashed/partial sessions sendable.

**Token estimate** (`estimateTokens(msgs []llm.Message) int`, package-level helpers):
- `estimateText(s) = sum over runes: r < 128 → 0.25, else → 1`.
- Per message: `4 + estimateText(Content) + Σ(estimateText(call.Name) + estimateText(call.Args))`.
- Add `estimateText(<JSON of the tool definitions array>)`.
- Return `int(math.Ceil(total))`.

**Compact** (`Compact(ctx) (bool, error)`):
- `branch := a.session.Branch()`; if `len(branch) == 0` or `branch[len-1].Type == EntryCompaction` → `false, nil` (nothing new to compact).
- Emit `EventCompactionStart`.
- Summarizer input: `msgs := a.contextMessages()`; replace `msgs[0].Content` with `"You summarize coding-agent conversations so work can continue in a fresh context. Output only the summary, in plain text."`; append `{Role:"user", Content: "Summarize the conversation so far so that work can continue from this point. Include the user's goal and constraints, key findings and decisions, files read or changed, the current state of the work, and concrete next steps. Be concise and specific."}`.
- `summary, err := a.client.Complete(ctx, msgs)`; error → `false, err`. If `strings.TrimSpace(summary) == ""` → `false, errors.New("empty compaction summary")`.
- Append `{Type: EntryCompaction, Summary: strings.TrimSpace(summary)}`; emit `EventEntry`; return `true, nil`.

**Agent tests** (scripted `httptest` server; capture request bodies):
1. Tool loop: response 1 streams tool call `bash` with split args; response 2 streams text `all done`. Assert branch types `[user, assistant, tool, assistant]`; tool content `hi\n[exit code: 0]` for `printf hi`; request 2 contains assistant `tool_calls` + matching `role:"tool"` message; events include `EventEntry`×4, `EventToolStart`, `EventTextDelta`; session file reload matches.
2. Unknown tool → tool entry `error: unknown tool "nope"`, next LLM request still made, turn completes. `--ask` mode: `Approve` false for `write` → `error: denied by user`; `read` never calls `Approve`.
3. Dangling repair: session manually containing assistant with 2 tool calls and 1 tool entry → `contextMessages` inserts synthetic `error: interrupted` tool message before continuing.
4. Auto compaction with tiny `ContextWindow` (e.g. 60): server observes non-stream summary request first, then stream request whose messages are `[system, user summary, ...]` without the pre-compaction entries; branch `[user, compaction, assistant]`; `EventCompactionStart` emitted; compaction failure path emits `EventNotice` and still performs the stream call.
5. Manual `Compact` on empty session → `false, nil`, no HTTP request. On non-empty → compaction entry appended, `Branch` ends with it, next `RunTurn` sends summary message.
6. Abort mid-stream: cancel ctx after first delta → `RunTurn` returns `context.Canceled`, branch has only the user entry, partial text not appended. Abort during tool loop (fake tool blocks on ctx) → assistant entry with 2 calls gets 2 tool entries `error: aborted`, returns `context.Canceled`.
7. `SetLeaf("e1")` then `RunTurn`: new user entry `ParentID == "e1"`; `All()` retains other branch; `NewSession`/`LoadSession` switch IDs and files.

### 7. Config, TUI, entrypoint

#### 7.1 `internal/config`

```go
type Config struct {
    Model, BaseURL, APIKey, DataDir, Cwd string
    ContextWindow                        int
    Ask, Continue                        bool
    SessionID                            string
}
func Parse(args []string, getenv func(string) string) (*Config, error)
```

Use `flag.NewFlagSet("hare", flag.ContinueOnError)` with defaults chosen so env fallback is detectable:
- `model` (default `""`; fallback `HARE_MODEL`), `base-url` (fallback `HARE_BASE_URL`, then `OPENAI_BASE_URL`, then `https://api.openai.com/v1`), `data-dir` (fallback `HARE_DATA_DIR`, then `$HOME/.hare` via `os.UserHomeDir`), `context-window` int default `128000`, `ask` bool, `c` and `continue` bool bound to the same field, `session` string.
- API key: `HARE_API_KEY`, then `OPENAI_API_KEY`; no flag.
- `Cwd` via `os.Getwd()`.
- Reject positional args: `unexpected arguments: <args>`.
- Validate: model non-empty else `model not set (use --model or HARE_MODEL)`; `context-window >= 1000` else `context-window must be at least 1000`; more than one of `Continue`, non-empty `SessionID` set → `use only one of -c and --session`. Trim trailing `/` from BaseURL.
- Tests: precedence flag > env > default; missing model; invalid context window; mutually exclusive flags; unexpected args.

#### 7.2 Wiring (`cmd/hare/main.go`)

1. `config.Parse(os.Args[1:], os.Getenv)`; error → stderr `hare: <err>`, exit 1.
2. `prompt.Build(cfg.Cwd)`.
3. Session selection:
   - `cfg.SessionID != ""`: if `os.Stat(session.PathFor(...))` fails → stderr `hare: session "<id>" not found`, exit 1; else `session.Load`.
   - `cfg.Continue`: `session.Latest`; if none → `session.Create` and `initialNotice = "no saved sessions - started a new session"`.
   - else `session.Create`.
4. `llm.New(cfg.BaseURL, cfg.APIKey, cfg.Model)`; `tools.All(cfg.Cwd)`.
5. TUI wiring: declare `var prog *tea.Program`; build `ui` helper in main with:
   - `emit(ev agent.Event)` → `prog.Send(tui.AgentEventMsg{Event: ev})`
   - `approve(ctx, name, args)` → create `reply := make(chan bool, 1)`; `prog.Send(tui.ApprovalRequestMsg{Name: name, Args: args, Reply: reply})`; `select { case ok := <-reply: return ok, nil; case <-ctx.Done(): return false, ctx.Err() }`.
6. `agent.New(agent.Config{..., Ask: cfg.Ask, Approve: approve, Emit: emit})`.
7. `m := tui.NewModel(a, cfg.Cwd, initialNotice)`; `p := tea.NewProgram(m, tea.WithAltScreen())`; `prog = p`; `m.SetProgram(p)`; `if _, err := p.Run(); err != nil { fmt.Fprintln(os.Stderr, "hare:", err); a.Close(); os.Exit(1) }`; `a.Close()`.

Exported TUI message types:
```go
type AgentEventMsg struct{ Event agent.Event }
type ApprovalRequestMsg struct {
    Name  string
    Args  string
    Reply chan bool
}
```

#### 7.3 TUI model (`internal/tui`)

```go
type state int
const (
    stateIdle state = iota
    stateRunning
    stateApproving
    statePicker
)

type pickerKind int
const (pickerSessions pickerKind = iota; pickerTree)

type pickerState struct {
    kind   pickerKind
    title  string
    labels []string
    ids    []string // session IDs or entry IDs, parallel to labels
    cursor int
}

type approvalState struct {
    name  string
    args  string
    reply chan bool
}

type Model struct {
    agent   *agent.Agent
    program *tea.Program
    cwd     string
    width, height int
    viewport viewport.Model
    editor   textarea.Model
    sessionID string
    entries  []session.Entry // active branch, in root->leaf order
    state    state
    cancel   context.CancelFunc
    liveText, liveReasoning string
    toolProgress map[string]string // toolCallID -> accumulated output (capped to last 16 KiB)
    runningToolID, runningToolName string
    compacting bool
    expanded   bool // ctrl+o: expand tool output and compaction summary
    picker     *pickerState
    approval   *approvalState
    history    []string
    histIdx    int // -1 when not browsing
    notices    []string
    tokensIn, tokensOut int
}
```

`NewModel(a *agent.Agent, cwd, initialNotice string) *Model`: `sessionID = a.SessionID()`, `entries = a.Branch()`, `history = nil`, `histIdx = -1`, `toolProgress = map[string]string{}`, `notices` = `[initialNotice]` if non-empty. Configure editor: `editor.SetHeight(3)`, `editor.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("ctrl+j"))`, `editor.Focus()`. Viewport `viewport.New(0, 0)`. `Init() tea.Cmd` returns nil. `SetProgram(p *tea.Program)` stores program.

Internal message types (unexported): `workerDoneMsg{err error}`, `noticeMsg{text string}`.

**startWorker(fn func(ctx context.Context) error)**: sets `state = stateRunning`, clears `liveText`, `liveReasoning`, `toolProgress`, `runningToolID/Name`, `compacting = false`; creates `ctx, cancel := context.WithCancel(context.Background())`, stores `cancel`; launches `go func(){ err := fn(ctx); m.program.Send(workerDoneMsg{err: err}) }()`; refresh.

**Submit** (enter in idle): `text := strings.TrimSpace(editor.Value())`; empty → ignore. Reset editor value + `CursorEnd()`, `histIdx = -1`, append `text` to `history` unless equal to last, clear `notices`. If `strings.HasPrefix(text, "/")` run command; else `startWorker(func(ctx) error { return m.agent.RunTurn(ctx, text) })`. Return `tea.Quit` from `/quit`.

**Update dispatch order**:

1. `ctrl+c`: if `m.cancel != nil` call it; return `tea.Quit`.
2. Handle `AgentEventMsg`, `ApprovalRequestMsg`, `workerDoneMsg`, `noticeMsg`, `tea.WindowSizeMsg` (set width/height, `editor.SetWidth(width)`, refresh) regardless of state (then return).
3. State-specific key handling (`msg, ok := msg.(tea.KeyMsg)`):
   - `stateApproving`: `y`/`Y` → `reply <- true`, clear approval, `state = stateRunning`; `n`/`N`/`esc` → `reply <- false`, clear, `state = stateRunning`; other keys ignored.
   - `statePicker`: `up`/`k` cursor-1 clamped at 0; `down`/`j` cursor+1 clamped at len-1; `pgup` cursor-8 clamp; `pgdown` cursor+8 clamp; `esc` close picker → `stateIdle`; `enter` → perform selection:
     - sessions: `m.agent.LoadSession(id)`; error → append notice `error: <err>`; on success `sessionID = agent.SessionID()`, `entries = agent.Branch()`, clear notices/live/progress; close picker, `stateIdle`.
     - tree: `m.agent.SetLeaf(id)`; error → notice `error: <err>`; on success `entries = agent.Branch()`; close picker, `stateIdle`.
     Other keys ignored.
   - `stateRunning`: `esc` → `cancel()`; `pgup`/`pgdown` → `viewport.Update(msg)`; `ctrl+o` → toggle `expanded`; other keys ignored.
   - `stateIdle`: `ctrl+o` toggle `expanded`; `pgup`/`pgdown` → `viewport.Update(msg)`; `enter` → submit; history: `up` when `histIdx == -1 && strings.TrimSpace(editor.Value()) == ""` → `histIdx = len(history)-1` and set value (if len>0); `up`/`down` while `histIdx >= 0` navigate (down past end → `histIdx = -1`, value `""`), set value and `CursorEnd()`; any other key → `histIdx = -1` and `editor.Update(msg)`.
4. Call `refresh()` after any state change: recompute `viewport.Width = width`, `viewport.Height = max(1, height - 1 - 1 - bottomHeight())`, render transcript into `viewport.SetContent(...)` then `viewport.GotoBottom()`. `bottomHeight()`: picker open → `1 + min(8, len(labels))`; else 3.

**AgentEventMsg handling**: `EventEntry` → append entry copy to `entries`; for assistant clear `liveText`/`liveReasoning`; for tool delete `toolProgress[ToolCallID]`, clear `runningToolID/Name`; for compaction `compacting = false`. `EventTextDelta` → `liveText += Delta`. `EventReasoningDelta` → `liveReasoning += Delta`. `EventToolStart` → `runningToolID = ToolCallID`, `runningToolName = ToolName`. `EventToolProgress` → append `Chunk` to `toolProgress[ToolCallID]`, trim map value to last 16384 bytes. `EventCompactionStart` → `compacting = true`. `EventUsage` → `tokensIn += Usage.PromptTokens`, `tokensOut += Usage.CompletionTokens`. `EventNotice` → append `Text` to notices.

**ApprovalRequestMsg**: set `approval = &approvalState{...}`, `state = stateApproving`.

**workerDoneMsg**: `state = stateIdle`, `cancel = nil`, clear `liveText`/`liveReasoning`/`toolProgress`/`runningToolID/Name`/`compacting`; if `err != nil`: `context.Canceled` → notice `aborted`, else notice `error: <err>`.

**Slash commands** (`runCommand`, first whitespace-separated token lowercased, remainder trimmed as arg):

- `/help` → append this notice verbatim:
  ```
  Commands: /help /new /resume /tree /compact /model [name] /quit
  Keys: enter send, ctrl+j newline, ctrl+o expand tools, pgup/pgdn scroll, esc abort/cancel, ctrl+c quit
  ```
- `/new` → `id, err := agent.NewSession()`; error → notice `error: <err>`; else `sessionID = id`, `entries = agent.Branch()` (empty), clear notices/live/progress.
- `/resume` → `sums, err := agent.ListSessions()`; error → notice; empty → notice `no saved sessions`; else open picker: title `Resume session  (up/down move, enter select, esc cancel)`, labels `[current] <id>  <n> entries  <preview>` (prefix only for the current session ID), ids, cursor at current session if present else 0.
- `/tree` → `all := agent.Entries()`; empty → notice `no entries to show`; else picker: title `Session tree  (up/down move, enter select, esc cancel)`, labels `* <id>  <type>  <preview>` (`* ` only on current leaf), ids, cursor at current leaf index (fallback 0). `<type>` is `user`, `assistant`, `tool`, or `compaction`; `<preview>` = `singleLine(text, 50)`: newlines → spaces, first 50 runes + `…`; text = `Content` for user/assistant/compaction(summary)/tool(prefixed `ToolName + ": "`).
- `/compact` → `startWorker` running `ok, err := agent.Compact(ctx)`; if `err == nil && !ok` send `noticeMsg{"nothing to compact"}`; return `err`.
- `/model` → empty arg: notice `model: <agent.Model()>`; else `agent.SetModel(arg)`.
- `/quit` → `tea.Quit`.
- anything else → notice `unknown command: /<word> (try /help)`.

#### 7.4 Rendering (`internal/tui/view.go`, `styles.go`)

Pure function `renderTranscript(entries, liveText, liveReasoning, runningToolID, runningToolName, toolProgress, expanded, width, notices) string`, width = terminal width; text wrap via `lipgloss.NewStyle().Width(width-2).Render(...)`.

Styles (lipgloss foreground colors): user bold + `"39"`; tool call `"36"`; error `"31"`; dim `"240"`; reasoning italic `"241"`; compaction `"245"`; header bold.

Block order, blank line between blocks:

- If no entries, no live text, no notices: `hare - minimal coding agent\nType a message and press enter. /help lists commands.` (dim).
- Entry blocks:
  - user: `› ` + wrapped content.
  - assistant: if content non-empty, wrapped content; then each tool call on its own line `⚙ <name> <args>` where `<args>` = raw args with newlines replaced by spaces, truncated to 120 runes + `…`.
  - tool: result lines from `Content` split on `\n` (drop single trailing empty). Collapsed (`!expanded`): first 3 lines; if more, append dim `… (+<n> more lines, ctrl+o to expand)`. Expanded: all lines. Each displayed line block wrapped to width-4 and every resulting line prefixed `  │ `. Style: error (prefix `error:`) red, else dim. Empty content → `  │ (empty)`.
  - compaction: `── context compacted (` + `<len(summary) runes>` + ` chars) ──` dim; if expanded, summary wrapped and prefixed each line with `  │ `.
- Live: reasoning (`liveReasoning != ""`): `✻ thinking` dim, then wrapped italic dim text; assistant (`liveText != ""`): wrapped plain text; running tool output (`runningToolName != ""` and `toolProgress[runningToolID] != ""`): split lines, keep last 8, prepend dim `… (<n> earlier lines)` if truncated, prefix each with `  │ ` dim.
- Notices: each block: starts with `error:` → red; else dim italic; wrapped.

`View()`:
- If `width < 20 || height < 8` → `terminal too small`.
- Header line: `hare  <model>  session <sessionID>  <status>` bold, truncated to width; status = `ready` (idle), `confirm?` (approving), `compacting…` (running & compacting), `running <tool>…` (running & tool name set), `working…` (running otherwise), picker title (picker).
- Middle: `viewport.View()`.
- Bottom (replaces editor area):
  - picker: title line, then window of at most 8 labels containing cursor (`start = clamp(cursor-4, 0, max(0, len-8))`); cursor line prefixed `> `, others `  `; labels truncated to width-2.
  - approving: line 1 `allow <name> <args-one-line-truncated-100>?`, line 2 `[y] allow   [n] deny   (esc = deny)`, line 3 blank.
  - idle/running: `editor.View()` (3 lines).
- Footer line: `enter send · ctrl+j newline · ctrl+o tools · esc abort · ctrl+c quit`, plus `  ↑<tokensIn> ↓<tokensOut>` when either non-zero; dim, truncated to width.

#### 7.5 TUI behavior notes

- While running, editor input is ignored (no mid-stream steering) except keys listed above.
- On `ctrl+c` during a turn, `cancel()` runs before quit; `main` calls `a.Close()` after `p.Run()` returns.
- `ApprovalRequestMsg` is only possible while `stateRunning`; approval replies are sent on a buffered(1) channel.

### 8. End-to-end tests (`e2e/e2e_test.go`)

Drives the built binary inside tmux against an in-process fake OpenAI server (`httptest.Server`). Skip tests when `exec.LookPath("tmux")` fails (`nix develop` provides tmux).

- Build: `go build -o <tmp>/hare ../cmd/hare` (test cwd is `e2e/`).
- Fake server: decodes request JSON (`stream`, `messages`, `tools`), records every request, pops the next scripted response (mutex-protected; script exhausted → HTTP 500). Scripted response: `{Text string; ToolCall *struct{Name, Args string}}`. Stream requests emit SSE `data: {...}` chunks: text split into 2 deltas, or tool call split across 2 argument fragments with `id:"call_1"`, `finish_reason`, `usage:{prompt_tokens:10,completion_tokens:5}`, then `data: [DONE]`. Non-stream requests return `{"choices":[{"message":{"role":"assistant","content":<Text>}}]}`.
- tmux helpers: `new-session -d -s <unique> -x 160 -y 40 -c <workspace> "env HARE_MODEL=test HARE_BASE_URL=<url> HARE_API_KEY=test HARE_DATA_DIR=<dataDir> <bin> [args]"`; send with `send-keys -t <s> -l <text>` then `send-keys -t <s> Enter`; capture with `capture-pane -p -t <s>`; poll every 100 ms up to 15 s; `t.Cleanup`: `kill-session -t <s>`.

Tests:

1. `TestTUIWriteFlow`: workspace = `t.TempDir()`; script = [tool call `write` args `{"path":"hello.txt","content":"hi\n"}`, text `Done: created hello.txt`]. Wait pane contains `ready`; type `create hello.txt` + Enter; wait pane contains `Done: created hello.txt`. Assert `<workspace>/hello.txt` == `"hi\n"`. Load the single `*.jsonl` under `<dataDir>/sessions/`; assert header line plus entries: types `[user assistant tool assistant]`, IDs `e1..e4`, parentIds `["", e1, e2, e3]`, tool content `wrote 3 bytes to <abs path>`, second fake request has a `role:"tool"` message with that content and assistant `tool_calls`.
2. `TestTUIAskDeny`: start binary with `--ask`; script = [tool call `bash` args `{"command":"touch nope.txt"}`, text `Denied.`]. Type `run it`; wait pane contains `allow bash`; send key `n`; wait pane contains `Denied.`. Assert `nope.txt` absent; session tool entry content == `error: denied by user`.
3. `TestTUICompactAndTreePicker`: script = [text `First answer.`, non-stream summary text `SUMMARY TEXT`]. Send `hello`; wait `First answer.`. Send `/compact`; wait pane contains `context compacted`; session file last entry has `type:"compaction"` and `summary:"SUMMARY TEXT"`. Send `/tree`; wait pane contains `Session tree` and an item containing `e1` and `user`; send Escape key (`send-keys -t <s> Escape`); assert `Session tree` disappears from the pane.

## Critical files & anchors

- `internal/session/session.go` — tree invariants (`Append` assigns ID/parent from leaf; `Branch` walks parents; truncation tolerance in `Load`).
- `internal/llm/client.go` — SSE parsing + streamed tool-call assembly; wire message shapes.
- `internal/agent/agent.go` — turn loop ordering, abort → synthetic `error: aborted` tool entries, `contextMessages` dangling-call repair.
- `internal/agent/compact.go` — token estimate, summarizer prompts, compaction entry semantics.
- `internal/tui/model.go` — state machine, key routing, single-worker concurrency rule.

## Verification

From `/home/int16/code/hare`:

```bash
git add -A                      # flake visibility in git repo (stages only, no commit)
nix develop -c gofmt -l .       # expect no output
nix develop -c go vet ./...     # expect no output
nix develop -c go test ./...    # all package tests + e2e pass
nix develop -c go test ./e2e -v # PASS TestTUIWriteFlow, TestTUIAskDeny, TestTUICompactAndTreePicker
```

Prerequisites: `git add -A` before any `nix develop` invocation after adding files. If `nix develop` reports no `flake.nix`, use `nix develop path:$PWD -c <cmd>`.

Behavior checks that must pass (unit + e2e):
- Tool loop writes a file, feeds the tool result back to the model, and persists `[user, assistant(toolCalls), tool, assistant]` with chained parentIds (`TestTUIWriteFlow`).
- `--ask` denial produces tool result `error: denied by user` and no side effect (`TestTUIAskDeny`).
- `/compact` appends a compaction entry whose summary replaces earlier messages in subsequent requests; `/tree` opens and closes its picker (`TestTUICompactAndTreePicker`; agent compaction tests assert request messages).
- Abort during stream leaves no partial assistant entry; abort during multi-tool execution appends `error: aborted` tool entries for every outstanding call (agent tests).
- Read/write/edit/bash error strings, truncation trailers, timeouts match `internal/tools` specs.

## Assumptions & contingencies

- Target endpoints implement OpenAI Chat Completions streaming with `delta.tool_calls` and accept `stream_options: {"include_usage": true}` (OpenAI, DeepSeek, vLLM, llama.cpp, Ollama do). No provider-specific branches or retries; if a provider rejects `stream_options`, drop that field so usage is simply absent.
- Nix input `github:NixOS/nixpkgs/nixos-unstable` is reachable and currently provides Go 1.27.4. If fetching GitHub fails, change the input to `flake:nixpkgs`. If `nix develop` does not see new files in the git repo, run `git add -A` (or `nix develop path:$PWD`).
- Pinned module versions were verified on `proxy.golang.org`. If `go mod tidy` resolves different versions because of transitive constraints, accept the resolved versions; functionality relies only on the go-doc APIs listed in step 1.
- `--ask` gates `write`, `edit`, `bash`; `read` never prompts. Default (no `--ask`) executes all tools without prompting.
