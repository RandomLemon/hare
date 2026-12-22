package tui

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/RandomLemon/hare/internal/session"
	tea "github.com/charmbracelet/bubbletea"
)

func splitCommand(text string) (word, arg string) {
	s := strings.TrimSpace(text)
	idx := strings.IndexFunc(s, unicode.IsSpace)
	if idx < 0 {
		return strings.ToLower(s), ""
	}
	return strings.ToLower(s[:idx]), strings.TrimSpace(s[idx:])
}

func preview50(s string) string {
	s = singleLineText(s)
	r := []rune(s)
	if len(r) > 50 {
		return string(r[:50]) + "…"
	}
	return s
}

func (m *Model) runCommand(text string) tea.Cmd {
	word, arg := splitCommand(text)
	switch word {
	case "/help":
		m.notices = append(m.notices, "Commands: /help /new /resume /tree /compact /model [name] /provider [name] /quit\nKeys: enter send, ctrl+j newline, ctrl+o expand tools, pgup/pgdn scroll, esc abort/cancel, ctrl+c quit")

	case "/new":
		id, err := m.agent.NewSession()
		if err != nil {
			m.notices = append(m.notices, "error: "+err.Error())
		} else {
			m.sessionID = id
			m.entries = m.agent.Branch()
			m.notices = nil
			m.liveText = ""
			m.liveReasoning = ""
			m.toolProgress = map[string]string{}
			m.runningToolID = ""
			m.runningToolName = ""
		}

	case "/resume":
		sums, err := m.agent.ListSessions()
		if err != nil {
			m.notices = append(m.notices, "error: "+err.Error())
			break
		}
		if len(sums) == 0 {
			m.notices = append(m.notices, "no saved sessions")
			break
		}
		labels := make([]string, len(sums))
		ids := make([]string, len(sums))
		cursor := 0
		for i, sum := range sums {
			ids[i] = sum.ID
			label := fmt.Sprintf("%s  %d entries  %s", sum.ID, sum.EntryCount, sum.FirstUserPreview)
			if sum.ID == m.sessionID {
				label = "[current] " + label
				cursor = i
			}
			labels[i] = label
		}
		m.picker = &pickerState{
			kind:   pickerSessions,
			title:  "Resume session  (up/down move, enter select, esc cancel)",
			labels: labels,
			ids:    ids,
			cursor: cursor,
		}
		m.state = statePicker

	case "/tree":
		all := m.agent.Entries()
		if len(all) == 0 {
			m.notices = append(m.notices, "no entries to show")
			break
		}
		leaf := m.agent.LeafID()
		labels := make([]string, len(all))
		ids := make([]string, len(all))
		cursor := 0
		for i, e := range all {
			ids[i] = e.ID
			prefix := "  "
			if e.ID == leaf {
				prefix = "* "
				cursor = i
			}
			var text string
			switch e.Type {
			case session.EntryTool:
				text = e.ToolName + ": " + e.Content
			case session.EntryCompaction:
				text = e.Summary
			default:
				text = e.Content
			}
			labels[i] = fmt.Sprintf("%s%s  %s  %s", prefix, e.ID, string(e.Type), preview50(text))
		}
		m.picker = &pickerState{
			kind:   pickerTree,
			title:  "Session tree  (up/down move, enter select, esc cancel)",
			labels: labels,
			ids:    ids,
			cursor: cursor,
		}
		m.state = statePicker

	case "/compact":
		m.startWorker(func(ctx context.Context) error {
			ok, err := m.agent.Compact(ctx)
			if err == nil && !ok && m.program != nil {
				m.program.Send(noticeMsg{text: "nothing to compact"})
			}
			return err
		})

	case "/model":
		if arg == "" {
			m.notices = append(m.notices, "model: "+m.agent.Model())
		} else {
			m.agent.SetModel(arg)
		}

	case "/provider":
		if arg == "" {
			cur := m.agent.Provider()
			if cur == "" {
				cur = "none"
			}
			names := m.agent.ProviderNames()
			if len(names) == 0 {
				m.notices = append(m.notices, "provider: "+cur+" (no providers configured)")
			} else {
				m.notices = append(m.notices, fmt.Sprintf("provider: %s (available: %s)", cur, strings.Join(names, ", ")))
			}
		} else {
			if err := m.agent.SetProvider(arg); err != nil {
				m.notices = append(m.notices, "error: "+err.Error())
			}
		}

	case "/quit":
		return tea.Quit

	default:
		m.notices = append(m.notices, fmt.Sprintf("unknown command: %s (try /help)", word))
	}
	return nil
}
