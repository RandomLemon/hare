package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEncodeCwd(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/home/int16/code/hare", "-home-int16-code-hare"},
		{"/home/int16/code/hare/", "-home-int16-code-hare"},
		{"/", "-root"},
		{"///", "-root"},
		{"/tmp/a/../b", "-tmp-b"},
	}
	for _, tc := range cases {
		if got := EncodeCwd(tc.in); got != tc.want {
			t.Errorf("EncodeCwd(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCreateAppendReload(t *testing.T) {
	dataDir := t.TempDir()
	cwd := t.TempDir()

	s, err := Create(dataDir, cwd)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	id := s.ID()
	if !strings.Contains(filepath.Base(s.Path()), id) {
		t.Fatalf("path %s does not contain id %s", s.Path(), id)
	}
	if got := EncodeCwd(cwd); filepath.Base(filepath.Dir(s.Path())) != got {
		t.Fatalf("session dir = %q, want %q", filepath.Base(filepath.Dir(s.Path())), got)
	}

	e1, err := s.Append(Entry{Type: EntryUser, Content: "hello"})
	if err != nil {
		t.Fatalf("Append e1: %v", err)
	}
	if e1.ID != "e1" || e1.ParentID != "" || e1.Timestamp == "" {
		t.Fatalf("unexpected e1: %+v", e1)
	}
	if _, err := time.Parse(time.RFC3339, e1.Timestamp); err != nil {
		t.Fatalf("bad timestamp %q: %v", e1.Timestamp, err)
	}

	e2, err := s.Append(Entry{Type: EntryAssistant, Content: "hi", ToolCalls: []ToolCall{{ID: "c1", Name: "bash", Args: `{"command":"echo hi"}`}}})
	if err != nil {
		t.Fatalf("Append e2: %v", err)
	}
	if e2.ID != "e2" || e2.ParentID != "e1" {
		t.Fatalf("unexpected e2: %+v", e2)
	}
	e3, err := s.Append(Entry{Type: EntryTool, ToolCallID: "c1", ToolName: "bash", Content: "hi\n[exit code: 0]"})
	if err != nil {
		t.Fatalf("Append e3: %v", err)
	}
	if e3.ID != "e3" || e3.ParentID != "e2" {
		t.Fatalf("unexpected e3: %+v", e3)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	loaded, err := Load(s.Path())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	defer loaded.Close()
	if loaded.LeafID() != "e3" {
		t.Fatalf("LeafID = %q, want e3", loaded.LeafID())
	}
	got := loaded.Branch()
	if len(got) != 3 || got[0].ID != "e1" || got[1].ID != "e2" || got[2].ID != "e3" {
		t.Fatalf("Branch = %+v", got)
	}
	if got[1].Content != "hi" || len(got[1].ToolCalls) != 1 || got[1].ToolCalls[0].Args != `{"command":"echo hi"}` {
		t.Fatalf("assistant entry mismatch: %+v", got[1])
	}
	if got[2].ToolCallID != "c1" || got[2].ToolName != "bash" || got[2].Content != "hi\n[exit code: 0]" {
		t.Fatalf("tool entry mismatch: %+v", got[2])
	}
	if loaded.ID() != id {
		t.Fatalf("ID = %q, want %q", loaded.ID(), id)
	}
}

func TestLoadIgnoresTruncatedFinalLine(t *testing.T) {
	dataDir := t.TempDir()
	cwd := t.TempDir()
	s, err := Create(dataDir, cwd)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := s.Append(Entry{Type: EntryUser, Content: "one"}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if _, err := s.Append(Entry{Type: EntryAssistant, Content: "two"}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	path := s.Path()
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Simulate a crash mid-write: append a truncated JSON line without newline.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := f.WriteString(`{"id":"e3","parentId":"e2","type":"assistant","content":"trun`); err != nil {
		t.Fatalf("write: %v", err)
	}
	f.Close()

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := loaded.Branch(); len(got) != 2 || got[1].Content != "two" {
		t.Fatalf("Branch = %+v", got)
	}
	// Subsequent append must produce a valid file that reloads cleanly.
	e3, err := loaded.Append(Entry{Type: EntryUser, Content: "three"})
	if err != nil {
		t.Fatalf("Append after truncated line: %v", err)
	}
	if e3.ID != "e3" || e3.ParentID != "e2" {
		t.Fatalf("unexpected appended entry: %+v", e3)
	}
	if err := loaded.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	defer reloaded.Close()
	got := reloaded.Branch()
	if len(got) != 3 || got[2].ID != "e3" || got[2].Content != "three" {
		t.Fatalf("reloaded Branch = %+v", got)
	}
}

func TestLoadInvalidHeader(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"empty":      "",
		"bad json":   "{not json}\n",
		"wrong type": `{"type":"other","version":1,"id":"x","cwd":"/","createdAt":"2026-01-01T00:00:00Z"}` + "\n",
		"old ver":    `{"type":"header","version":2,"id":"x","cwd":"/","createdAt":"2026-01-01T00:00:00Z"}` + "\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(name, " ", "_")+".jsonl")
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			if err == nil {
				t.Fatalf("expected error")
			}
			want := "session: invalid header in " + path
			if err.Error() != want {
				t.Fatalf("error = %q, want %q", err.Error(), want)
			}
		})
	}
}

func TestLoadUnknownParentAndDuplicateID(t *testing.T) {
	dir := t.TempDir()
	header := `{"type":"header","version":1,"id":"s1","cwd":"/tmp","createdAt":"2026-01-01T00:00:00Z"}` + "\n"
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "unknown parent",
			body: `{"id":"e1","parentId":"missing","timestamp":"2026-01-01T00:00:00Z","type":"user","content":"hi"}` + "\n",
			want: "unknown parent",
		},
		{
			name: "duplicate id",
			body: `{"id":"e1","timestamp":"2026-01-01T00:00:00Z","type":"user","content":"a"}` + "\n" +
				`{"id":"e1","parentId":"e1","timestamp":"2026-01-01T00:00:00Z","type":"user","content":"b"}` + "\n",
			want: "duplicate entry id",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".jsonl")
			if err := os.WriteFile(path, []byte(header+tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.HasPrefix(err.Error(), "session: "+path+" line ") || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want prefix line-numbered and containing %q", err.Error(), tc.want)
			}
		})
	}
}

func TestSetLeafAndBranch(t *testing.T) {
	dataDir := t.TempDir()
	cwd := t.TempDir()
	s, err := Create(dataDir, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if _, err := s.Append(Entry{Type: EntryUser, Content: "root"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(Entry{Type: EntryAssistant, Content: "a1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLeaf("e1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(Entry{Type: EntryUser, Content: "branch2"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLeaf("e2"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(Entry{Type: EntryAssistant, Content: "a2"}); err != nil {
		t.Fatal(err)
	}

	if err := s.SetLeaf("e2"); err != nil {
		t.Fatal(err)
	}
	branch := s.Branch()
	if len(branch) != 2 || branch[0].ID != "e1" || branch[1].ID != "e2" {
		t.Fatalf("Branch on e2 = %+v", branch)
	}
	if err := s.SetLeaf("e3"); err != nil {
		t.Fatal(err)
	}
	branch = s.Branch()
	if len(branch) != 2 || branch[0].ID != "e1" || branch[1].ID != "e3" || branch[1].Content != "branch2" {
		t.Fatalf("Branch on e3 = %+v", branch)
	}
	all := s.All()
	if len(all) != 4 {
		t.Fatalf("All len = %d, want 4", len(all))
	}
	if err := s.SetLeaf("nope"); err == nil || err.Error() != `unknown entry "nope"` {
		t.Fatalf("SetLeaf error = %v", err)
	}
	if err := s.SetLeaf(""); err != nil {
		t.Fatal(err)
	}
	if got := s.Branch(); len(got) != 0 {
		t.Fatalf("root branch = %+v", got)
	}
}

func TestAppendFailureLeavesStateUnchanged(t *testing.T) {
	dataDir := t.TempDir()
	cwd := t.TempDir()
	s, err := Create(dataDir, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(Entry{Type: EntryUser, Content: "first"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(Entry{Type: EntryUser, Content: "second"}); err == nil {
		t.Fatal("expected append on closed session to fail")
	}
	if s.LeafID() != "e1" || len(s.All()) != 1 {
		t.Fatalf("state changed after failed append: leaf=%q all=%+v", s.LeafID(), s.All())
	}
}

func writeSessionFile(t *testing.T, dataDir, cwd, id, createdAt string, entries []Entry, headerCwd string) string {
	t.Helper()
	path := PathFor(dataDir, cwd, id)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	h := fileHeader{Type: "header", Version: 1, ID: id, Cwd: headerCwd, CreatedAt: createdAt}
	line, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	b.Write(line)
	b.WriteByte('\n')
	for _, e := range entries {
		line, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestListSortingAndSkipMalformed(t *testing.T) {
	dataDir := t.TempDir()
	cwd := t.TempDir()

	p1 := writeSessionFile(t, dataDir, cwd, "s-old", "2026-01-01T00:00:00Z", []Entry{
		{ID: "e1", Timestamp: "2026-01-01T00:00:00Z", Type: EntryUser, Content: "old session"},
	}, cwd)
	p2 := writeSessionFile(t, dataDir, cwd, "s-new", "2026-01-02T00:00:00Z", []Entry{
		{ID: "e1", Timestamp: "2026-01-02T00:00:00Z", Type: EntryUser, Content: "new\nsession with a very long first message that should definitely be truncated beyond fifty runes"},
		{ID: "e2", ParentID: "e1", Timestamp: "2026-01-02T00:00:01Z", Type: EntryAssistant, Content: "ack"},
	}, cwd)
	// Malformed session should be skipped.
	bad := PathFor(dataDir, cwd, "s-bad")
	if err := os.WriteFile(bad, []byte("not a session\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Non-jsonl file should be ignored.
	if err := os.WriteFile(filepath.Join(filepath.Dir(p1), "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldTime := time.Now().Add(-time.Hour)
	newTime := time.Now()
	if err := os.Chtimes(p1, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p2, newTime, newTime); err != nil {
		t.Fatal(err)
	}

	sums, err := List(dataDir, cwd)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sums) != 2 {
		t.Fatalf("List len = %d, want 2: %+v", len(sums), sums)
	}
	if sums[0].ID != "s-new" || sums[1].ID != "s-old" {
		t.Fatalf("order = %q, %q", sums[0].ID, sums[1].ID)
	}
	if sums[0].EntryCount != 2 || sums[0].CreatedAt != "2026-01-02T00:00:00Z" || sums[0].Path != p2 {
		t.Fatalf("summary mismatch: %+v", sums[0])
	}
	wantPreview := "new session with a very long first message that sh…"
	if sums[0].FirstUserPreview != wantPreview {
		t.Fatalf("preview = %q, want %q", sums[0].FirstUserPreview, wantPreview)
	}
	if sums[1].FirstUserPreview != "old session" {
		t.Fatalf("old preview = %q", sums[1].FirstUserPreview)
	}

	latest, ok, err := Latest(dataDir, cwd)
	if err != nil || !ok || latest.ID != "s-new" {
		t.Fatalf("Latest = %+v, %v, %v", latest, ok, err)
	}
}

func TestListMissingDirAndLatestEmpty(t *testing.T) {
	dataDir := t.TempDir()
	cwd := t.TempDir()
	sums, err := List(dataDir, cwd)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if sums != nil {
		t.Fatalf("List = %+v, want nil", sums)
	}
	_, ok, err := Latest(dataDir, cwd)
	if err != nil || ok {
		t.Fatalf("Latest = _, %v, %v; want false, nil", ok, err)
	}
}

func TestListPreviewTruncationRunes(t *testing.T) {
	dataDir := t.TempDir()
	cwd := t.TempDir()
	path := writeSessionFile(t, dataDir, cwd, "s1", "2026-01-01T00:00:00Z", []Entry{
		{ID: "e1", Timestamp: "2026-01-01T00:00:00Z", Type: EntryUser, Content: strings.Repeat("é", 60)},
	}, cwd)
	if err := os.Chtimes(path, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	sums, err := List(dataDir, cwd)
	if err != nil || len(sums) != 1 {
		t.Fatalf("List = %+v, %v", sums, err)
	}
	runes := []rune(sums[0].FirstUserPreview)
	if len(runes) != 51 || runes[50] != '…' {
		t.Fatalf("preview runes len = %d, tail = %q", len(runes), string(runes[len(runes)-3:]))
	}
}

func TestLoadValidLastLineWithoutNewline(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.jsonl")
	content := `{"type":"header","version":1,"id":"s","cwd":"/tmp","createdAt":"2026-01-01T00:00:00Z"}` + "\n" +
		`{"id":"e1","timestamp":"2026-01-01T00:00:00Z","type":"user","content":"hi"}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	e, err := s.Append(Entry{Type: EntryAssistant, Content: "yo"})
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	if e.ID != "e2" || e.ParentID != "e1" {
		t.Fatalf("unexpected entry: %+v", e)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	re, err := Load(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	defer re.Close()
	if b := re.Branch(); len(b) != 2 || b[1].Content != "yo" {
		t.Fatalf("branch = %+v", b)
	}
}

func TestCreateRetriesOnCollision(t *testing.T) {
	// Sanity check that two quick creates produce distinct IDs and paths.
	dataDir := t.TempDir()
	cwd := t.TempDir()
	s1, err := Create(dataDir, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer s1.Close()
	s2, err := Create(dataDir, cwd)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if s1.Path() == s2.Path() || s1.ID() == s2.ID() {
		t.Fatalf("sessions collided: %s vs %s", s1.Path(), s2.Path())
	}
	if _, err := os.Stat(s1.Path()); err != nil {
		t.Fatalf("stat s1: %v", err)
	}
	if _, err := os.Stat(s2.Path()); err != nil {
		t.Fatalf("stat s2: %v", err)
	}
}
