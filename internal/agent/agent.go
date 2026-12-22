package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/RandomLemon/hare/internal/config"
	"github.com/RandomLemon/hare/internal/llm"
	"github.com/RandomLemon/hare/internal/session"
	"github.com/RandomLemon/hare/internal/tools"
)

const maxToolRounds = 50

// Config configures an Agent.
type Config struct {
	Client               *llm.Client
	Session              *session.Session
	DataDir              string
	Cwd                  string
	SystemPrompt         string
	Tools                []tools.Tool
	ContextWindow        int
	DefaultContextWindow int                 // startup default context window when a provider omits contextWindow
	Providers            []config.Provider   // provider catalog loaded at startup, sorted by Name
	Provider             string              // active provider name; "" when none
	Getenv               func(string) string // defaults to os.Getenv when nil
	Ask                  bool
	Approve              func(ctx context.Context, toolName, argsJSON string) (bool, error)
	Emit                 func(Event)
}

// Agent runs the conversation loop against an LLM and a session tree.
type Agent struct {
	client               *llm.Client
	session              *session.Session
	dataDir              string
	cwd                  string
	systemPrompt         string
	tools                map[string]tools.Tool
	toolOrder            []tools.Tool
	contextWindow        int
	defaultContextWindow int
	providers            []config.Provider
	provider             string
	getenv               func(string) string
	ask                  bool
	approve              func(ctx context.Context, toolName, argsJSON string) (bool, error)
	emit                 func(Event)
}

// New creates an Agent from cfg.
func New(cfg Config) *Agent {
	getenv := cfg.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	providers := append([]config.Provider(nil), cfg.Providers...)
	sort.Slice(providers, func(i, j int) bool { return providers[i].Name < providers[j].Name })
	a := &Agent{
		client:               cfg.Client,
		session:              cfg.Session,
		dataDir:              cfg.DataDir,
		cwd:                  cfg.Cwd,
		systemPrompt:         cfg.SystemPrompt,
		tools:                make(map[string]tools.Tool, len(cfg.Tools)),
		contextWindow:        cfg.ContextWindow,
		defaultContextWindow: cfg.DefaultContextWindow,
		providers:            providers,
		provider:             cfg.Provider,
		getenv:               getenv,
		ask:                  cfg.Ask,
		approve:              cfg.Approve,
		emit:                 cfg.Emit,
	}
	for _, tool := range cfg.Tools {
		a.tools[tool.Name()] = tool
		a.toolOrder = append(a.toolOrder, tool)
	}
	return a
}

func (a *Agent) emitEvent(ev Event) {
	if a.emit != nil {
		a.emit(ev)
	}
}

func (a *Agent) toolDefs() []llm.ToolDef {
	defs := make([]llm.ToolDef, 0, len(a.toolOrder))
	for _, tool := range a.toolOrder {
		defs = append(defs, llm.ToolDef{
			Name:        tool.Name(),
			Description: tool.Description(),
			Parameters:  tool.Parameters(),
		})
	}
	return defs
}

func (a *Agent) appendEntry(e session.Entry) (session.Entry, error) {
	stored, err := a.session.Append(e)
	if err != nil {
		return session.Entry{}, err
	}
	cp := stored
	if stored.ToolCalls != nil {
		cp.ToolCalls = append([]session.ToolCall(nil), stored.ToolCalls...)
	}
	a.emitEvent(Event{Type: EventEntry, Entry: &cp})
	return stored, nil
}

func toolCallsToLLM(calls []session.ToolCall) []llm.ToolCall {
	if len(calls) == 0 {
		return nil
	}
	out := make([]llm.ToolCall, len(calls))
	for i, c := range calls {
		out[i] = llm.ToolCall{ID: c.ID, Name: c.Name, Args: c.Args}
	}
	return out
}

func toolCallsToSession(calls []llm.ToolCall) []session.ToolCall {
	if len(calls) == 0 {
		return nil
	}
	out := make([]session.ToolCall, len(calls))
	for i, c := range calls {
		out[i] = session.ToolCall{ID: c.ID, Name: c.Name, Args: c.Args}
	}
	return out
}

// RunTurn runs one user turn: append the user message, call the model, and
// execute any requested tools sequentially until the model replies without
// tool calls.
func (a *Agent) RunTurn(ctx context.Context, userText string) error {
	if _, err := a.appendEntry(session.Entry{Type: session.EntryUser, Content: userText}); err != nil {
		return err
	}

	rounds := 0
	for {
		if rounds >= maxToolRounds {
			return fmt.Errorf("reached max tool rounds (%d)", maxToolRounds)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		msgs := a.contextMessages()
		if a.estimateTokens(msgs) > a.contextWindow*3/4 {
			if _, err := a.compact(ctx); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				a.emitEvent(Event{Type: EventNotice, Text: "compaction failed: " + err.Error()})
			} else {
				msgs = a.contextMessages()
			}
		}

		comp, err := a.client.Stream(ctx, msgs, a.toolDefs(), func(ev llm.Event) {
			if ev.TextDelta != "" {
				a.emitEvent(Event{Type: EventTextDelta, Delta: ev.TextDelta})
			}
			if ev.ReasoningDelta != "" {
				a.emitEvent(Event{Type: EventReasoningDelta, Delta: ev.ReasoningDelta})
			}
			if ev.Usage != nil {
				u := *ev.Usage
				a.emitEvent(Event{Type: EventUsage, Usage: &u})
			}
		})
		if err != nil {
			return err
		}
		rounds++

		if len(comp.ToolCalls) == 0 && strings.TrimSpace(comp.Text) == "" {
			return errors.New("empty response from model")
		}
		if _, err := a.appendEntry(session.Entry{
			Type:      session.EntryAssistant,
			Content:   comp.Text,
			ToolCalls: toolCallsToSession(comp.ToolCalls),
		}); err != nil {
			return err
		}
		if len(comp.ToolCalls) == 0 {
			return nil
		}

		for i, call := range comp.ToolCalls {
			if err := ctx.Err(); err != nil {
				if aerr := a.appendAbortedToolEntries(comp.ToolCalls[i:]); aerr != nil {
					return aerr
				}
				return err
			}
			result := a.executeCall(ctx, call)
			if err := ctx.Err(); err != nil {
				if _, aerr := a.appendEntry(session.Entry{
					Type:       session.EntryTool,
					ToolCallID: call.ID,
					ToolName:   call.Name,
					Content:    "error: aborted",
				}); aerr != nil {
					return aerr
				}
				if aerr := a.appendAbortedToolEntries(comp.ToolCalls[i+1:]); aerr != nil {
					return aerr
				}
				return err
			}
			if _, err := a.appendEntry(session.Entry{
				Type:       session.EntryTool,
				ToolCallID: call.ID,
				ToolName:   call.Name,
				Content:    result,
			}); err != nil {
				return err
			}
		}
	}
}

func (a *Agent) appendAbortedToolEntries(calls []llm.ToolCall) error {
	for _, call := range calls {
		if _, err := a.appendEntry(session.Entry{
			Type:       session.EntryTool,
			ToolCallID: call.ID,
			ToolName:   call.Name,
			Content:    "error: aborted",
		}); err != nil {
			return err
		}
	}
	return nil
}

func (a *Agent) executeCall(ctx context.Context, call llm.ToolCall) string {
	tool, ok := a.tools[call.Name]
	if !ok {
		return fmt.Sprintf("error: unknown tool %q", call.Name)
	}
	if a.ask && call.Name != "read" && a.approve != nil {
		approved, err := a.approve(ctx, call.Name, call.Args)
		if err != nil {
			return "error: " + err.Error()
		}
		if !approved {
			return "error: denied by user"
		}
	}
	a.emitEvent(Event{
		Type:       EventToolStart,
		ToolCallID: call.ID,
		ToolName:   call.Name,
		ToolArgs:   call.Args,
	})
	out, err := tool.Execute(ctx, json.RawMessage(call.Args), func(chunk string) {
		a.emitEvent(Event{Type: EventToolProgress, ToolCallID: call.ID, Chunk: chunk})
	})
	if err != nil {
		if ctx.Err() != nil {
			return "error: aborted"
		}
		return "error: " + err.Error()
	}
	return out
}

func (a *Agent) contextMessages() []llm.Message {
	branch := a.session.Branch()
	lastCompaction := -1
	for i := range branch {
		if branch[i].Type == session.EntryCompaction {
			lastCompaction = i
		}
	}

	msgs := make([]llm.Message, 0, len(branch)+2)
	msgs = append(msgs, llm.Message{Role: "system", Content: a.systemPrompt})
	start := 0
	if lastCompaction >= 0 {
		msgs = append(msgs, llm.Message{
			Role:    "user",
			Content: "Summary of the conversation so far:\n\n" + branch[lastCompaction].Summary,
		})
		start = lastCompaction + 1
	}

	var pending []string
	flushPending := func() {
		for _, id := range pending {
			msgs = append(msgs, llm.Message{Role: "tool", ToolCallID: id, Content: "error: interrupted"})
		}
		pending = nil
	}

	for i := start; i < len(branch); i++ {
		e := branch[i]
		switch e.Type {
		case session.EntryUser:
			flushPending()
			msgs = append(msgs, llm.Message{Role: "user", Content: e.Content})
		case session.EntryAssistant:
			flushPending()
			msgs = append(msgs, llm.Message{
				Role:      "assistant",
				Content:   e.Content,
				ToolCalls: toolCallsToLLM(e.ToolCalls),
			})
			pending = nil
			for _, tc := range e.ToolCalls {
				pending = append(pending, tc.ID)
			}
		case session.EntryTool:
			msgs = append(msgs, llm.Message{
				Role:       "tool",
				ToolCallID: e.ToolCallID,
				Content:    e.Content,
			})
			for j, id := range pending {
				if id == e.ToolCallID {
					pending = append(pending[:j], pending[j+1:]...)
					break
				}
			}
		}
	}
	flushPending()
	return msgs
}

// Branch returns a copy of the active branch.
func (a *Agent) Branch() []session.Entry { return a.session.Branch() }

// Entries returns a copy of all entries in file order.
func (a *Agent) Entries() []session.Entry { return a.session.All() }

// LeafID returns the active leaf ID.
func (a *Agent) LeafID() string { return a.session.LeafID() }

// SetLeaf moves the active leaf in memory.
func (a *Agent) SetLeaf(id string) error { return a.session.SetLeaf(id) }

// NewSession creates a new session file and makes it active.
func (a *Agent) NewSession() (string, error) {
	s, err := session.Create(a.dataDir, a.cwd)
	if err != nil {
		return "", err
	}
	old := a.session
	a.session = s
	if old != nil {
		_ = old.Close()
	}
	return s.ID(), nil
}

// LoadSession loads a saved session and makes it active.
func (a *Agent) LoadSession(id string) error {
	s, err := session.Load(session.PathFor(a.dataDir, a.cwd, id))
	if err != nil {
		return err
	}
	old := a.session
	a.session = s
	if old != nil {
		_ = old.Close()
	}
	return nil
}

// ListSessions returns saved sessions for the current working directory.
func (a *Agent) ListSessions() ([]session.Summary, error) {
	return session.List(a.dataDir, a.cwd)
}

// SessionID returns the active session ID.
func (a *Agent) SessionID() string { return a.session.ID() }

// Model returns the configured model name.
func (a *Agent) Model() string { return a.client.Model }

// SetModel updates the model name used for subsequent requests.
func (a *Agent) SetModel(name string) { a.client.Model = name }

// Provider returns the active provider name, or "" when none is selected.
func (a *Agent) Provider() string { return a.provider }

// ProviderNames returns the configured provider names in sorted order.
func (a *Agent) ProviderNames() []string {
	names := make([]string, len(a.providers))
	for i, p := range a.providers {
		names[i] = p.Name
	}
	return names
}

// SetProvider switches the active provider, updating base URL, API key, model and context window.
func (a *Agent) SetProvider(name string) error {
	p, err := config.ProviderByName(a.providers, name)
	if err != nil {
		return err
	}
	var key string
	if p.APIKey != "" {
		key, err = p.ResolveAPIKey(a.getenv)
		if err != nil {
			return err
		}
	} else {
		key = config.FallbackAPIKey(a.getenv)
	}
	a.client.BaseURL = strings.TrimRight(p.BaseURL, "/")
	a.client.APIKey = key
	a.client.Model = p.Model
	a.provider = p.Name
	if p.ContextWindow != 0 {
		a.contextWindow = p.ContextWindow
	} else {
		a.contextWindow = a.defaultContextWindow
	}
	return nil
}

// Close closes the active session file.
func (a *Agent) Close() error {
	if a.session == nil {
		return nil
	}
	return a.session.Close()
}
