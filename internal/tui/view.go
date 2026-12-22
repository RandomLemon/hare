package tui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/RandomLemon/hare/internal/session"
	"github.com/charmbracelet/lipgloss"
)

func singleLineText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return s
}

func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func truncateRunesEllipsis(s string, n int) string {
	if n <= 0 {
		return "…"
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func wrapText(s string, width int) string {
	if width < 1 {
		width = 1
	}
	if s == "" {
		return ""
	}
	return lipgloss.NewStyle().Width(width).Render(s)
}

func renderTranscript(entries []session.Entry, liveText, liveReasoning, runningToolID, runningToolName string, toolProgress map[string]string, expanded bool, width int, notices []string) string {
	if width < 2 {
		width = 2
	}
	wrapWidth := width - 2

	var blocks []string
	for _, e := range entries {
		switch e.Type {
		case session.EntryUser:
			content := wrapText(e.Content, wrapWidth)
			blocks = append(blocks, styleUser.Render("› "+content))

		case session.EntryAssistant:
			var parts []string
			if e.Content != "" {
				parts = append(parts, wrapText(e.Content, wrapWidth))
			}
			for _, call := range e.ToolCalls {
				args := truncateRunesEllipsis(singleLineText(call.Args), 120)
				parts = append(parts, styleToolCall.Render("⚙ "+call.Name+" "+args))
			}
			if len(parts) > 0 {
				blocks = append(blocks, strings.Join(parts, "\n"))
			}

		case session.EntryTool:
			content := e.Content
			if content == "" {
				blocks = append(blocks, styleDim.Render("  │ (empty)"))
				break
			}
			lines := strings.Split(content, "\n")
			if strings.HasSuffix(content, "\n") {
				lines = lines[:len(lines)-1]
			}
			shown := lines
			var trailer string
			if !expanded && len(lines) > 3 {
				shown = lines[:3]
				trailer = fmt.Sprintf("… (+%d more lines, ctrl+o to expand)", len(lines)-3)
			}
			lineWidth := width - 4
			if lineWidth < 1 {
				lineWidth = 1
			}
			var outLines []string
			for _, ln := range shown {
				wrapped := wrapText(ln, lineWidth)
				for _, wl := range strings.Split(wrapped, "\n") {
					outLines = append(outLines, "  │ "+wl)
				}
			}
			body := strings.Join(outLines, "\n")
			if strings.HasPrefix(content, "error:") {
				body = styleError.Render(body)
			} else {
				body = styleDim.Render(body)
			}
			if trailer != "" {
				body += "\n" + styleDim.Render(trailer)
			}
			blocks = append(blocks, body)

		case session.EntryCompaction:
			header := fmt.Sprintf("── context compacted (%d chars) ──", utf8.RuneCountInString(e.Summary))
			block := styleCompaction.Render(header)
			if expanded && e.Summary != "" {
				lineWidth := width - 4
				if lineWidth < 1 {
					lineWidth = 1
				}
				wrapped := wrapText(e.Summary, lineWidth)
				var outLines []string
				for _, wl := range strings.Split(wrapped, "\n") {
					outLines = append(outLines, "  │ "+wl)
				}
				block += "\n" + styleCompaction.Render(strings.Join(outLines, "\n"))
			}
			blocks = append(blocks, block)
		}
	}

	if liveReasoning != "" {
		block := styleDim.Render("✻ thinking") + "\n" + styleReasoning.Render(wrapText(liveReasoning, wrapWidth))
		blocks = append(blocks, block)
	}
	if liveText != "" {
		blocks = append(blocks, wrapText(liveText, wrapWidth))
	}
	if runningToolName != "" {
		if progress := toolProgress[runningToolID]; progress != "" {
			lines := strings.Split(progress, "\n")
			if strings.HasSuffix(progress, "\n") {
				lines = lines[:len(lines)-1]
			}
			var parts []string
			if len(lines) > 8 {
				parts = append(parts, styleDim.Render(fmt.Sprintf("… (%d earlier lines)", len(lines)-8)))
				lines = lines[len(lines)-8:]
			}
			var outLines []string
			for _, ln := range lines {
				outLines = append(outLines, "  │ "+ln)
			}
			if len(outLines) > 0 {
				parts = append(parts, styleDim.Render(strings.Join(outLines, "\n")))
			}
			if len(parts) > 0 {
				blocks = append(blocks, strings.Join(parts, "\n"))
			}
		}
	}

	for _, notice := range notices {
		wrapped := wrapText(notice, wrapWidth)
		if strings.HasPrefix(notice, "error:") {
			blocks = append(blocks, styleError.Render(wrapped))
		} else {
			blocks = append(blocks, styleNotice.Render(wrapped))
		}
	}

	if len(blocks) == 0 {
		return styleDim.Render("hare - minimal coding agent\nType a message and press enter. /help lists commands.")
	}
	return strings.Join(blocks, "\n\n")
}

// View renders the full-screen TUI.
func (m *Model) View() string {
	if m.width < 20 || m.height < 8 {
		return "terminal too small"
	}

	modelLabel := m.agent.Model()
	if p := m.agent.Provider(); p != "" {
		modelLabel = p + "/" + modelLabel
	}
	header := fmt.Sprintf("hare  %s  session %s  %s", modelLabel, m.sessionID, m.statusText())
	header = styleHeader.Render(truncateRunes(header, m.width))

	var bottom string
	switch {
	case m.picker != nil:
		bottom = m.renderPicker()
	case m.approval != nil:
		args := truncateRunesEllipsis(singleLineText(m.approval.args), 100)
		line1 := fmt.Sprintf("allow %s %s?", m.approval.name, args)
		line2 := "[y] allow   [n] deny   (esc = deny)"
		bottom = line1 + "\n" + line2 + "\n"
	default:
		bottom = m.editor.View()
	}

	footer := "enter send · ctrl+j newline · ctrl+o tools · esc abort · ctrl+c quit"
	if m.tokensIn != 0 || m.tokensOut != 0 {
		footer += fmt.Sprintf("  ↑%d ↓%d", m.tokensIn, m.tokensOut)
	}
	footer = styleDim.Render(truncateRunes(footer, m.width))

	return strings.Join([]string{header, m.viewport.View(), bottom, footer}, "\n")
}

func (m *Model) statusText() string {
	switch m.state {
	case stateApproving:
		return "confirm?"
	case statePicker:
		if m.picker != nil {
			return m.picker.title
		}
		return ""
	case stateRunning:
		if m.compacting {
			return "compacting…"
		}
		if m.runningToolName != "" {
			return "running " + m.runningToolName + "…"
		}
		return "working…"
	default:
		return "ready"
	}
}

func (m *Model) renderPicker() string {
	p := m.picker
	lines := []string{styleHeader.Render(truncateRunes(p.title, m.width))}
	n := len(p.labels)
	start := p.cursor - 4
	maxStart := n - 8
	if maxStart < 0 {
		maxStart = 0
	}
	if start < 0 {
		start = 0
	}
	if start > maxStart {
		start = maxStart
	}
	end := start + 8
	if end > n {
		end = n
	}
	for i := start; i < end; i++ {
		prefix := "  "
		if i == p.cursor {
			prefix = "> "
		}
		lines = append(lines, prefix+truncateRunes(p.labels[i], m.width-2))
	}
	return strings.Join(lines, "\n")
}
