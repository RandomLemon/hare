package e2e

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

type scriptedToolCall struct {
	Name string
	Args string
}

type e2eResponse struct {
	Text     string
	ToolCall *scriptedToolCall
}

type wireToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type wireMsg struct {
	Role       string         `json:"role"`
	Content    string         `json:"content"`
	ToolCallID string         `json:"tool_call_id"`
	ToolCalls  []wireToolCall `json:"tool_calls"`
}

type fakeRequest struct {
	Model         string            `json:"model"`
	Stream        bool              `json:"stream"`
	Messages      []wireMsg         `json:"messages"`
	Tools         []json.RawMessage `json:"tools"`
	Authorization string
}

type fakeServer struct {
	t        *testing.T
	mu       sync.Mutex
	requests []fakeRequest
	script   []e2eResponse
	srv      *httptest.Server
}

func newFakeServer(t *testing.T, script ...e2eResponse) *fakeServer {
	t.Helper()
	f := &fakeServer{t: t, script: script}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeServer) handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read body", http.StatusInternalServerError)
		return
	}
	var req fakeRequest
	if err := json.Unmarshal(body, &req); err != nil {
		f.t.Errorf("decode request: %v", err)
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	req.Authorization = r.Header.Get("Authorization")
	f.mu.Lock()
	idx := len(f.requests)
	f.requests = append(f.requests, req)
	var resp e2eResponse
	ok := idx < len(f.script)
	if ok {
		resp = f.script[idx]
	}
	f.mu.Unlock()
	if !ok {
		http.Error(w, "script exhausted", http.StatusInternalServerError)
		return
	}
	if !req.Stream {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"message": map[string]any{"role": "assistant", "content": resp.Text},
			}},
		})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	flusher, _ := w.(http.Flusher)
	writeChunk := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			f.t.Errorf("marshal chunk: %v", err)
			return
		}
		_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
		if flusher != nil {
			flusher.Flush()
		}
	}
	delta := func(d map[string]any) map[string]any {
		return map[string]any{"choices": []any{map[string]any{"delta": d}}}
	}
	if resp.ToolCall != nil {
		args := []rune(resp.ToolCall.Args)
		mid := len(args) / 2
		if mid == 0 {
			mid = len(args)
		}
		first, second := string(args[:mid]), string(args[mid:])
		writeChunk(delta(map[string]any{"tool_calls": []any{map[string]any{
			"index": 0, "id": "call_1", "type": "function",
			"function": map[string]any{"name": resp.ToolCall.Name, "arguments": first},
		}}}))
		if second != "" {
			writeChunk(delta(map[string]any{"tool_calls": []any{map[string]any{
				"index":    0,
				"function": map[string]any{"arguments": second},
			}}}))
		}
		writeChunk(map[string]any{
			"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "tool_calls"}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5},
		})
	} else {
		runes := []rune(resp.Text)
		mid := len(runes) / 2
		if mid == 0 && len(runes) > 0 {
			mid = 1
		}
		first, second := string(runes[:mid]), string(runes[mid:])
		if first != "" {
			writeChunk(delta(map[string]any{"content": first}))
		}
		if second != "" {
			writeChunk(delta(map[string]any{"content": second}))
		}
		writeChunk(map[string]any{
			"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5},
		})
	}
	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

func (f *fakeServer) snapshot() []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakeRequest, len(f.requests))
	copy(out, f.requests)
	return out
}

func buildBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "hare")
	cmd := exec.Command("go", "build", "-o", bin, "../cmd/hare")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func tmuxRun(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("tmux", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("tmux %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func startTUIEnv(t *testing.T, bin, workspace, dataDir string, env map[string]string, extraArgs ...string) string {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not found")
	}
	merged := make(map[string]string, len(env)+2)
	for k, v := range env {
		merged[k] = v
	}
	if _, ok := merged["HARE_CONFIG_DIR"]; !ok {
		merged["HARE_CONFIG_DIR"] = t.TempDir()
	}
	if _, ok := merged["HARE_DATA_DIR"]; !ok {
		merged["HARE_DATA_DIR"] = dataDir
	}
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys)+1)
	for _, k := range keys {
		parts = append(parts, k+"="+shellQuote(merged[k]))
	}
	cmdParts := []string{shellQuote(bin)}
	for _, a := range extraArgs {
		cmdParts = append(cmdParts, shellQuote(a))
	}
	parts = append(parts, strings.Join(cmdParts, " "))
	cmdLine := "env " + strings.Join(parts, " ")
	name := fmt.Sprintf("hare-e2e-%d-%d", os.Getpid(), time.Now().UnixNano())
	tmuxRun(t, "new-session", "-d", "-s", name, "-x", "160", "-y", "40", "-c", workspace, cmdLine)
	t.Cleanup(func() {
		_ = exec.Command("tmux", "kill-session", "-t", name).Run()
	})
	return name
}

func startTUI(t *testing.T, bin, workspace, dataDir string, server *fakeServer, extraArgs ...string) string {
	t.Helper()
	return startTUIEnv(t, bin, workspace, dataDir, map[string]string{
		"HARE_MODEL":    "test",
		"HARE_BASE_URL": server.srv.URL,
		"HARE_API_KEY":  "test",
		"HARE_DATA_DIR": dataDir,
	}, extraArgs...)
}

func capturePane(name string) string {
	out, err := exec.Command("tmux", "capture-pane", "-p", "-t", name).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func waitForPane(t *testing.T, name, substr string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for {
		last = capturePane(name)
		if strings.Contains(last, substr) {
			return last
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q in pane:\n%s", substr, last)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func waitForPaneGone(t *testing.T, name, substr string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for {
		last = capturePane(name)
		if !strings.Contains(last, substr) {
			return last
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q to disappear from pane:\n%s", substr, last)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func sendText(t *testing.T, name, text string) {
	t.Helper()
	tmuxRun(t, "send-keys", "-t", name, "-l", text)
	tmuxRun(t, "send-keys", "-t", name, "Enter")
}

func sendLiteral(t *testing.T, name, text string) {
	t.Helper()
	tmuxRun(t, "send-keys", "-t", name, "-l", text)
}

func sendKey(t *testing.T, name, key string) {
	t.Helper()
	tmuxRun(t, "send-keys", "-t", name, key)
}

type sessionHeader struct {
	Type      string `json:"type"`
	Version   int    `json:"version"`
	ID        string `json:"id"`
	Cwd       string `json:"cwd"`
	CreatedAt string `json:"createdAt"`
}

type sessionEntry struct {
	ID        string `json:"id"`
	ParentID  string `json:"parentId"`
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Content   string `json:"content"`
	ToolCalls []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Args string `json:"args"`
	} `json:"toolCalls"`
	ToolCallID string `json:"toolCallId"`
	ToolName   string `json:"toolName"`
	Summary    string `json:"summary"`
}

func findSessionFile(t *testing.T, dataDir string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dataDir, "sessions", "*", "*.jsonl"))
	if err != nil {
		t.Fatalf("glob sessions: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("expected 1 session file, got %d: %v", len(matches), matches)
	}
	return matches[0]
}

func readSessionFile(t *testing.T, path string) (sessionHeader, []sessionEntry) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read session file: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) == 0 || lines[0] == "" {
		t.Fatal("empty session file")
	}
	var header sessionHeader
	if err := json.Unmarshal([]byte(lines[0]), &header); err != nil {
		t.Fatalf("decode header: %v", err)
	}
	var entries []sessionEntry
	for i, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var e sessionEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("decode entry line %d: %v", i+2, err)
		}
		entries = append(entries, e)
	}
	return header, entries
}

func TestTUIWriteFlow(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not found")
	}
	bin := buildBinary(t)
	workspace := t.TempDir()
	dataDir := t.TempDir()
	server := newFakeServer(t,
		e2eResponse{ToolCall: &scriptedToolCall{Name: "write", Args: `{"path":"hello.txt","content":"hi\n"}`}},
		e2eResponse{Text: "Done: created hello.txt"},
	)
	name := startTUI(t, bin, workspace, dataDir, server)
	waitForPane(t, name, "ready", 15*time.Second)

	sendText(t, name, "create hello.txt")
	waitForPane(t, name, "Done: created hello.txt", 15*time.Second)

	data, err := os.ReadFile(filepath.Join(workspace, "hello.txt"))
	if err != nil || string(data) != "hi\n" {
		t.Fatalf("hello.txt = %q, %v; want %q", data, err, "hi\n")
	}

	path := findSessionFile(t, dataDir)
	header, entries := readSessionFile(t, path)
	if header.Type != "header" || header.Version != 1 || header.ID == "" || header.Cwd == "" {
		t.Fatalf("header = %+v", header)
	}
	if filepath.Base(path) != header.ID+".jsonl" {
		t.Errorf("session filename = %q, header ID = %q", filepath.Base(path), header.ID)
	}
	wantTypes := []string{"user", "assistant", "tool", "assistant"}
	if len(entries) != len(wantTypes) {
		t.Fatalf("entries = %d, want %d: %+v", len(entries), len(wantTypes), entries)
	}
	for i, want := range wantTypes {
		if entries[i].Type != want {
			t.Errorf("entries[%d].Type = %q, want %q", i, entries[i].Type, want)
		}
	}
	for i, want := range []string{"e1", "e2", "e3", "e4"} {
		if entries[i].ID != want {
			t.Errorf("entries[%d].ID = %q, want %q", i, entries[i].ID, want)
		}
	}
	for i, want := range []string{"", "e1", "e2", "e3"} {
		if entries[i].ParentID != want {
			t.Errorf("entries[%d].ParentID = %q, want %q", i, entries[i].ParentID, want)
		}
	}
	if entries[0].Content != "create hello.txt" {
		t.Errorf("user content = %q", entries[0].Content)
	}
	wantToolContent := fmt.Sprintf("wrote 3 bytes to %s", filepath.Join(header.Cwd, "hello.txt"))
	if entries[2].Content != wantToolContent {
		t.Errorf("tool content = %q, want %q", entries[2].Content, wantToolContent)
	}
	if entries[3].Content != "Done: created hello.txt" {
		t.Errorf("final assistant content = %q", entries[3].Content)
	}
	if len(entries[1].ToolCalls) != 1 || entries[1].ToolCalls[0].ID != "call_1" ||
		entries[1].ToolCalls[0].Name != "write" || entries[1].ToolCalls[0].Args != `{"path":"hello.txt","content":"hi\n"}` {
		t.Errorf("assistant tool calls = %+v", entries[1].ToolCalls)
	}

	reqs := server.snapshot()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	var assistantWithCalls, toolMsg bool
	for _, m := range reqs[1].Messages {
		if m.Role == "assistant" && len(m.ToolCalls) > 0 &&
			m.ToolCalls[0].ID == "call_1" && m.ToolCalls[0].Function.Name == "write" {
			assistantWithCalls = true
		}
		if m.Role == "tool" && m.ToolCallID == "call_1" && m.Content == wantToolContent {
			toolMsg = true
		}
	}
	if !assistantWithCalls || !toolMsg {
		t.Fatalf("second request missing tool protocol messages: assistant=%v tool=%v messages=%+v", assistantWithCalls, toolMsg, reqs[1].Messages)
	}
}

func TestTUIAskDeny(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not found")
	}
	bin := buildBinary(t)
	workspace := t.TempDir()
	dataDir := t.TempDir()
	server := newFakeServer(t,
		e2eResponse{ToolCall: &scriptedToolCall{Name: "bash", Args: `{"command":"touch nope.txt"}`}},
		e2eResponse{Text: "Denied."},
	)
	name := startTUI(t, bin, workspace, dataDir, server, "--ask")
	waitForPane(t, name, "ready", 15*time.Second)

	sendText(t, name, "run it")
	waitForPane(t, name, "allow bash", 15*time.Second)
	sendLiteral(t, name, "n")
	waitForPane(t, name, "Denied.", 15*time.Second)

	if _, err := os.Stat(filepath.Join(workspace, "nope.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("nope.txt should not exist: %v", err)
	}
	path := findSessionFile(t, dataDir)
	_, entries := readSessionFile(t, path)
	if len(entries) != 4 {
		t.Fatalf("entries = %d, want 4: %+v", len(entries), entries)
	}
	if entries[2].Type != "tool" || entries[2].Content != "error: denied by user" {
		t.Fatalf("tool entry = %+v", entries[2])
	}
}

func TestTUICompactAndTreePicker(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not found")
	}
	bin := buildBinary(t)
	workspace := t.TempDir()
	dataDir := t.TempDir()
	server := newFakeServer(t,
		e2eResponse{Text: "First answer."},
		e2eResponse{Text: "SUMMARY TEXT"},
	)
	name := startTUI(t, bin, workspace, dataDir, server)
	waitForPane(t, name, "ready", 15*time.Second)

	sendText(t, name, "hello")
	waitForPane(t, name, "First answer.", 15*time.Second)

	sendText(t, name, "/compact")
	waitForPane(t, name, "context compacted", 15*time.Second)
	path := findSessionFile(t, dataDir)
	_, entries := readSessionFile(t, path)
	if len(entries) == 0 {
		t.Fatal("no entries in session")
	}
	last := entries[len(entries)-1]
	if last.Type != "compaction" || last.Summary != "SUMMARY TEXT" {
		t.Fatalf("last entry = %+v, want compaction with summary", last)
	}

	sendText(t, name, "/tree")
	deadline := time.Now().Add(15 * time.Second)
	var pane string
	for {
		pane = capturePane(name)
		if strings.Contains(pane, "Session tree") && paneHasLine(pane, "e1", "user") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for tree picker:\n%s", pane)
		}
		time.Sleep(100 * time.Millisecond)
	}

	sendKey(t, name, "Escape")
	waitForPaneGone(t, name, "Session tree", 15*time.Second)
}

func paneHasLine(pane string, substrings ...string) bool {
	for _, line := range strings.Split(pane, "\n") {
		ok := true
		for _, s := range substrings {
			if !strings.Contains(line, s) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func TestTUIProviderSwitch(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not found")
	}
	bin := buildBinary(t)
	workspace := t.TempDir()
	dataDir := t.TempDir()
	configDir := t.TempDir()
	server := newFakeServer(t,
		e2eResponse{Text: "alpha reply"},
		e2eResponse{Text: "beta reply"},
	)
	providersDir := filepath.Join(configDir, "providers")
	if err := os.MkdirAll(providersDir, 0o755); err != nil {
		t.Fatalf("mkdir providers: %v", err)
	}
	writeProvider := func(name, content string) {
		if err := os.WriteFile(filepath.Join(providersDir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	writeProvider("alpha.yaml", fmt.Sprintf("baseUrl: %s\napiKey: alpha-key\nmodel: alpha-model\ncontextWindow: 128000\n", server.srv.URL))
	writeProvider("beta.yaml", fmt.Sprintf("baseUrl: %s\napiKey: beta-key\nmodel: beta-model\ncontextWindow: 128000\n", server.srv.URL))
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte("provider: alpha\n"), 0o644); err != nil {
		t.Fatalf("write config.yaml: %v", err)
	}
	env := map[string]string{
		"HARE_CONFIG_DIR": configDir,
		"HARE_DATA_DIR":   dataDir,
		"HARE_MODEL":      "",
		"HARE_BASE_URL":   "",
		"HARE_API_KEY":    "",
		"HARE_PROVIDER":   "",
		"OPENAI_API_KEY":  "",
		"OPENAI_BASE_URL": "",
	}
	name := startTUIEnv(t, bin, workspace, dataDir, env)

	waitForPane(t, name, "alpha/alpha-model", 15*time.Second)
	waitForPane(t, name, "ready", 15*time.Second)
	sendText(t, name, "hi")
	waitForPane(t, name, "alpha reply", 15*time.Second)
	sendText(t, name, "/provider")
	waitForPane(t, name, "provider: alpha (available: alpha, beta)", 15*time.Second)
	sendText(t, name, "/provider beta")
	waitForPane(t, name, "beta/beta-model", 15*time.Second)
	sendText(t, name, "again")
	waitForPane(t, name, "beta reply", 15*time.Second)
	sendText(t, name, "/provider nope")
	waitForPane(t, name, `provider "nope" not found (available: alpha, beta)`, 15*time.Second)

	reqs := server.snapshot()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if reqs[0].Model != "alpha-model" || reqs[0].Authorization != "Bearer alpha-key" {
		t.Errorf("request[0] model = %q, Authorization = %q; want alpha-model, Bearer alpha-key", reqs[0].Model, reqs[0].Authorization)
	}
	if reqs[1].Model != "beta-model" || reqs[1].Authorization != "Bearer beta-key" {
		t.Errorf("request[1] model = %q, Authorization = %q; want beta-model, Bearer beta-key", reqs[1].Model, reqs[1].Authorization)
	}
}
