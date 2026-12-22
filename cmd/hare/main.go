package main

import (
	"context"
	"fmt"
	"os"

	"github.com/RandomLemon/hare/internal/agent"
	"github.com/RandomLemon/hare/internal/config"
	"github.com/RandomLemon/hare/internal/llm"
	"github.com/RandomLemon/hare/internal/prompt"
	"github.com/RandomLemon/hare/internal/session"
	"github.com/RandomLemon/hare/internal/tools"
	"github.com/RandomLemon/hare/internal/tui"
	tea "github.com/charmbracelet/bubbletea"
)

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "hare:", err)
	os.Exit(1)
}

func main() {
	cfg, err := config.Parse(os.Args[1:], os.Getenv)
	if err != nil {
		fatal(err)
	}

	systemPrompt, err := prompt.Build(cfg.Cwd)
	if err != nil {
		fatal(err)
	}

	var sess *session.Session
	initialNotice := ""
	switch {
	case cfg.SessionID != "":
		path := session.PathFor(cfg.DataDir, cfg.Cwd, cfg.SessionID)
		if _, err := os.Stat(path); err != nil {
			fmt.Fprintf(os.Stderr, "hare: session %q not found\n", cfg.SessionID)
			os.Exit(1)
		}
		sess, err = session.Load(path)
		if err != nil {
			fatal(err)
		}
	case cfg.Continue:
		sum, ok, err := session.Latest(cfg.DataDir, cfg.Cwd)
		if err != nil {
			fatal(err)
		}
		if !ok {
			sess, err = session.Create(cfg.DataDir, cfg.Cwd)
			if err != nil {
				fatal(err)
			}
			initialNotice = "no saved sessions - started a new session"
		} else {
			sess, err = session.Load(sum.Path)
			if err != nil {
				fatal(err)
			}
		}
	default:
		sess, err = session.Create(cfg.DataDir, cfg.Cwd)
		if err != nil {
			fatal(err)
		}
	}

	client := llm.New(cfg.BaseURL, cfg.APIKey, cfg.Model)
	toolset := tools.All(cfg.Cwd)

	var prog *tea.Program
	emit := func(ev agent.Event) {
		if prog != nil {
			prog.Send(tui.AgentEventMsg{Event: ev})
		}
	}
	approve := func(ctx context.Context, name, args string) (bool, error) {
		if prog == nil {
			return false, fmt.Errorf("UI not ready")
		}
		reply := make(chan bool, 1)
		prog.Send(tui.ApprovalRequestMsg{Name: name, Args: args, Reply: reply})
		select {
		case ok := <-reply:
			return ok, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}

	a := agent.New(agent.Config{
		Client:               client,
		Session:              sess,
		DataDir:              cfg.DataDir,
		Cwd:                  cfg.Cwd,
		SystemPrompt:         systemPrompt,
		Tools:                toolset,
		ContextWindow:        cfg.ContextWindow,
		DefaultContextWindow: cfg.DefaultContextWindow,
		Providers:            cfg.Providers,
		Provider:             cfg.Provider,
		Getenv:               os.Getenv,
		Ask:                  cfg.Ask,
		Approve:              approve,
		Emit:                 emit,
	})

	m := tui.NewModel(a, cfg.Cwd, initialNotice)
	p := tea.NewProgram(m, tea.WithAltScreen())
	prog = p
	m.SetProgram(p)
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "hare:", err)
		_ = a.Close()
		os.Exit(1)
	}
	_ = a.Close()
}
