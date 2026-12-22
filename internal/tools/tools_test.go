package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func toolByName(t *testing.T, workspace, name string) Tool {
	t.Helper()
	for _, tool := range All(workspace) {
		if tool.Name() == name {
			return tool
		}
	}
	t.Fatalf("tool %q not found", name)
	return nil
}

func jsonArgs(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	return b
}

func TestAllToolsExposeMetadata(t *testing.T) {
	all := All("/tmp/ws")
	names := make([]string, len(all))
	for i, tool := range all {
		names[i] = tool.Name()
		if tool.Description() == "" {
			t.Errorf("tool %s has empty description", tool.Name())
		}
		var schema map[string]any
		if err := json.Unmarshal(tool.Parameters(), &schema); err != nil {
			t.Errorf("tool %s schema invalid: %v", tool.Name(), err)
			continue
		}
		if schema["type"] != "object" {
			t.Errorf("tool %s schema type = %v", tool.Name(), schema["type"])
		}
	}
	want := []string{"read", "write", "edit", "bash"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("tools = %v, want %v", names, want)
	}
}

func TestReadBasicNumberingAndPaging(t *testing.T) {
	ws := t.TempDir()
	file := filepath.Join(ws, "f.txt")
	if err := os.WriteFile(file, []byte("alpha\nbeta\ngamma\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	read := toolByName(t, ws, "read")
	ctx := context.Background()

	out, err := read.Execute(ctx, jsonArgs(t, map[string]any{"path": "f.txt"}), nil)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	want := "     1\talpha\n     2\tbeta\n     3\tgamma\n"
	if out != want {
		t.Fatalf("read output = %q, want %q", out, want)
	}

	// Offset and limit with trailer.
	out, err = read.Execute(ctx, jsonArgs(t, map[string]any{"path": "f.txt", "offset": 2, "limit": 1}), nil)
	if err != nil {
		t.Fatalf("read paged: %v", err)
	}
	want = "     2\tbeta\n[showing lines 2-2 of 3; use offset=3 to continue]"
	if out != want {
		t.Fatalf("paged output = %q, want %q", out, want)
	}

	// Last page has no trailer.
	out, err = read.Execute(ctx, jsonArgs(t, map[string]any{"path": "f.txt", "offset": 3, "limit": 5}), nil)
	if err != nil {
		t.Fatalf("read last: %v", err)
	}
	if out != "     3\tgamma\n" {
		t.Fatalf("last page = %q", out)
	}

	// File without trailing newline.
	noNL := filepath.Join(ws, "nonl.txt")
	if err := os.WriteFile(noNL, []byte("one\ntwo"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = read.Execute(ctx, jsonArgs(t, map[string]any{"path": "nonl.txt"}), nil)
	if err != nil {
		t.Fatalf("read nonl: %v", err)
	}
	if out != "     1\tone\n     2\ttwo\n" {
		t.Fatalf("nonl output = %q", out)
	}
}

func TestReadOffsetLimitValidation(t *testing.T) {
	ws := t.TempDir()
	file := filepath.Join(ws, "f.txt")
	if err := os.WriteFile(file, []byte("a\nb\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	read := toolByName(t, ws, "read")
	ctx := context.Background()

	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"empty path", map[string]any{}, "path is required"},
		{"negative offset", map[string]any{"path": "f.txt", "offset": -1}, "offset/limit must be >= 1"},
		{"negative limit", map[string]any{"path": "f.txt", "limit": -5}, "offset/limit must be >= 1"},
		{"past end", map[string]any{"path": "f.txt", "offset": 3}, "offset 3 is past end of file (2 lines)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := read.Execute(ctx, jsonArgs(t, tc.args), nil)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
	if _, err := read.Execute(ctx, json.RawMessage("{"), nil); err == nil || !strings.HasPrefix(err.Error(), "invalid arguments: ") {
		t.Fatalf("invalid args err = %v", err)
	}
}

func TestReadBinaryEmptyDirectoryAndAbsolute(t *testing.T) {
	ws := t.TempDir()
	read := toolByName(t, ws, "read")
	ctx := context.Background()

	bin := filepath.Join(ws, "bin.dat")
	if err := os.WriteFile(bin, []byte("a\x00b"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := read.Execute(ctx, jsonArgs(t, map[string]any{"path": "bin.dat"}), nil)
	want := fmt.Sprintf("binary file: %s (3 bytes)", bin)
	if err == nil || err.Error() != want {
		t.Fatalf("binary err = %v, want %q", err, want)
	}

	empty := filepath.Join(ws, "empty.txt")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := read.Execute(ctx, jsonArgs(t, map[string]any{"path": "empty.txt"}), nil)
	if err != nil || out != "empty file: "+empty {
		t.Fatalf("empty = %q, %v", out, err)
	}

	_, err = read.Execute(ctx, jsonArgs(t, map[string]any{"path": "."}), nil)
	if err == nil || err.Error() != ws+" is a directory" {
		t.Fatalf("dir err = %v", err)
	}

	_, err = read.Execute(ctx, jsonArgs(t, map[string]any{"path": "missing.txt"}), nil)
	if err == nil {
		t.Fatal("expected error for missing file")
	}

	// Absolute path outside workspace is allowed.
	otherDir := t.TempDir()
	other := filepath.Join(otherDir, "abs.txt")
	if err := os.WriteFile(other, []byte("abs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = read.Execute(ctx, jsonArgs(t, map[string]any{"path": other}), nil)
	if err != nil || out != "     1\tabs\n" {
		t.Fatalf("absolute read = %q, %v", out, err)
	}
}

func TestReadOutputCap(t *testing.T) {
	ws := t.TempDir()
	var b strings.Builder
	line := strings.Repeat("x", 100)
	for i := range 10000 {
		b.WriteString(line)
		b.WriteString(fmt.Sprintf("-%d\n", i+1))
	}
	if err := os.WriteFile(filepath.Join(ws, "big.txt"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	read := toolByName(t, ws, "read")
	out, err := read.Execute(context.Background(), jsonArgs(t, map[string]any{"path": "big.txt"}), nil)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	marker := "[showing lines 1-"
	idx := strings.Index(out, marker)
	if idx < 0 {
		t.Fatalf("missing trailer in output of len %d", len(out))
	}
	if idx > 65536 {
		t.Fatalf("numbered lines exceed cap: %d", idx)
	}
	trailer := out[idx:]
	if !strings.HasSuffix(trailer, " to continue]") || !strings.Contains(trailer, " of 10000; use offset=") {
		t.Fatalf("trailer = %q", trailer)
	}
	var first, last int
	if _, err := fmt.Sscanf(trailer, "[showing lines %d-%d of 10000; use offset=", &first, &last); err != nil {
		t.Fatalf("parse trailer %q: %v", trailer, err)
	}
	if first != 1 || last <= 0 || last >= 10000 {
		t.Fatalf("trailer bounds first=%d last=%d", first, last)
	}
	if !strings.HasSuffix(out[:idx], fmt.Sprintf("%6d\t%s-%d\n", last, line, last)) {
		t.Fatalf("output does not end with line %d", last)
	}
	// Continue from where the trailer points.
	nextOut, err := read.Execute(context.Background(), jsonArgs(t, map[string]any{"path": "big.txt", "offset": last + 1, "limit": 1}), nil)
	if err != nil {
		t.Fatalf("continue read: %v", err)
	}
	if !strings.HasPrefix(nextOut, fmt.Sprintf("%6d\t%s-%d\n", last+1, line, last+1)) {
		t.Fatalf("continue output starts with %q", nextOut[:min(len(nextOut), 120)])
	}
}

func TestWrite(t *testing.T) {
	ws := t.TempDir()
	write := toolByName(t, ws, "write")
	ctx := context.Background()

	out, err := write.Execute(ctx, jsonArgs(t, map[string]any{"path": "dir/sub/new.txt", "content": "héllo"}), nil)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	abs := filepath.Join(ws, "dir/sub/new.txt")
	if out != fmt.Sprintf("wrote 6 bytes to %s", abs) {
		t.Fatalf("out = %q", out)
	}
	data, err := os.ReadFile(abs)
	if err != nil || string(data) != "héllo" {
		t.Fatalf("file = %q, %v", data, err)
	}

	// Overwrite with absent content (empty file).
	out, err = write.Execute(ctx, jsonArgs(t, map[string]any{"path": "dir/sub/new.txt"}), nil)
	if err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	if out != fmt.Sprintf("wrote 0 bytes to %s", abs) {
		t.Fatalf("overwrite out = %q", out)
	}
	if data, err := os.ReadFile(abs); err != nil || len(data) != 0 {
		t.Fatalf("overwritten file = %q, %v", data, err)
	}

	if _, err := write.Execute(ctx, jsonArgs(t, map[string]any{"path": ""}), nil); err == nil || err.Error() != "path is required" {
		t.Fatalf("empty path err = %v", err)
	}
	if _, err := write.Execute(ctx, jsonArgs(t, map[string]any{"path": "dir"}), nil); err == nil || err.Error() != "is a directory: "+filepath.Join(ws, "dir") {
		t.Fatalf("directory err = %v", err)
	}
}

func TestEdit(t *testing.T) {
	ws := t.TempDir()
	file := filepath.Join(ws, "f.txt")
	if err := os.WriteFile(file, []byte("hello world hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	edit := toolByName(t, ws, "edit")
	ctx := context.Background()

	_, err := edit.Execute(ctx, jsonArgs(t, map[string]any{"path": "f.txt", "oldText": "missing", "newText": "x"}), nil)
	if err == nil || err.Error() != "oldText not found in "+file {
		t.Fatalf("not found err = %v", err)
	}
	_, err = edit.Execute(ctx, jsonArgs(t, map[string]any{"path": "f.txt", "oldText": "hello", "newText": "x"}), nil)
	wantMulti := fmt.Sprintf("oldText occurs 2 times in %s; include more context so it matches exactly once", file)
	if err == nil || err.Error() != wantMulti {
		t.Fatalf("multi err = %v, want %q", err, wantMulti)
	}

	out, err := edit.Execute(ctx, jsonArgs(t, map[string]any{"path": "f.txt", "oldText": "world", "newText": "there"}), nil)
	if err != nil || out != "edited "+file {
		t.Fatalf("edit = %q, %v", out, err)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "hello there hello\n" {
		t.Fatalf("content = %q, %v", data, err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mode = %o, want 600", perm)
	}

	// Delete via absent newText.
	if _, err := edit.Execute(ctx, jsonArgs(t, map[string]any{"path": "f.txt", "oldText": " hello"}), nil); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "hello there\n" {
		t.Fatalf("after delete = %q, %v", data, err)
	}

	if _, err := edit.Execute(ctx, jsonArgs(t, map[string]any{"path": "", "oldText": "x"}), nil); err == nil || err.Error() != "path is required" {
		t.Fatalf("empty path err = %v", err)
	}
	if _, err := edit.Execute(ctx, jsonArgs(t, map[string]any{"path": "f.txt"}), nil); err == nil || err.Error() != "oldText must not be empty" {
		t.Fatalf("empty oldText err = %v", err)
	}
	missing := filepath.Join(ws, "missing.txt")
	_, err = edit.Execute(ctx, jsonArgs(t, map[string]any{"path": "missing.txt", "oldText": "a", "newText": "b"}), nil)
	if err == nil || !strings.HasPrefix(err.Error(), "read "+missing+": ") {
		t.Fatalf("missing file err = %v", err)
	}
}

func TestBashBasic(t *testing.T) {
	ws := t.TempDir()
	bash := toolByName(t, ws, "bash")
	ctx := context.Background()

	cases := []struct {
		command string
		want    string
	}{
		{"echo hi", "hi\n[exit code: 0]"},
		{"printf hi", "hi\n[exit code: 0]"},
		{"exit 3", "[exit code: 3]"},
		{"echo oops >&2; exit 2", "oops\n[exit code: 2]"},
		{"kill -TERM $$", "[terminated by signal]"},
	}
	for _, tc := range cases {
		out, err := bash.Execute(ctx, jsonArgs(t, map[string]any{"command": tc.command}), nil)
		if err != nil || out != tc.want {
			t.Errorf("bash %q = %q, %v; want %q", tc.command, out, err, tc.want)
		}
	}

	if _, err := bash.Execute(ctx, jsonArgs(t, map[string]any{"command": "touch made.txt"}), nil); err != nil {
		t.Fatalf("touch: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws, "made.txt")); err != nil {
		t.Fatalf("command did not run in workspace: %v", err)
	}

	if _, err := bash.Execute(ctx, jsonArgs(t, map[string]any{}), nil); err == nil || err.Error() != "command is required" {
		t.Fatalf("empty command err = %v", err)
	}
	if _, err := bash.Execute(ctx, jsonArgs(t, map[string]any{"command": "echo hi", "timeout": -1}), nil); err == nil || err.Error() != "timeout must be between 1 and 600 seconds" {
		t.Fatalf("negative timeout err = %v", err)
	}
	if _, err := bash.Execute(ctx, jsonArgs(t, map[string]any{"command": "echo hi", "timeout": 601}), nil); err == nil || err.Error() != "timeout must be between 1 and 600 seconds" {
		t.Fatalf("large timeout err = %v", err)
	}
	if _, err := bash.Execute(ctx, json.RawMessage("{"), nil); err == nil || !strings.HasPrefix(err.Error(), "invalid arguments: ") {
		t.Fatalf("invalid args err = %v", err)
	}
}

func TestBashProgress(t *testing.T) {
	ws := t.TempDir()
	bash := toolByName(t, ws, "bash")
	var chunks []string
	out, err := bash.Execute(context.Background(), jsonArgs(t, map[string]any{"command": "echo a; echo b"}), func(chunk string) {
		chunks = append(chunks, chunk)
	})
	if err != nil {
		t.Fatalf("bash: %v", err)
	}
	if out != "a\nb\n[exit code: 0]" {
		t.Fatalf("out = %q", out)
	}
	if len(chunks) == 0 {
		t.Fatal("progress received no chunks")
	}
	if got := strings.Join(chunks, ""); got != "a\nb\n" {
		t.Fatalf("progress joined = %q", got)
	}
}

func TestBashTimeout(t *testing.T) {
	ws := t.TempDir()
	bash := toolByName(t, ws, "bash")
	start := time.Now()
	out, err := bash.Execute(context.Background(), jsonArgs(t, map[string]any{"command": "sleep 5", "timeout": 1}), nil)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("bash timeout: %v", err)
	}
	if out != "[timed out after 1s]" {
		t.Fatalf("out = %q", out)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("timeout took too long: %v", elapsed)
	}
}

func TestBashOutputTruncation(t *testing.T) {
	ws := t.TempDir()
	bash := toolByName(t, ws, "bash")
	out, err := bash.Execute(context.Background(), jsonArgs(t, map[string]any{"command": "head -c 50000 /dev/zero | tr '\\0' a"}), nil)
	if err != nil {
		t.Fatalf("bash: %v", err)
	}
	want := strings.Repeat("a", 20000) + "\n...[truncated 10000 bytes]...\n" + strings.Repeat("a", 20000) + "\n[exit code: 0]"
	if out != want {
		t.Fatalf("truncated output mismatch: got len %d, want len %d", len(out), len(want))
	}
}

func TestBashParentCancel(t *testing.T) {
	ws := t.TempDir()
	bash := toolByName(t, ws, "bash")
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	out, err := bash.Execute(ctx, jsonArgs(t, map[string]any{"command": "sleep 10"}), nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if out != "" {
		t.Fatalf("out = %q, want empty", out)
	}
	if time.Since(start) > 4*time.Second {
		t.Fatalf("cancel took too long")
	}
}
