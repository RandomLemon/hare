package prompt

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const basePrompt = `You are hare, a coding agent working in the repository at <cwd>.

Use the provided tools to inspect and change the workspace:
- read: read a file with line numbers; use offset and limit for large files.
- edit: replace an exact, unique string in an existing file; read the file first.
- write: create or overwrite a file; parent directories are created automatically.
- bash: run a bash command in the working directory and return its output and exit code.

Rules:
- Make minimal, focused changes that match the existing code style.
- Verify your work with bash (tests, builds) when possible.
- When a tool returns an error, read it and adjust; do not repeat the same failing call.
- Keep replies concise and end with a short summary of what you changed.`

// Build returns the system prompt for cwd, with any AGENTS.md files found by
// walking from the filesystem root down to cwd appended in that order.
func Build(cwd string) (string, error) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return "", err
	}
	type agentsFile struct {
		path    string
		content string
	}
	var found []agentsFile
	dir := abs
	for {
		p := filepath.Join(dir, "AGENTS.md")
		content, err := os.ReadFile(p)
		if err == nil {
			found = append(found, agentsFile{path: p, content: string(content)})
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("prompt: read %s: %w", p, err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}

	var b strings.Builder
	b.WriteString(strings.ReplaceAll(basePrompt, "<cwd>", abs))
	for i := len(found) - 1; i >= 0; i-- {
		b.WriteString("\n\n# AGENTS.md (")
		b.WriteString(found[i].path)
		b.WriteString(")\n")
		b.WriteString(found[i].content)
	}
	return b.String(), nil
}
