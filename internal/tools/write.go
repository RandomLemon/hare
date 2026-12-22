package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type writeArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

type writeTool struct{ workspace string }

func (t *writeTool) Name() string { return "write" }

func (t *writeTool) Description() string {
	return "Create or overwrite a file with the given content. Creates parent directories as needed."
}

func (t *writeTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}},"required":["path"]}`)
}

func (t *writeTool) Execute(_ context.Context, args json.RawMessage, _ func(string)) (string, error) {
	var a writeArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	resolved, err := resolve(t.workspace, a.Path)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(resolved); err == nil && info.IsDir() {
		return "", fmt.Errorf("is a directory: %s", resolved)
	}
	if err := os.MkdirAll(filepath.Dir(resolved), 0o755); err != nil {
		return "", fmt.Errorf("write %s: %w", resolved, err)
	}
	if err := os.WriteFile(resolved, []byte(a.Content), 0o644); err != nil {
		return "", fmt.Errorf("write %s: %w", resolved, err)
	}
	return fmt.Sprintf("wrote %d bytes to %s", len(a.Content), resolved), nil
}
