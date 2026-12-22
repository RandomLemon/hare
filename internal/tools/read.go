package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

type readArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

type readTool struct{ workspace string }

func (t *readTool) Name() string { return "read" }

func (t *readTool) Description() string {
	return "Read a text file from the workspace. Returns numbered lines. Use offset and limit to page through large files."
}

func (t *readTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"offset":{"type":"integer","description":"1-based line number to start reading from (default 1)"},"limit":{"type":"integer","description":"maximum number of lines to read (default 1000)"}},"required":["path"]}`)
}

func (t *readTool) Execute(_ context.Context, args json.RawMessage, _ func(string)) (string, error) {
	var a readArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	resolved, err := resolve(t.workspace, a.Path)
	if err != nil {
		return "", err
	}
	if a.Offset < 0 || a.Limit < 0 {
		return "", fmt.Errorf("offset/limit must be >= 1")
	}
	offset := a.Offset
	if offset == 0 {
		offset = 1
	}
	limit := a.Limit
	if limit == 0 {
		limit = 1000
	}

	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("%s is a directory", resolved)
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return "", err
	}
	head := data
	if len(head) > 8192 {
		head = head[:8192]
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return "", fmt.Errorf("binary file: %s (%d bytes)", resolved, len(data))
	}
	if len(data) == 0 {
		return fmt.Sprintf("empty file: %s", resolved), nil
	}

	text := string(data)
	lines := strings.Split(text, "\n")
	if strings.HasSuffix(text, "\n") {
		lines = lines[:len(lines)-1]
	}
	if offset > len(lines) {
		return "", fmt.Errorf("offset %d is past end of file (%d lines)", offset, len(lines))
	}

	const maxOutput = 65536
	var b strings.Builder
	lastShown := offset - 1
	end := offset - 1 + limit
	if end > len(lines) {
		end = len(lines)
	}
	for i := offset - 1; i < end; i++ {
		formatted := fmt.Sprintf("%6d\t%s\n", i+1, lines[i])
		if b.Len()+len(formatted) > maxOutput {
			break
		}
		b.WriteString(formatted)
		lastShown = i + 1
	}
	if lastShown < len(lines) {
		fmt.Fprintf(&b, "[showing lines %d-%d of %d; use offset=%d to continue]", offset, lastShown, len(lines), lastShown+1)
	}
	return b.String(), nil
}
