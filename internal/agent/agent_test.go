package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RandomLemon/hare/internal/config"
	"github.com/RandomLemon/hare/internal/llm"
	"github.com/RandomLemon/hare/internal/session"
	"github.com/RandomLemon/hare/internal/tools"
)

type scriptToolCall struct {
	ID   string
	Name string
	Args string
}

type scriptResp struct {
	Text            string
	ToolCalls       []scriptToolCall
	Fail            bool
	BlockAfterDelta bool
}

type wireToolCallRecord struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type wireMessageRecord struct {
	Role       string               `json:"role"`
	Content    string               `json:"content"`
	ToolCallID string               `json:"tool_call_id"`
	ToolCalls  []wireToolCallRecord `json:"tool_calls"`
}

type recordedRequest struct {
	Model         string              `json:"model"`
	Stream        bool                `json:"stream"`
	Messages      []wireMessageRecord `json:"messages"`
	Tools         []json.RawMessage   `json:"tools"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options"`
}

type scriptedServer struct {
	t        *testing.T
	mu       sync.Mutex
	requests []recordedRequest
	script   []scriptResp
	srv      *httptest.Server
}

func newScriptedServer(t *testing.T, script ...scriptResp) *scriptedServer {
	t.Helper()
	s := &scriptedServer{t: t, script: script}
	s.srv = httptest.NewServer(s)
	t.Cleanup(s.srv.Close)
	return s
}

func splitPair(s string) (string, string) {
	r := []rune(s)
	if len(r) < 2 {
		return s, ""
	}
	mid := len(r) / 2
	return string(r[:mid]), string(r[mid:])
}

func (s *scriptedServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read body", http.StatusInternalServerError)
		return
	}
	var req recordedRequest
	if err := json.Unmarshal(body, &req); err != nil {
		s.t.Errorf("decode request: %v", err)
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	idx := len(s.requests)
	s.requests = append(s.requests, req)
	var resp scriptResp
	ok := idx < len(s.script)
	if ok {
		resp = s.script[idx]
	}
	s.mu.Unlock()
	if !ok {
		http.Error(w, "script exhausted", http.StatusInternalServerError)
		return
	}
	if resp.Fail {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, "scripted failure")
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
			s.t.Errorf("marshal chunk: %v", err)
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

	if resp.BlockAfterDelta && resp.Text != "" {
		first, _ := splitPair(resp.Text)
		writeChunk(delta(map[string]any{"content": first}))
		<-r.Context().Done()
		return
	}
	if resp.Text != "" {
		first, second := splitPair(resp.Text)
		writeChunk(delta(map[string]any{"content": first}))
		if second != "" {
			writeChunk(delta(map[string]any{"content": second}))
		}
	}
	for i, tc := range resp.ToolCalls {
		firstArgs, secondArgs := splitPair(tc.Args)
		first := map[string]any{
			"index":    i,
			"type":     "function",
			"function": map[string]any{"name": tc.Name, "arguments": firstArgs},
		}
		if tc.ID != "" {
			first["id"] = tc.ID
		}
		writeChunk(delta(map[string]any{"tool_calls": []any{first}}))
		if secondArgs != "" {
			second := map[string]any{
				"index":    i,
				"function": map[string]any{"arguments": secondArgs},
			}
			writeChunk(delta(map[string]any{"tool_calls": []any{second}}))
		}
	}
	finish := "stop"
	if len(resp.ToolCalls) > 0 {
		finish = "tool_calls"
	}
	writeChunk(map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": finish}},
		"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5},
	})
	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	if flusher != nil {
		flusher.Flush()
	}
}

func (s *scriptedServer) snapshot() []recordedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]recordedRequest, len(s.requests))
	copy(out, s.requests)
	return out
}

type testEnv struct {
	workspace string
	dataDir   string
	session   *session.Session
	server    *scriptedServer
}

func newEnv(t *testing.T, script ...scriptResp) *testEnv {
	t.Helper()
	ws := t.TempDir()
	dd := t.TempDir()
	s, err := session.Create(dd, ws)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return &testEnv{
		workspace: ws,
		dataDir:   dd,
		session:   s,
		server:    newScriptedServer(t, script...),
	}
}

func (e *testEnv) newAgent(t *testing.T, ctxWindow int, mutate func(*Config)) *Agent {
	t.Helper()
	cfg := Config{
		Client:        llm.New(e.server.srv.URL, "", "test-model"),
		Session:       e.session,
		DataDir:       e.dataDir,
		Cwd:           e.workspace,
		SystemPrompt:  "You are a test agent.",
		Tools:         tools.All(e.workspace),
		ContextWindow: ctxWindow,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	return New(cfg)
}

func assertEntryTypes(t *testing.T, entries []session.Entry, want ...session.EntryType) {
	t.Helper()
	if len(entries) != len(want) {
		t.Fatalf("got %d entries, want %d: %+v", len(entries), len(want), entries)
	}
	for i := range want {
		if entries[i].Type != want[i] {
			t.Fatalf("entry %d type = %q, want %q", i, entries[i].Type, want[i])
		}
	}
}

func TestRunTurnToolLoop(t *testing.T) {
	e := newEnv(t,
		scriptResp{ToolCalls: []scriptToolCall{{ID: "call_1", Name: "bash", Args: `{"command":"printf hi"}`}}},
		scriptResp{Text: "all done"},
	)
	var events []Event
	a := e.newAgent(t, 128000, func(cfg *Config) {
		cfg.Emit = func(ev Event) { events = append(events, ev) }
	})

	if err := a.RunTurn(context.Background(), "run printf"); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	branch := a.Branch()
	assertEntryTypes(t, branch, session.EntryUser, session.EntryAssistant, session.EntryTool, session.EntryAssistant)
	for i, wantID := range []string{"e1", "e2", "e3", "e4"} {
		if branch[i].ID != wantID {
			t.Errorf("branch[%d].ID = %q, want %q", i, branch[i].ID, wantID)
		}
	}
	wantParents := []string{"", "e1", "e2", "e3"}
	for i, want := range wantParents {
		if branch[i].ParentID != want {
			t.Errorf("branch[%d].ParentID = %q, want %q", i, branch[i].ParentID, want)
		}
	}
	if branch[0].Content != "run printf" {
		t.Errorf("user content = %q", branch[0].Content)
	}
	if len(branch[1].ToolCalls) != 1 || branch[1].ToolCalls[0] != (session.ToolCall{ID: "call_1", Name: "bash", Args: `{"command":"printf hi"}`}) {
		t.Errorf("assistant tool calls = %+v", branch[1].ToolCalls)
	}
	if branch[2].ToolCallID != "call_1" || branch[2].ToolName != "bash" || branch[2].Content != "hi\n[exit code: 0]" {
		t.Errorf("tool entry = %+v", branch[2])
	}
	if branch[3].Content != "all done" {
		t.Errorf("final assistant = %q", branch[3].Content)
	}

	reqs := e.server.snapshot()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	req2 := reqs[1]
	var assistantFound, toolFound bool
	for _, m := range req2.Messages {
		if m.Role == "assistant" && len(m.ToolCalls) == 1 &&
			m.ToolCalls[0].ID == "call_1" &&
			m.ToolCalls[0].Function.Name == "bash" &&
			m.ToolCalls[0].Function.Arguments == `{"command":"printf hi"}` {
			assistantFound = true
		}
		if m.Role == "tool" && m.ToolCallID == "call_1" && m.Content == "hi\n[exit code: 0]" {
			toolFound = true
		}
	}
	if !assistantFound || !toolFound {
		t.Fatalf("second request missing tool protocol messages: assistant=%v tool=%v messages=%+v", assistantFound, toolFound, req2.Messages)
	}

	var entryEvents int
	var toolStarts int
	var text string
	for _, ev := range events {
		switch ev.Type {
		case EventEntry:
			entryEvents++
			if ev.Entry == nil {
				t.Fatal("EventEntry with nil Entry")
			}
		case EventToolStart:
			toolStarts++
			if ev.ToolCallID != "call_1" || ev.ToolName != "bash" || ev.ToolArgs != `{"command":"printf hi"}` {
				t.Errorf("EventToolStart = %+v", ev)
			}
		case EventTextDelta:
			text += ev.Delta
		}
	}
	if entryEvents != 4 || toolStarts != 1 || text != "all done" {
		t.Fatalf("events entry=%d toolStarts=%d text=%q", entryEvents, toolStarts, text)
	}

	reloaded, err := session.Load(e.session.Path())
	if err != nil {
		t.Fatalf("reload session: %v", err)
	}
	defer reloaded.Close()
	rb := reloaded.Branch()
	assertEntryTypes(t, rb, session.EntryUser, session.EntryAssistant, session.EntryTool, session.EntryAssistant)
	if rb[2].Content != "hi\n[exit code: 0]" || rb[3].Content != "all done" {
		t.Fatalf("reloaded branch mismatch: %+v", rb)
	}
}

func TestUnknownToolContinues(t *testing.T) {
	e := newEnv(t,
		scriptResp{ToolCalls: []scriptToolCall{{ID: "call_x", Name: "nope", Args: `{}`}}},
		scriptResp{Text: "done after unknown"},
	)
	var events []Event
	a := e.newAgent(t, 128000, func(cfg *Config) {
		cfg.Emit = func(ev Event) { events = append(events, ev) }
	})
	if err := a.RunTurn(context.Background(), "try nope"); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	branch := a.Branch()
	assertEntryTypes(t, branch, session.EntryUser, session.EntryAssistant, session.EntryTool, session.EntryAssistant)
	if branch[2].Content != `error: unknown tool "nope"` || branch[2].ToolCallID != "call_x" || branch[2].ToolName != "nope" {
		t.Fatalf("tool entry = %+v", branch[2])
	}
	if branch[3].Content != "done after unknown" {
		t.Fatalf("final assistant = %q", branch[3].Content)
	}
	reqs := e.server.snapshot()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	var toolResultSeen bool
	for _, m := range reqs[1].Messages {
		if m.Role == "tool" && m.ToolCallID == "call_x" && m.Content == `error: unknown tool "nope"` {
			toolResultSeen = true
		}
	}
	if !toolResultSeen {
		t.Fatalf("second request missing unknown-tool result: %+v", reqs[1].Messages)
	}
	for _, ev := range events {
		if ev.Type == EventToolStart && ev.ToolName == "nope" {
			t.Fatalf("unknown tool should not emit EventToolStart: %+v", ev)
		}
	}
}

func TestAskApproval(t *testing.T) {
	e := newEnv(t,
		scriptResp{ToolCalls: []scriptToolCall{{ID: "call_w", Name: "write", Args: `{"path":"x.txt","content":"secret"}`}}},
		scriptResp{Text: "denied done"},
		scriptResp{ToolCalls: []scriptToolCall{{ID: "call_r", Name: "read", Args: `{"path":"readme.txt"}`}}},
		scriptResp{Text: "read done"},
	)
	if err := os.WriteFile(filepath.Join(e.workspace, "readme.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatalf("write readme: %v", err)
	}
	type approvalCall struct{ name, args string }
	var approvals []approvalCall
	var toolStarts []string
	a := e.newAgent(t, 128000, func(cfg *Config) {
		cfg.Ask = true
		cfg.Approve = func(ctx context.Context, name, args string) (bool, error) {
			approvals = append(approvals, approvalCall{name: name, args: args})
			return false, nil
		}
		cfg.Emit = func(ev Event) {
			if ev.Type == EventToolStart {
				toolStarts = append(toolStarts, ev.ToolName)
			}
		}
	})

	if err := a.RunTurn(context.Background(), "write file"); err != nil {
		t.Fatalf("first RunTurn: %v", err)
	}
	if len(approvals) != 1 || approvals[0].name != "write" || approvals[0].args != `{"path":"x.txt","content":"secret"}` {
		t.Fatalf("approvals = %+v", approvals)
	}
	if _, err := os.Stat(filepath.Join(e.workspace, "x.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("denied write created file: %v", err)
	}
	branch := a.Branch()
	if branch[2].Content != "error: denied by user" {
		t.Fatalf("denied tool content = %q", branch[2].Content)
	}
	for _, name := range toolStarts {
		if name == "write" {
			t.Fatalf("denied tool emitted EventToolStart")
		}
	}

	if err := a.RunTurn(context.Background(), "read file"); err != nil {
		t.Fatalf("second RunTurn: %v", err)
	}
	if len(approvals) != 1 {
		t.Fatalf("read triggered approval: %+v", approvals)
	}
	branch = a.Branch()
	if branch[len(branch)-2].Content != "     1\thello\n" {
		t.Fatalf("read result = %q", branch[len(branch)-2].Content)
	}
	if branch[len(branch)-1].Content != "read done" {
		t.Fatalf("final text = %q", branch[len(branch)-1].Content)
	}
}

func TestContextMessagesDanglingRepair(t *testing.T) {
	ws := t.TempDir()
	dd := t.TempDir()
	s, err := session.Create(dd, ws)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	appendRaw := func(e session.Entry) {
		t.Helper()
		if _, err := s.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	appendRaw(session.Entry{Type: session.EntryUser, Content: "hi"})
	appendRaw(session.Entry{Type: session.EntryAssistant, ToolCalls: []session.ToolCall{
		{ID: "c1", Name: "read", Args: `{"path":"a"}`},
		{ID: "c2", Name: "bash", Args: `{"command":"true"}`},
	}})
	appendRaw(session.Entry{Type: session.EntryTool, ToolCallID: "c1", ToolName: "read", Content: "result1"})

	a := New(Config{
		Client:        llm.New("http://127.0.0.1:1", "", "m"),
		Session:       s,
		DataDir:       dd,
		Cwd:           ws,
		SystemPrompt:  "sys",
		ContextWindow: 128000,
	})
	msgs := a.contextMessages()
	wantRoles := []string{"system", "user", "assistant", "tool", "tool"}
	if len(msgs) != len(wantRoles) {
		t.Fatalf("messages = %d, want %d: %+v", len(msgs), len(wantRoles), msgs)
	}
	for i, want := range wantRoles {
		if msgs[i].Role != want {
			t.Errorf("msgs[%d].Role = %q, want %q", i, msgs[i].Role, want)
		}
	}
	if msgs[3].ToolCallID != "c1" || msgs[3].Content != "result1" {
		t.Errorf("tool c1 = %+v", msgs[3])
	}
	if msgs[4].ToolCallID != "c2" || msgs[4].Content != "error: interrupted" {
		t.Errorf("synthetic tool c2 = %+v", msgs[4])
	}

	// A following user message must also trigger repair before it.
	appendRaw(session.Entry{Type: session.EntryUser, Content: "next"})
	msgs = a.contextMessages()
	if len(msgs) != 6 {
		t.Fatalf("messages with following user = %d, want 6: %+v", len(msgs), msgs)
	}
	if msgs[4].Role != "tool" || msgs[4].ToolCallID != "c2" || msgs[4].Content != "error: interrupted" {
		t.Errorf("synthetic before user = %+v", msgs[4])
	}
	if msgs[5].Role != "user" || msgs[5].Content != "next" {
		t.Errorf("following user = %+v", msgs[5])
	}
}

func TestAutoCompaction(t *testing.T) {
	e := newEnv(t,
		scriptResp{Text: "SUMMARY"},
		scriptResp{Text: "all done"},
	)
	var events []Event
	a := e.newAgent(t, 60, func(cfg *Config) {
		cfg.SystemPrompt = "You are a test agent."
		cfg.Emit = func(ev Event) { events = append(events, ev) }
	})
	if err := a.RunTurn(context.Background(), "hello"); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	branch := a.Branch()
	assertEntryTypes(t, branch, session.EntryUser, session.EntryCompaction, session.EntryAssistant)
	if branch[0].Content != "hello" || branch[1].Summary != "SUMMARY" || branch[2].Content != "all done" {
		t.Fatalf("branch = %+v", branch)
	}

	reqs := e.server.snapshot()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if reqs[0].Stream {
		t.Fatal("first request should be non-stream summary request")
	}
	if reqs[0].Messages[0].Role != "system" || reqs[0].Messages[0].Content != compactSystemPrompt {
		t.Errorf("summary system prompt = %+v", reqs[0].Messages[0])
	}
	if got := reqs[0].Messages[len(reqs[0].Messages)-1]; got.Role != "user" || got.Content != compactUserPrompt {
		t.Errorf("summary request tail = %+v", got)
	}
	var summarySawUser bool
	for _, m := range reqs[0].Messages {
		if m.Role == "user" && m.Content == "hello" {
			summarySawUser = true
		}
	}
	if !summarySawUser {
		t.Errorf("summary request missing original user message: %+v", reqs[0].Messages)
	}

	if !reqs[1].Stream {
		t.Fatal("second request should be streaming")
	}
	if len(reqs[1].Messages) != 2 {
		t.Fatalf("post-compaction messages = %d, want 2: %+v", len(reqs[1].Messages), reqs[1].Messages)
	}
	if reqs[1].Messages[0].Role != "system" || reqs[1].Messages[0].Content != "You are a test agent." {
		t.Errorf("post-compaction system = %+v", reqs[1].Messages[0])
	}
	wantSummaryMsg := "Summary of the conversation so far:\n\nSUMMARY"
	if reqs[1].Messages[1].Role != "user" || reqs[1].Messages[1].Content != wantSummaryMsg {
		t.Errorf("post-compaction summary = %+v", reqs[1].Messages[1])
	}
	for _, m := range reqs[1].Messages {
		if strings.Contains(m.Content, "hello") {
			t.Errorf("post-compaction request retained old content: %+v", m)
		}
	}

	var compactionStarts, entryEvents int
	var compactionEntrySeen bool
	for _, ev := range events {
		switch ev.Type {
		case EventCompactionStart:
			compactionStarts++
		case EventEntry:
			entryEvents++
			if ev.Entry != nil && ev.Entry.Type == session.EntryCompaction && ev.Entry.Summary == "SUMMARY" {
				compactionEntrySeen = true
			}
		}
	}
	if compactionStarts != 1 || entryEvents != 3 || !compactionEntrySeen {
		t.Fatalf("events compactionStarts=%d entryEvents=%d seen=%v", compactionStarts, entryEvents, compactionEntrySeen)
	}
}

func TestAutoCompactionFailureNotice(t *testing.T) {
	e := newEnv(t,
		scriptResp{Fail: true},
		scriptResp{Text: "still answered"},
	)
	var events []Event
	a := e.newAgent(t, 60, func(cfg *Config) {
		cfg.Emit = func(ev Event) { events = append(events, ev) }
	})
	if err := a.RunTurn(context.Background(), "hello"); err != nil {
		t.Fatalf("RunTurn: %v", err)
	}
	branch := a.Branch()
	assertEntryTypes(t, branch, session.EntryUser, session.EntryAssistant)
	if branch[1].Content != "still answered" {
		t.Fatalf("assistant content = %q", branch[1].Content)
	}
	reqs := e.server.snapshot()
	if len(reqs) != 2 || reqs[0].Stream || !reqs[1].Stream {
		t.Fatalf("requests = %+v", reqs)
	}
	if len(reqs[1].Messages) != 2 || reqs[1].Messages[0].Role != "system" || reqs[1].Messages[1].Role != "user" || reqs[1].Messages[1].Content != "hello" {
		t.Fatalf("stream request after compaction failure = %+v", reqs[1].Messages)
	}
	var notice string
	for _, ev := range events {
		if ev.Type == EventNotice {
			notice = ev.Text
		}
	}
	if !strings.HasPrefix(notice, "compaction failed: ") {
		t.Fatalf("notice = %q", notice)
	}
}

func TestManualCompact(t *testing.T) {
	e := newEnv(t,
		scriptResp{Text: "hi"},
		scriptResp{Text: "THE SUMMARY"},
		scriptResp{Text: "again"},
	)
	a := e.newAgent(t, 128000, nil)
	ctx := context.Background()

	compacted, err := a.Compact(ctx)
	if err != nil || compacted {
		t.Fatalf("empty Compact = %v, %v; want false, nil", compacted, err)
	}
	if got := len(e.server.snapshot()); got != 0 {
		t.Fatalf("empty Compact made %d HTTP requests", got)
	}

	if err := a.RunTurn(ctx, "first"); err != nil {
		t.Fatalf("RunTurn first: %v", err)
	}
	compacted, err = a.Compact(ctx)
	if err != nil || !compacted {
		t.Fatalf("Compact = %v, %v; want true, nil", compacted, err)
	}
	branch := a.Branch()
	assertEntryTypes(t, branch, session.EntryUser, session.EntryAssistant, session.EntryCompaction)
	if branch[2].Summary != "THE SUMMARY" {
		t.Fatalf("compaction summary = %q", branch[2].Summary)
	}

	before := len(e.server.snapshot())
	compacted, err = a.Compact(ctx)
	if err != nil || compacted {
		t.Fatalf("second Compact = %v, %v; want false, nil", compacted, err)
	}
	if got := len(e.server.snapshot()); got != before {
		t.Fatalf("redundant Compact made HTTP request: %d -> %d", before, got)
	}

	if err := a.RunTurn(ctx, "next"); err != nil {
		t.Fatalf("RunTurn next: %v", err)
	}
	branch = a.Branch()
	assertEntryTypes(t, branch, session.EntryUser, session.EntryAssistant, session.EntryCompaction, session.EntryUser, session.EntryAssistant)
	if branch[4].Content != "again" {
		t.Fatalf("last assistant = %q", branch[4].Content)
	}

	reqs := e.server.snapshot()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(reqs))
	}
	if reqs[1].Stream {
		t.Fatal("Compact request should be non-stream")
	}
	if reqs[1].Messages[0].Content != compactSystemPrompt {
		t.Errorf("compact system prompt = %q", reqs[1].Messages[0].Content)
	}
	if got := reqs[1].Messages[len(reqs[1].Messages)-1]; got.Role != "user" || got.Content != compactUserPrompt {
		t.Errorf("compact request tail = %+v", got)
	}

	req2 := reqs[2]
	if !req2.Stream {
		t.Fatal("next turn request should stream")
	}
	wantContents := []string{"You are a test agent.", "Summary of the conversation so far:\n\nTHE SUMMARY", "next"}
	wantRoles := []string{"system", "user", "user"}
	if len(req2.Messages) != len(wantRoles) {
		t.Fatalf("next turn messages = %d, want %d: %+v", len(req2.Messages), len(wantRoles), req2.Messages)
	}
	for i := range wantRoles {
		if req2.Messages[i].Role != wantRoles[i] || req2.Messages[i].Content != wantContents[i] {
			t.Errorf("next turn msg[%d] = %+v, want role=%q content=%q", i, req2.Messages[i], wantRoles[i], wantContents[i])
		}
	}
}

func TestAbortMidStream(t *testing.T) {
	e := newEnv(t, scriptResp{Text: "partial response that should not persist", BlockAfterDelta: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var deltas int
	a := e.newAgent(t, 128000, func(cfg *Config) {
		cfg.Emit = func(ev Event) {
			if ev.Type == EventTextDelta {
				deltas++
				cancel()
			}
		}
	})
	err := a.RunTurn(ctx, "hello")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RunTurn err = %v, want context.Canceled", err)
	}
	branch := a.Branch()
	assertEntryTypes(t, branch, session.EntryUser)
	if branch[0].Content != "hello" {
		t.Fatalf("user content = %q", branch[0].Content)
	}
	if deltas == 0 {
		t.Fatal("no text delta emitted before abort")
	}
	if got := len(e.server.snapshot()); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
}

type blockingTool struct{}

func (blockingTool) Name() string        { return "blocker" }
func (blockingTool) Description() string { return "blocks until canceled" }
func (blockingTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object"}`)
}
func (blockingTool) Execute(ctx context.Context, _ json.RawMessage, _ func(string)) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

func TestAbortDuringToolLoop(t *testing.T) {
	e := newEnv(t, scriptResp{ToolCalls: []scriptToolCall{
		{ID: "call_1", Name: "blocker", Args: `{}`},
		{ID: "call_2", Name: "blocker", Args: `{}`},
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{}, 1)
	a := e.newAgent(t, 128000, func(cfg *Config) {
		cfg.Tools = []tools.Tool{blockingTool{}}
		cfg.Emit = func(ev Event) {
			if ev.Type == EventToolStart {
				select {
				case started <- struct{}{}:
				default:
				}
			}
		}
	})

	done := make(chan error, 1)
	go func() {
		done <- a.RunTurn(ctx, "go")
	}()
	select {
	case <-started:
		cancel()
	case <-time.After(5 * time.Second):
		t.Fatal("tool never started")
	}
	var err error
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RunTurn did not return after cancel")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RunTurn err = %v, want context.Canceled", err)
	}
	branch := a.Branch()
	assertEntryTypes(t, branch, session.EntryUser, session.EntryAssistant, session.EntryTool, session.EntryTool)
	if len(branch[1].ToolCalls) != 2 || branch[1].ToolCalls[0].ID != "call_1" || branch[1].ToolCalls[1].ID != "call_2" {
		t.Fatalf("assistant tool calls = %+v", branch[1].ToolCalls)
	}
	for i, wantID := range []string{"call_1", "call_2"} {
		e := branch[2+i]
		if e.ToolCallID != wantID || e.ToolName != "blocker" || e.Content != "error: aborted" {
			t.Errorf("aborted tool entry %d = %+v", i, e)
		}
	}
	if got := len(e.server.snapshot()); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
}

func TestBranchAndSessionSwitching(t *testing.T) {
	e := newEnv(t,
		scriptResp{Text: "answer1"},
		scriptResp{Text: "answer2"},
	)
	a := e.newAgent(t, 128000, nil)
	defer a.Close()
	ctx := context.Background()

	if err := a.RunTurn(ctx, "first"); err != nil {
		t.Fatalf("first RunTurn: %v", err)
	}
	if err := a.SetLeaf("e1"); err != nil {
		t.Fatalf("SetLeaf: %v", err)
	}
	if err := a.RunTurn(ctx, "branch"); err != nil {
		t.Fatalf("branch RunTurn: %v", err)
	}
	all := a.Entries()
	if len(all) != 4 {
		t.Fatalf("All len = %d, want 4: %+v", len(all), all)
	}
	if all[1].ID != "e2" || all[1].Content != "answer1" {
		t.Fatalf("old branch lost: %+v", all[1])
	}
	if all[2].ID != "e3" || all[2].ParentID != "e1" || all[2].Content != "branch" {
		t.Fatalf("new branch user = %+v", all[2])
	}
	if all[3].ID != "e4" || all[3].ParentID != "e3" || all[3].Content != "answer2" {
		t.Fatalf("new branch assistant = %+v", all[3])
	}
	branch := a.Branch()
	if len(branch) != 3 || branch[0].ID != "e1" || branch[1].ID != "e3" || branch[2].ID != "e4" {
		t.Fatalf("branch = %+v", branch)
	}

	reqs := e.server.snapshot()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	req2 := reqs[1]
	if len(req2.Messages) != 3 || req2.Messages[1].Content != "first" || req2.Messages[2].Content != "branch" {
		t.Fatalf("branch request messages = %+v", req2.Messages)
	}
	for _, m := range req2.Messages {
		if m.Role == "assistant" && m.Content == "answer1" {
			t.Fatalf("branch request included old assistant: %+v", req2.Messages)
		}
	}

	oldID := a.SessionID()
	newID, err := a.NewSession()
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if newID == "" || newID == oldID || a.SessionID() != newID {
		t.Fatalf("NewSession id = %q, old = %q, current = %q", newID, oldID, a.SessionID())
	}
	if got := a.Branch(); len(got) != 0 {
		t.Fatalf("new session branch = %+v", got)
	}
	if _, err := os.Stat(session.PathFor(e.dataDir, e.workspace, newID)); err != nil {
		t.Fatalf("new session file missing: %v", err)
	}

	sums, err := a.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	byID := map[string]session.Summary{}
	for _, sum := range sums {
		byID[sum.ID] = sum
	}
	if _, ok := byID[newID]; !ok {
		t.Fatalf("new session missing from list: %+v", sums)
	}
	oldSum, ok := byID[oldID]
	if !ok || oldSum.EntryCount != 4 {
		t.Fatalf("old session summary = %+v, present=%v", oldSum, ok)
	}

	if err := a.LoadSession(oldID); err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if a.SessionID() != oldID {
		t.Fatalf("SessionID = %q, want %q", a.SessionID(), oldID)
	}
	loadedBranch := a.Branch()
	if len(loadedBranch) != 3 || loadedBranch[2].ID != "e4" {
		t.Fatalf("loaded branch = %+v", loadedBranch)
	}
	if got := a.Entries(); len(got) != 4 {
		t.Fatalf("loaded All len = %d, want 4", len(got))
	}
	if err := a.LoadSession("does-not-exist"); err == nil {
		t.Fatal("expected LoadSession error")
	}
	if a.SessionID() != oldID {
		t.Fatalf("failed LoadSession changed session to %q", a.SessionID())
	}

	if a.Model() != "test-model" {
		t.Fatalf("Model = %q", a.Model())
	}
	a.SetModel("other-model")
	if a.Model() != "other-model" {
		t.Fatalf("SetModel failed: %q", a.Model())
	}
}

func TestSetProvider(t *testing.T) {
	env := map[string]string{"HARE_API_KEY": "hare-key"}
	a := New(Config{
		Client:               llm.New("http://a/v1", "key-a", "model-a"),
		ContextWindow:        64000,
		DefaultContextWindow: 128000,
		Provider:             "a",
		Getenv:               func(k string) string { return env[k] },
		Providers: []config.Provider{
			{Name: "a", BaseURL: "http://a/v1", APIKey: "key-a", Model: "model-a", ContextWindow: 64000},
			{Name: "b", BaseURL: "http://b/v1/", APIKey: "key-b", Model: "model-b", ContextWindow: 32000},
			{Name: "c", BaseURL: "http://c/v1", Model: "model-c"},
			{Name: "d", BaseURL: "http://d/v1", APIKey: "$MISSING", Model: "model-d"},
		},
	})
	if a.Provider() != "a" || a.Model() != "model-a" {
		t.Fatalf("initial Provider = %q, Model = %q", a.Provider(), a.Model())
	}
	if got := strings.Join(a.ProviderNames(), ","); got != "a,b,c,d" {
		t.Fatalf("ProviderNames = %q, want a,b,c,d", got)
	}

	if err := a.SetProvider("b"); err != nil {
		t.Fatalf("SetProvider b: %v", err)
	}
	if a.Provider() != "b" || a.Model() != "model-b" {
		t.Errorf("Provider = %q, Model = %q", a.Provider(), a.Model())
	}
	if a.client.BaseURL != "http://b/v1" {
		t.Errorf("BaseURL = %q, want http://b/v1", a.client.BaseURL)
	}
	if a.client.APIKey != "key-b" {
		t.Errorf("APIKey = %q, want key-b", a.client.APIKey)
	}
	if a.contextWindow != 32000 {
		t.Errorf("contextWindow = %d, want 32000", a.contextWindow)
	}

	if err := a.SetProvider("c"); err != nil {
		t.Fatalf("SetProvider c: %v", err)
	}
	if a.contextWindow != 128000 {
		t.Errorf("contextWindow = %d, want 128000", a.contextWindow)
	}
	if a.client.APIKey != "hare-key" {
		t.Errorf("APIKey = %q, want hare-key", a.client.APIKey)
	}
	if a.Model() != "model-c" {
		t.Errorf("Model = %q, want model-c", a.Model())
	}

	err := a.SetProvider("nope")
	if err == nil || err.Error() != `provider "nope" not found (available: a, b, c, d)` {
		t.Fatalf("SetProvider nope err = %v", err)
	}
	if a.Provider() != "c" || a.Model() != "model-c" || a.client.BaseURL != "http://c/v1" || a.client.APIKey != "hare-key" || a.contextWindow != 128000 {
		t.Errorf("state changed after failed SetProvider: provider=%q model=%q baseURL=%q key=%q ctx=%d",
			a.Provider(), a.Model(), a.client.BaseURL, a.client.APIKey, a.contextWindow)
	}

	err = a.SetProvider("d")
	if err == nil || err.Error() != "provider d: apiKey references unset environment variable MISSING" {
		t.Fatalf("SetProvider d err = %v", err)
	}
	if a.Provider() != "c" || a.Model() != "model-c" || a.client.BaseURL != "http://c/v1" || a.client.APIKey != "hare-key" || a.contextWindow != 128000 {
		t.Errorf("state changed after failed SetProvider: provider=%q model=%q baseURL=%q key=%q ctx=%d",
			a.Provider(), a.Model(), a.client.BaseURL, a.client.APIKey, a.contextWindow)
	}
}

func TestEstimateText(t *testing.T) {
	if got := estimateText("abcd"); got != 1.0 {
		t.Errorf("ascii estimate = %v, want 1", got)
	}
	if got := estimateText("é"); got != 1.0 {
		t.Errorf("non-ascii estimate = %v, want 1", got)
	}
	if got := estimateText("aé"); got != 1.25 {
		t.Errorf("mixed estimate = %v, want 1.25", got)
	}
	if got := estimateText(""); got != 0 {
		t.Errorf("empty estimate = %v, want 0", got)
	}
}
