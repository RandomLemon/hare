package tui

import (
	"context"
	"errors"
	"strings"

	"github.com/RandomLemon/hare/internal/agent"
	"github.com/RandomLemon/hare/internal/session"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
)

type state int

const (
	stateIdle state = iota
	stateRunning
	stateApproving
	statePicker
)

type pickerKind int

const (
	pickerSessions pickerKind = iota
	pickerTree
)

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

// AgentEventMsg wraps an agent event for delivery to the TUI.
type AgentEventMsg struct{ Event agent.Event }

// ApprovalRequestMsg asks the TUI to approve a tool call.
type ApprovalRequestMsg struct {
	Name  string
	Args  string
	Reply chan bool
}

type workerDoneMsg struct{ err error }
type noticeMsg struct{ text string }

// Model is the Bubble Tea model for the hare TUI.
type Model struct {
	agent           *agent.Agent
	program         *tea.Program
	cwd             string
	width           int
	height          int
	viewport        viewport.Model
	editor          textarea.Model
	sessionID       string
	entries         []session.Entry // active branch, in root->leaf order
	state           state
	cancel          context.CancelFunc
	liveText        string
	liveReasoning   string
	toolProgress    map[string]string // toolCallID -> accumulated output (capped to last 16 KiB)
	runningToolID   string
	runningToolName string
	compacting      bool
	expanded        bool // ctrl+o: expand tool output and compaction summary
	picker          *pickerState
	approval        *approvalState
	history         []string
	histIdx         int // -1 when not browsing
	notices         []string
	tokensIn        int
	tokensOut       int
}

// NewModel creates the initial TUI model.
func NewModel(a *agent.Agent, cwd, initialNotice string) *Model {
	ed := textarea.New()
	ed.SetHeight(3)
	ed.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("ctrl+j"))
	ed.Focus()

	m := &Model{
		agent:        a,
		cwd:          cwd,
		viewport:     viewport.New(0, 0),
		editor:       ed,
		sessionID:    a.SessionID(),
		entries:      a.Branch(),
		state:        stateIdle,
		toolProgress: map[string]string{},
		histIdx:      -1,
	}
	if initialNotice != "" {
		m.notices = []string{initialNotice}
	}
	return m
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd { return nil }

// SetProgram stores the Bubble Tea program used for async worker messages.
func (m *Model) SetProgram(p *tea.Program) { m.program = p }

func (m *Model) startWorker(fn func(ctx context.Context) error) {
	m.state = stateRunning
	m.liveText = ""
	m.liveReasoning = ""
	m.toolProgress = map[string]string{}
	m.runningToolID = ""
	m.runningToolName = ""
	m.compacting = false
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	go func() {
		err := fn(ctx)
		if m.program != nil {
			m.program.Send(workerDoneMsg{err: err})
		}
	}()
	m.refresh()
}

func (m *Model) submit() tea.Cmd {
	text := strings.TrimSpace(m.editor.Value())
	if text == "" {
		return nil
	}
	m.editor.Reset()
	m.editor.CursorEnd()
	m.histIdx = -1
	if len(m.history) == 0 || m.history[len(m.history)-1] != text {
		m.history = append(m.history, text)
	}
	m.notices = nil
	if strings.HasPrefix(text, "/") {
		return m.runCommand(text)
	}
	m.startWorker(func(ctx context.Context) error {
		return m.agent.RunTurn(ctx, text)
	})
	return nil
}

func (m *Model) bottomHeight() int {
	if m.picker != nil {
		n := len(m.picker.labels)
		if n > 8 {
			n = 8
		}
		return 1 + n
	}
	return 3
}

func (m *Model) refresh() {
	m.viewport.Width = m.width
	h := m.height - 1 - 1 - m.bottomHeight()
	if h < 1 {
		h = 1
	}
	m.viewport.Height = h
	content := renderTranscript(
		m.entries,
		m.liveText,
		m.liveReasoning,
		m.runningToolID,
		m.runningToolName,
		m.toolProgress,
		m.expanded,
		m.width,
		m.notices,
	)
	m.viewport.SetContent(content)
	m.viewport.GotoBottom()
}

func (m *Model) answerApproval(allow bool) {
	if m.approval != nil && m.approval.reply != nil {
		select {
		case m.approval.reply <- allow:
		default:
		}
	}
	m.approval = nil
	m.state = stateRunning
}

func (m *Model) updatePicker(key string) (tea.Model, tea.Cmd) {
	p := m.picker
	if p == nil {
		m.state = stateIdle
		return m, nil
	}
	n := len(p.labels)
	switch key {
	case "up", "k":
		if p.cursor > 0 {
			p.cursor--
		}
		m.refresh()
	case "down", "j":
		if p.cursor < n-1 {
			p.cursor++
		}
		m.refresh()
	case "pgup":
		p.cursor -= 8
		if p.cursor < 0 {
			p.cursor = 0
		}
		m.refresh()
	case "pgdown":
		p.cursor += 8
		if p.cursor > n-1 {
			p.cursor = n - 1
		}
		if p.cursor < 0 {
			p.cursor = 0
		}
		m.refresh()
	case "esc":
		m.picker = nil
		m.state = stateIdle
		m.refresh()
	case "enter":
		if len(p.ids) == 0 {
			m.picker = nil
			m.state = stateIdle
			m.refresh()
			return m, nil
		}
		cursor := p.cursor
		if cursor < 0 {
			cursor = 0
		}
		if cursor >= len(p.ids) {
			cursor = len(p.ids) - 1
		}
		id := p.ids[cursor]
		kind := p.kind
		m.picker = nil
		m.state = stateIdle
		switch kind {
		case pickerSessions:
			if err := m.agent.LoadSession(id); err != nil {
				m.notices = append(m.notices, "error: "+err.Error())
			} else {
				m.sessionID = m.agent.SessionID()
				m.entries = m.agent.Branch()
				m.notices = nil
				m.liveText = ""
				m.liveReasoning = ""
				m.toolProgress = map[string]string{}
				m.runningToolID = ""
				m.runningToolName = ""
			}
		case pickerTree:
			if err := m.agent.SetLeaf(id); err != nil {
				m.notices = append(m.notices, "error: "+err.Error())
			} else {
				m.entries = m.agent.Branch()
			}
		}
		m.refresh()
	}
	return m, nil
}

func (m *Model) handleAgentEvent(ev agent.Event) {
	switch ev.Type {
	case agent.EventEntry:
		if ev.Entry == nil {
			return
		}
		m.entries = append(m.entries, *ev.Entry)
		switch ev.Entry.Type {
		case session.EntryAssistant:
			m.liveText = ""
			m.liveReasoning = ""
		case session.EntryTool:
			delete(m.toolProgress, ev.Entry.ToolCallID)
			m.runningToolID = ""
			m.runningToolName = ""
		case session.EntryCompaction:
			m.compacting = false
		}
	case agent.EventTextDelta:
		m.liveText += ev.Delta
	case agent.EventReasoningDelta:
		m.liveReasoning += ev.Delta
	case agent.EventToolStart:
		m.runningToolID = ev.ToolCallID
		m.runningToolName = ev.ToolName
	case agent.EventToolProgress:
		s := m.toolProgress[ev.ToolCallID] + ev.Chunk
		if len(s) > 16384 {
			s = s[len(s)-16384:]
		}
		m.toolProgress[ev.ToolCallID] = s
	case agent.EventCompactionStart:
		m.compacting = true
	case agent.EventUsage:
		if ev.Usage != nil {
			m.tokensIn += ev.Usage.PromptTokens
			m.tokensOut += ev.Usage.CompletionTokens
		}
	case agent.EventNotice:
		m.notices = append(m.notices, ev.Text)
	}
}

func (m *Model) handleWorkerDone(msg workerDoneMsg) {
	m.state = stateIdle
	m.cancel = nil
	m.liveText = ""
	m.liveReasoning = ""
	m.toolProgress = map[string]string{}
	m.runningToolID = ""
	m.runningToolName = ""
	m.compacting = false
	m.approval = nil
	if msg.err != nil {
		if errors.Is(msg.err, context.Canceled) {
			m.notices = append(m.notices, "aborted")
		} else {
			m.notices = append(m.notices, "error: "+msg.err.Error())
		}
	}
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if keyMsg, ok := msg.(tea.KeyMsg); ok && keyMsg.String() == "ctrl+c" {
		if m.cancel != nil {
			m.cancel()
		}
		return m, tea.Quit
	}

	switch msg := msg.(type) {
	case AgentEventMsg:
		m.handleAgentEvent(msg.Event)
		m.refresh()
		return m, nil
	case ApprovalRequestMsg:
		m.approval = &approvalState{name: msg.Name, args: msg.Args, reply: msg.Reply}
		m.state = stateApproving
		m.refresh()
		return m, nil
	case workerDoneMsg:
		m.handleWorkerDone(msg)
		m.refresh()
		return m, nil
	case noticeMsg:
		m.notices = append(m.notices, msg.text)
		m.refresh()
		return m, nil
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.editor.SetWidth(m.width)
		m.refresh()
		return m, nil
	}

	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	key := keyMsg.String()

	switch m.state {
	case stateApproving:
		switch key {
		case "y", "Y":
			m.answerApproval(true)
			m.refresh()
		case "n", "N", "esc":
			m.answerApproval(false)
			m.refresh()
		}
		return m, nil

	case statePicker:
		return m.updatePicker(key)

	case stateRunning:
		switch key {
		case "esc":
			if m.cancel != nil {
				m.cancel()
			}
		case "pgup", "pgdown":
			var cmd tea.Cmd
			m.viewport, cmd = m.viewport.Update(keyMsg)
			return m, cmd
		case "ctrl+o":
			m.expanded = !m.expanded
			m.refresh()
		}
		return m, nil

	case stateIdle:
		switch key {
		case "ctrl+o":
			m.expanded = !m.expanded
			m.refresh()
			return m, nil
		case "pgup", "pgdown":
			var cmd tea.Cmd
			m.viewport, cmd = m.viewport.Update(keyMsg)
			return m, cmd
		case "enter":
			cmd := m.submit()
			m.refresh()
			return m, cmd
		case "up":
			if m.histIdx >= 0 {
				if m.histIdx > 0 {
					m.histIdx--
				}
				m.editor.SetValue(m.history[m.histIdx])
				m.editor.CursorEnd()
				return m, nil
			}
			if strings.TrimSpace(m.editor.Value()) == "" && len(m.history) > 0 {
				m.histIdx = len(m.history) - 1
				m.editor.SetValue(m.history[m.histIdx])
				m.editor.CursorEnd()
				return m, nil
			}
		case "down":
			if m.histIdx >= 0 {
				if m.histIdx >= len(m.history)-1 {
					m.histIdx = -1
					m.editor.SetValue("")
				} else {
					m.histIdx++
					m.editor.SetValue(m.history[m.histIdx])
				}
				m.editor.CursorEnd()
				return m, nil
			}
		}
		m.histIdx = -1
		var cmd tea.Cmd
		m.editor, cmd = m.editor.Update(keyMsg)
		return m, cmd
	}
	return m, nil
}
