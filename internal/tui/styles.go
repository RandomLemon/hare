package tui

import "github.com/charmbracelet/lipgloss"

var (
	styleUser       = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("39"))
	styleToolCall   = lipgloss.NewStyle().Foreground(lipgloss.Color("36"))
	styleError      = lipgloss.NewStyle().Foreground(lipgloss.Color("31"))
	styleDim        = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	styleReasoning  = lipgloss.NewStyle().Italic(true).Foreground(lipgloss.Color("241"))
	styleCompaction = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	styleHeader     = lipgloss.NewStyle().Bold(true)
	styleNotice     = lipgloss.NewStyle().Italic(true).Foreground(lipgloss.Color("240"))
)
