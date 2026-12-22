package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

type editArgs struct {
	Path    string `json:"path"`
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

type editTool struct{ workspace string }

func (t *editTool) Name() string { return "edit" }

func (t *editTool) Description() string {
	return "Replace one exact occurrence of oldText with newText in an existing file. oldText must match exactly once."
}

func (t *editTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"oldText":{"type":"string"},"newText":{"type":"string"}},"required":["path","oldText"]}`)
}

func (t *editTool) Execute(_ context.Context, args json.RawMessage, _ func(string)) (string, error) {
	var a editArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	resolved, err := resolve(t.workspace, a.Path)
	if err != nil {
		return "", err
	}
	if a.OldText == "" {
		return "", fmt.Errorf("oldText must not be empty")
	}
	content, err := os.ReadFile(resolved)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", resolved, err)
	}
	n := strings.Count(string(content), a.OldText)
	if n == 0 {
		return "", fmt.Errorf("oldText not found in %s", resolved)
	}
	if n > 1 {
		return "", fmt.Errorf("oldText occurs %d times in %s; include more context so it matches exactly once", n, resolved)
	}
	updated := strings.Replace(string(content), a.OldText, a.NewText, 1)
	if err := os.WriteFile(resolved, []byte(updated), 0o644); err != nil {
		return "", fmt.Errorf("write %s: %w", resolved, err)
	}
	return fmt.Sprintf("edited %s", resolved), nil
}
