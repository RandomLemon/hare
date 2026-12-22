package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

// Client talks to an OpenAI-compatible Chat Completions endpoint.
type Client struct {
	BaseURL string
	APIKey  string
	Model   string
	HTTP    *http.Client
}

// New creates a Client. BaseURL has trailing slashes trimmed; the HTTP client
// has no timeout because streams are long-lived.
func New(baseURL, apiKey, model string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		APIKey:  apiKey,
		Model:   model,
		HTTP:    &http.Client{},
	}
}

type wireMessage struct {
	Role       string         `json:"role"`
	Content    string         `json:"content"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolCalls  []wireToolCall `json:"tool_calls,omitempty"`
}

type wireToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type wireToolDef struct {
	Type     string              `json:"type"`
	Function wireToolDefFunction `json:"function"`
}

type wireToolDefFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type streamRequestBody struct {
	Model         string        `json:"model"`
	Messages      []wireMessage `json:"messages"`
	Tools         []wireToolDef `json:"tools"`
	Stream        bool          `json:"stream"`
	StreamOptions streamOptions `json:"stream_options"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type completeRequestBody struct {
	Model    string        `json:"model"`
	Messages []wireMessage `json:"messages"`
	Stream   bool          `json:"stream"`
}

func toWireMessages(messages []Message) []wireMessage {
	out := make([]wireMessage, 0, len(messages))
	for _, m := range messages {
		wm := wireMessage{Role: m.Role, Content: m.Content}
		if m.Role == "tool" {
			wm.ToolCallID = m.ToolCallID
		}
		if m.Role == "assistant" && len(m.ToolCalls) > 0 {
			wm.ToolCalls = make([]wireToolCall, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				wm.ToolCalls = append(wm.ToolCalls, wireToolCall{
					ID:   tc.ID,
					Type: "function",
					Function: wireFunction{
						Name:      tc.Name,
						Arguments: tc.Args,
					},
				})
			}
		}
		out = append(out, wm)
	}
	return out
}

func toWireTools(defs []ToolDef) []wireToolDef {
	out := make([]wireToolDef, 0, len(defs))
	for _, d := range defs {
		out = append(out, wireToolDef{
			Type: "function",
			Function: wireToolDefFunction{
				Name:        d.Name,
				Description: d.Description,
				Parameters:  d.Parameters,
			},
		})
	}
	return out
}

func (c *Client) do(ctx context.Context, body any, accept string) (*http.Response, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		return nil, fmt.Errorf("llm: HTTP %s: %s", resp.Status, strings.TrimSpace(string(data)))
	}
	return resp, nil
}

type streamChunk struct {
	Error   *streamError   `json:"error"`
	Choices []streamChoice `json:"choices"`
	Usage   *Usage         `json:"usage"`
}

type streamError struct {
	Message string `json:"message"`
}

type streamChoice struct {
	Delta        streamDelta `json:"delta"`
	FinishReason string      `json:"finish_reason"`
}

type streamDelta struct {
	Content          string           `json:"content"`
	ReasoningContent string           `json:"reasoning_content"`
	ToolCalls        []streamToolCall `json:"tool_calls"`
}

type streamToolCall struct {
	Index    int                `json:"index"`
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function streamToolCallFunc `json:"function"`
}

type streamToolCallFunc struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type toolAccum struct {
	id   string
	name string
	args string
}

// Stream sends a streaming chat completion request and returns the assembled
// completion. onEvent, when non-nil, receives deltas and usage as they arrive.
func (c *Client) Stream(ctx context.Context, messages []Message, tools []ToolDef, onEvent func(Event)) (*Completion, error) {
	body := streamRequestBody{
		Model:         c.Model,
		Messages:      toWireMessages(messages),
		Tools:         toWireTools(tools),
		Stream:        true,
		StreamOptions: streamOptions{IncludeUsage: true},
	}
	resp, err := c.do(ctx, body, "text/event-stream")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	emit := func(ev Event) {
		if onEvent != nil {
			onEvent(ev)
		}
	}

	comp := &Completion{}
	calls := map[int]*toolAccum{}

	reader := bufio.NewReader(resp.Body)
	for {
		line, readErr := reader.ReadString('\n')
		if line != "" && strings.HasPrefix(line, "data:") {
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "[DONE]" {
				break
			}
			var chunk streamChunk
			if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
				return nil, fmt.Errorf("llm: decode stream chunk: %w", err)
			}
			if chunk.Error != nil {
				return nil, fmt.Errorf("llm: stream error: %s", chunk.Error.Message)
			}
			if len(chunk.Choices) > 0 {
				choice := chunk.Choices[0]
				if choice.Delta.Content != "" {
					comp.Text += choice.Delta.Content
					emit(Event{TextDelta: choice.Delta.Content})
				}
				if choice.Delta.ReasoningContent != "" {
					comp.Reasoning += choice.Delta.ReasoningContent
					emit(Event{ReasoningDelta: choice.Delta.ReasoningContent})
				}
				for _, tc := range choice.Delta.ToolCalls {
					acc := calls[tc.Index]
					if acc == nil {
						acc = &toolAccum{}
						calls[tc.Index] = acc
					}
					if acc.id == "" && tc.ID != "" {
						acc.id = tc.ID
					}
					acc.name += tc.Function.Name
					acc.args += tc.Function.Arguments
				}
				if choice.FinishReason != "" {
					comp.FinishReason = choice.FinishReason
				}
			}
			if chunk.Usage != nil {
				usage := *chunk.Usage
				comp.Usage = &usage
				usageCopy := usage
				emit(Event{Usage: &usageCopy})
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("llm: read stream: %w", readErr)
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	indexes := make([]int, 0, len(calls))
	for idx := range calls {
		indexes = append(indexes, idx)
	}
	sort.Ints(indexes)
	for _, idx := range indexes {
		acc := calls[idx]
		if acc.name == "" {
			continue
		}
		id := acc.id
		if id == "" {
			id = fmt.Sprintf("call_%d", idx)
		}
		comp.ToolCalls = append(comp.ToolCalls, ToolCall{ID: id, Name: acc.name, Args: acc.args})
	}
	return comp, nil
}

// Complete sends a non-streaming chat completion request and returns the
// assistant message content.
func (c *Client) Complete(ctx context.Context, messages []Message) (string, error) {
	body := completeRequestBody{
		Model:    c.Model,
		Messages: toWireMessages(messages),
		Stream:   false,
	}
	resp, err := c.do(ctx, body, "")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var out struct {
		Error   *streamError `json:"error"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("llm: decode response: %w", err)
	}
	if out.Error != nil {
		return "", fmt.Errorf("llm: %s", out.Error.Message)
	}
	if len(out.Choices) < 1 {
		return "", errors.New("llm: empty response")
	}
	return out.Choices[0].Message.Content, nil
}
