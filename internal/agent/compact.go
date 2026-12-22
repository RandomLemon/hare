package agent

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/RandomLemon/hare/internal/llm"
	"github.com/RandomLemon/hare/internal/session"
)

const (
	compactSystemPrompt = "You summarize coding-agent conversations so work can continue in a fresh context. Output only the summary, in plain text."
	compactUserPrompt   = "Summarize the conversation so far so that work can continue from this point. Include the user's goal and constraints, key findings and decisions, files read or changed, the current state of the work, and concrete next steps. Be concise and specific."
)

// Compact summarizes the current branch into a compaction entry. It returns
// false when there is nothing new to compact.
func (a *Agent) Compact(ctx context.Context) (bool, error) {
	return a.compact(ctx)
}

func (a *Agent) compact(ctx context.Context) (bool, error) {
	branch := a.session.Branch()
	if len(branch) == 0 || branch[len(branch)-1].Type == session.EntryCompaction {
		return false, nil
	}
	a.emitEvent(Event{Type: EventCompactionStart})

	msgs := a.contextMessages()
	msgs[0].Content = compactSystemPrompt
	msgs = append(msgs, llm.Message{Role: "user", Content: compactUserPrompt})

	summary, err := a.client.Complete(ctx, msgs)
	if err != nil {
		return false, err
	}
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return false, errors.New("empty compaction summary")
	}
	if _, err := a.appendEntry(session.Entry{
		Type:    session.EntryCompaction,
		Summary: summary,
	}); err != nil {
		return false, err
	}
	return true, nil
}

func estimateText(s string) float64 {
	var total float64
	for _, r := range s {
		if r < 128 {
			total += 0.25
		} else {
			total += 1
		}
	}
	return total
}

func (a *Agent) estimateTokens(msgs []llm.Message) int {
	var total float64
	for _, m := range msgs {
		total += 4 + estimateText(m.Content)
		for _, call := range m.ToolCalls {
			total += estimateText(call.Name) + estimateText(call.Args)
		}
	}
	if defsJSON, err := json.Marshal(a.toolDefs()); err == nil {
		total += estimateText(string(defsJSON))
	}
	return int(math.Ceil(total))
}
