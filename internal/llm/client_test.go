package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeSSE(t *testing.T, w http.ResponseWriter, payload string) {
	t.Helper()
	if _, err := fmt.Fprintf(w, "data: %s\n\n", payload); err != nil {
		t.Fatalf("write SSE: %v", err)
	}
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func TestStreamTextToolCallsUsageAndCallbacks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		stream := func(chunk any) {
			b, err := json.Marshal(chunk)
			if err != nil {
				t.Errorf("marshal: %v", err)
				return
			}
			writeSSE(t, w, string(b))
		}
		// Ignore non-data lines.
		fmt.Fprint(w, ": keepalive\n\nevent: message\n\n")
		stream(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "Hi "}}}})
		stream(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "there", "reasoning_content": "thin"}}}})
		stream(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"reasoning_content": "king"}}}})
		// Tool call index 1 arrives before index 0, with name and args split.
		stream(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
			map[string]any{"index": 1, "id": "call_b", "type": "function", "function": map[string]any{"name": "wr", "arguments": `{"path":`}},
		}}}}})
		stream(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
			map[string]any{"index": 1, "function": map[string]any{"name": "ite", "arguments": `"b"}`}},
		}}}}})
		stream(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
			map[string]any{"index": 0, "id": "call_a", "function": map[string]any{"name": "read", "arguments": `{"path":"a"}`}},
		}}}}})
		stream(map[string]any{
			"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "tool_calls"}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5},
		})
		writeSSE(t, w, "[DONE]")
	}))
	defer srv.Close()

	c := New(srv.URL+"/", "key", "test-model")
	var events []Event
	comp, err := c.Stream(context.Background(), []Message{{Role: "user", Content: "hi"}}, nil, func(ev Event) {
		events = append(events, ev)
	})
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if comp.Text != "Hi there" {
		t.Errorf("Text = %q", comp.Text)
	}
	if comp.Reasoning != "thinking" {
		t.Errorf("Reasoning = %q", comp.Reasoning)
	}
	if comp.FinishReason != "tool_calls" {
		t.Errorf("FinishReason = %q", comp.FinishReason)
	}
	if comp.Usage == nil || comp.Usage.PromptTokens != 10 || comp.Usage.CompletionTokens != 5 {
		t.Errorf("Usage = %+v", comp.Usage)
	}
	if len(comp.ToolCalls) != 2 {
		t.Fatalf("ToolCalls = %+v", comp.ToolCalls)
	}
	if comp.ToolCalls[0] != (ToolCall{ID: "call_a", Name: "read", Args: `{"path":"a"}`}) {
		t.Errorf("ToolCalls[0] = %+v", comp.ToolCalls[0])
	}
	if comp.ToolCalls[1] != (ToolCall{ID: "call_b", Name: "write", Args: `{"path":"b"}`}) {
		t.Errorf("ToolCalls[1] = %+v", comp.ToolCalls[1])
	}

	var text, reasoning string
	var usageCount int
	for _, ev := range events {
		text += ev.TextDelta
		reasoning += ev.ReasoningDelta
		if ev.Usage != nil {
			usageCount++
			if ev.Usage.PromptTokens != 10 || ev.Usage.CompletionTokens != 5 {
				t.Errorf("event usage = %+v", ev.Usage)
			}
		}
	}
	if text != "Hi there" || reasoning != "thinking" || usageCount != 1 {
		t.Errorf("events text=%q reasoning=%q usageCount=%d", text, reasoning, usageCount)
	}
}

func TestStreamMissingIDSynthesizedAndEmptyNameDropped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b1, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
			map[string]any{"index": 0, "function": map[string]any{"name": "bash", "arguments": `{"command":"true"}`}},
		}}}}})
		b2, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{
			map[string]any{"index": 1, "id": "call_1", "function": map[string]any{"arguments": `{}`}},
			map[string]any{"index": 2, "function": map[string]any{"name": "edit", "arguments": `{}`}},
		}}}}})
		writeSSE(t, w, string(b1))
		writeSSE(t, w, string(b2))
		writeSSE(t, w, "[DONE]")
	}))
	defer srv.Close()

	comp, err := New(srv.URL, "", "m").Stream(context.Background(), []Message{{Role: "user", Content: "x"}}, nil, nil)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if len(comp.ToolCalls) != 2 {
		t.Fatalf("ToolCalls = %+v", comp.ToolCalls)
	}
	if comp.ToolCalls[0].ID != "call_0" || comp.ToolCalls[0].Name != "bash" {
		t.Errorf("ToolCalls[0] = %+v", comp.ToolCalls[0])
	}
	if comp.ToolCalls[1].ID != "call_2" || comp.ToolCalls[1].Name != "edit" {
		t.Errorf("ToolCalls[1] = %+v", comp.ToolCalls[1])
	}
}

func TestStreamEOFWithoutDone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "partial end"}}}})
		writeSSE(t, w, string(b))
		// End abruptly without [DONE].
	}))
	defer srv.Close()

	comp, err := New(srv.URL, "", "m").Stream(context.Background(), []Message{{Role: "user", Content: "x"}}, nil, nil)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if comp.Text != "partial end" {
		t.Fatalf("Text = %q", comp.Text)
	}
}

func TestStreamErrorEvent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(t, w, `{"error":{"message":"boom"}}`)
	}))
	defer srv.Close()

	_, err := New(srv.URL, "", "m").Stream(context.Background(), nil, nil, nil)
	if err == nil || err.Error() != "llm: stream error: boom" {
		t.Fatalf("err = %v", err)
	}
}

func TestNon2xxError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, "  server exploded\n")
	}))
	defer srv.Close()

	c := New(srv.URL, "", "m")
	_, err := c.Stream(context.Background(), nil, nil, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if err.Error() != "llm: HTTP 500 Internal Server Error: server exploded" {
		t.Fatalf("err = %q", err.Error())
	}
	_, err = c.Complete(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), "server exploded") {
		t.Fatalf("Complete err = %v", err)
	}
}

func TestCompleteParsesContentAndErrors(t *testing.T) {
	mode := "ok"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "ok":
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"summary text"}}]}`)
		case "error":
			fmt.Fprint(w, `{"error":{"message":"bad request"}}`)
		case "empty":
			fmt.Fprint(w, `{"choices":[]}`)
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "", "m")

	got, err := c.Complete(context.Background(), []Message{{Role: "user", Content: "summarize"}})
	if err != nil || got != "summary text" {
		t.Fatalf("Complete = %q, %v", got, err)
	}

	mode = "error"
	if _, err := c.Complete(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "bad request") {
		t.Fatalf("error mode err = %v", err)
	}

	mode = "empty"
	if _, err := c.Complete(context.Background(), nil); err == nil || err.Error() != "llm: empty response" {
		t.Fatalf("empty mode err = %v", err)
	}
}

func TestRequestWireFormat(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	var headers []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		if err := json.Unmarshal(body, &decoded); err != nil {
			t.Errorf("decode request: %v", err)
		}
		mu.Lock()
		bodies = append(bodies, decoded)
		headers = append(headers, r.Header.Clone())
		mu.Unlock()
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if decoded["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			writeSSE(t, w, `{"choices":[{"delta":{"content":"ok"}}]}`)
			writeSSE(t, w, "[DONE]")
		} else {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"}}]}`)
		}
	}))
	defer srv.Close()

	c := New(srv.URL+"/v1/", "test-key", "my-model")
	msgs := []Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "", ToolCalls: []ToolCall{{ID: "call_1", Name: "bash", Args: `{"command":"echo hi"}`}}},
		{Role: "tool", ToolCallID: "call_1", Content: "hi\n[exit code: 0]"},
		{Role: "assistant", Content: "plain"},
	}
	toolDefs := []ToolDef{{
		Name:        "bash",
		Description: "run bash",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"command":{"type":"string"}},"required":["command"]}`),
	}}
	if _, err := c.Stream(context.Background(), msgs, toolDefs, nil); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if _, err := c.Complete(context.Background(), msgs[:2]); err != nil {
		t.Fatalf("Complete: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("got %d requests", len(bodies))
	}

	streamBody := bodies[0]
	if streamBody["model"] != "my-model" || streamBody["stream"] != true {
		t.Errorf("stream body basics: %+v", streamBody)
	}
	if _, ok := streamBody["temperature"]; ok {
		t.Errorf("stream body must not send temperature: %+v", streamBody)
	}
	opts, ok := streamBody["stream_options"].(map[string]any)
	if !ok || opts["include_usage"] != true {
		t.Errorf("stream_options = %+v", streamBody["stream_options"])
	}
	tools, ok := streamBody["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("tools = %+v", streamBody["tools"])
	}
	tool := tools[0].(map[string]any)
	if tool["type"] != "function" {
		t.Errorf("tool type = %v", tool["type"])
	}
	fn := tool["function"].(map[string]any)
	if fn["name"] != "bash" || fn["description"] != "run bash" {
		t.Errorf("tool fn = %+v", fn)
	}
	params, ok := fn["parameters"].(map[string]any)
	if !ok || params["type"] != "object" {
		t.Errorf("parameters = %+v", fn["parameters"])
	}
	if _, hasParamsRequired := params["required"]; !hasParamsRequired {
		t.Errorf("parameters lost required: %+v", params)
	}

	wmsgs := streamBody["messages"].([]any)
	if len(wmsgs) != len(msgs) {
		t.Fatalf("messages len = %d, want %d", len(wmsgs), len(msgs))
	}
	m0 := wmsgs[0].(map[string]any)
	if m0["role"] != "system" || m0["content"] != "sys" {
		t.Errorf("msg0 = %+v", m0)
	}
	if _, has := m0["tool_call_id"]; has {
		t.Errorf("system msg has tool_call_id: %+v", m0)
	}
	m2 := wmsgs[2].(map[string]any)
	if m2["role"] != "assistant" || m2["content"] != "" {
		t.Errorf("assistant msg = %+v", m2)
	}
	tcs, ok := m2["tool_calls"].([]any)
	if !ok || len(tcs) != 1 {
		t.Fatalf("assistant tool_calls = %+v", m2["tool_calls"])
	}
	tc := tcs[0].(map[string]any)
	if tc["id"] != "call_1" || tc["type"] != "function" {
		t.Errorf("tool_call = %+v", tc)
	}
	tcfn := tc["function"].(map[string]any)
	if tcfn["name"] != "bash" || tcfn["arguments"] != `{"command":"echo hi"}` {
		t.Errorf("tool_call function = %+v", tcfn)
	}
	m3 := wmsgs[3].(map[string]any)
	if m3["role"] != "tool" || m3["tool_call_id"] != "call_1" || m3["content"] != "hi\n[exit code: 0]" {
		t.Errorf("tool msg = %+v", m3)
	}
	if _, has := m3["name"]; has {
		t.Errorf("tool msg must not send name: %+v", m3)
	}
	m4 := wmsgs[4].(map[string]any)
	if _, has := m4["tool_calls"]; has {
		t.Errorf("assistant without calls must omit tool_calls: %+v", m4)
	}

	if headers[0].Get("Accept") != "text/event-stream" {
		t.Errorf("Stream Accept = %q", headers[0].Get("Accept"))
	}
	if headers[0].Get("Content-Type") != "application/json" {
		t.Errorf("Stream Content-Type = %q", headers[0].Get("Content-Type"))
	}
	if headers[0].Get("Authorization") != "Bearer test-key" {
		t.Errorf("Authorization = %q", headers[0].Get("Authorization"))
	}

	completeBody := bodies[1]
	if completeBody["model"] != "my-model" || completeBody["stream"] != false {
		t.Errorf("complete body basics: %+v", completeBody)
	}
	for _, forbidden := range []string{"tools", "stream_options", "temperature"} {
		if _, ok := completeBody[forbidden]; ok {
			t.Errorf("complete body must not include %q: %+v", forbidden, completeBody)
		}
	}
	if len(completeBody["messages"].([]any)) != 2 {
		t.Errorf("complete messages = %+v", completeBody["messages"])
	}
	if headers[1].Get("Accept") != "" {
		t.Errorf("Complete Accept = %q, want empty", headers[1].Get("Accept"))
	}
}

func TestNoAPIKeyOmitsAuthorization(t *testing.T) {
	var gotAuth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = append(gotAuth, r.Header.Get("Authorization"))
		writeSSE(t, w, `{"choices":[{"delta":{"content":"x"}}]}`)
		writeSSE(t, w, "[DONE]")
	}))
	defer srv.Close()
	if _, err := New(srv.URL, "", "m").Stream(context.Background(), nil, nil, nil); err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if len(gotAuth) != 1 || gotAuth[0] != "" {
		t.Fatalf("Authorization = %v, want empty", gotAuth)
	}
}

func TestStreamCanceledContextReturnsContextCanceled(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		writeSSE(t, w, `{"choices":[{"delta":{"content":"first"}}]}`)
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	called := false
	_, err := New(srv.URL, "", "m").Stream(ctx, []Message{{Role: "user", Content: "hi"}}, nil, func(ev Event) {
		if !called && ev.TextDelta == "first" {
			called = true
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("server never received request")
	}
}

func TestStreamReadError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Content-Length", "1000")
		writeSSE(t, w, `{"choices":[{"delta":{"content":"x"}}]}`)
		// Return early with fewer bytes than Content-Length to force unexpected EOF read error.
	}))
	defer srv.Close()
	_, err := New(srv.URL, "", "m").Stream(context.Background(), nil, nil, nil)
	if err == nil {
		t.Fatal("expected read error")
	}
	if !strings.HasPrefix(err.Error(), "llm: read stream: ") {
		t.Fatalf("err = %v", err)
	}
}
