package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildBaseOnly(t *testing.T) {
	dir := t.TempDir()
	got, err := Build(dir)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(basePrompt, "<cwd>", abs)
	if got != want {
		t.Fatalf("Build = %q, want %q", got, want)
	}
	if !strings.Contains(got, "You are hare, a coding agent working in the repository at "+abs+".") {
		t.Fatalf("base prompt missing abs cwd: %q", got)
	}
}

func TestBuildIncludesAgentsFilesRootToCwd(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "parent")
	child := filepath.Join(parent, "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	parentFile := filepath.Join(parent, "AGENTS.md")
	childFile := filepath.Join(child, "AGENTS.md")
	if err := os.WriteFile(parentFile, []byte("parent rules"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(childFile, []byte("child rules"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := Build(child)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	base := strings.ReplaceAll(basePrompt, "<cwd>", child)
	if !strings.HasPrefix(got, base) {
		t.Fatalf("prompt does not start with base prompt: %q", got)
	}
	parentSection := "\n\n# AGENTS.md (" + parentFile + ")\nparent rules"
	childSection := "\n\n# AGENTS.md (" + childFile + ")\nchild rules"
	pi := strings.Index(got, parentSection)
	ci := strings.Index(got, childSection)
	if pi < 0 || ci < 0 {
		t.Fatalf("missing sections: parent=%d child=%d in %q", pi, ci, got)
	}
	if pi < len(base) {
		t.Fatalf("parent section overlaps base prompt")
	}
	if ci <= pi {
		t.Fatalf("child section (%d) should appear after parent section (%d)", ci, pi)
	}
	if got[len(base):pi] != "" {
		t.Fatalf("unexpected content between base and parent section: %q", got[len(base):pi])
	}
}

func TestBuildReadError(t *testing.T) {
	root := t.TempDir()
	// AGENTS.md as a directory exists but cannot be read as a file.
	if err := os.Mkdir(filepath.Join(root, "AGENTS.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Build(root)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.HasPrefix(err.Error(), "prompt: read "+filepath.Join(root, "AGENTS.md")+": ") {
		t.Fatalf("unexpected error: %v", err)
	}
}
