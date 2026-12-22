package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
)

// Tool is a capability exposed to the model.
type Tool interface {
	Name() string
	Description() string
	Parameters() json.RawMessage // JSON Schema object
	// Execute runs the tool. progress receives incremental output chunks for
	// streaming display (only bash emits any).
	Execute(ctx context.Context, args json.RawMessage, progress func(chunk string)) (string, error)
}

// All returns the built-in tools rooted at workspace in canonical order.
func All(workspace string) []Tool {
	return []Tool{
		&readTool{workspace: workspace},
		&writeTool{workspace: workspace},
		&editTool{workspace: workspace},
		&bashTool{workspace: workspace},
	}
}

func resolve(workspace, p string) (string, error) {
	if p == "" {
		return "", errors.New("path is required")
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p), nil
	}
	return filepath.Join(workspace, p), nil
}

func decodeArgs(args json.RawMessage, v any) error {
	if err := json.Unmarshal(args, v); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}
