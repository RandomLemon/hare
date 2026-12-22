package session

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// EntryType identifies the kind of session tree entry.
type EntryType string

const (
	EntryUser       EntryType = "user"
	EntryAssistant  EntryType = "assistant"
	EntryTool       EntryType = "tool"
	EntryCompaction EntryType = "compaction"
)

// ToolCall is a tool invocation requested by the assistant.
type ToolCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Args string `json:"args"` // raw JSON object text exactly as produced by the model
}

// Entry is one node in the append-only session tree.
type Entry struct {
	ID         string     `json:"id"`
	ParentID   string     `json:"parentId,omitempty"`
	Timestamp  string     `json:"timestamp"` // UTC RFC3339
	Type       EntryType  `json:"type"`
	Content    string     `json:"content,omitempty"`    // user text, assistant text, tool result
	ToolCalls  []ToolCall `json:"toolCalls,omitempty"`  // assistant only
	ToolCallID string     `json:"toolCallId,omitempty"` // tool only
	ToolName   string     `json:"toolName,omitempty"`   // tool only
	Summary    string     `json:"summary,omitempty"`    // compaction only
}

// Session is an append-only JSONL tree of conversation entries.
type Session struct {
	id           string
	path         string
	file         *os.File
	entries      []Entry
	byID         map[string]Entry
	leafID       string
	needsNewline bool
}

func cloneEntry(e Entry) Entry {
	if len(e.ToolCalls) > 0 {
		e.ToolCalls = append([]ToolCall(nil), e.ToolCalls...)
	}
	return e
}

func newID() (string, error) {
	var b [2]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return time.Now().Format("20060102-150405") + "-" + fmt.Sprintf("%02x%02x", b[0], b[1]), nil
}

// Create creates a new session file for cwd under dataDir and returns it open
// for appending.
func Create(dataDir, cwd string) (*Session, error) {
	dir := filepath.Join(dataDir, "sessions", EncodeCwd(cwd))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var lastErr error
	for range 5 {
		id, err := newID()
		if err != nil {
			return nil, err
		}
		path := PathFor(dataDir, cwd, id)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			if errors.Is(err, fs.ErrExist) {
				lastErr = err
				continue
			}
			return nil, err
		}
		header := fileHeader{
			Type:      "header",
			Version:   1,
			ID:        id,
			Cwd:       cwd,
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
		}
		line, err := json.Marshal(header)
		if err != nil {
			f.Close()
			os.Remove(path)
			return nil, err
		}
		if _, err := f.Write(append(line, '\n')); err != nil {
			f.Close()
			os.Remove(path)
			return nil, err
		}
		return &Session{
			id:      id,
			path:    path,
			file:    f,
			entries: []Entry{},
			byID:    map[string]Entry{},
			leafID:  "",
		}, nil
	}
	return nil, fmt.Errorf("session: cannot create unique session file: %w", lastErr)
}

// Load reads a session file, tolerating a truncated final line, and opens it
// for appending.
func Load(path string) (*Session, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	p, err := parseSessionData(path, data)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	if p.truncateAt >= 0 {
		if err := f.Truncate(p.truncateAt); err != nil {
			f.Close()
			return nil, err
		}
	}
	leafID := ""
	if len(p.entries) > 0 {
		leafID = p.entries[len(p.entries)-1].ID
	}
	return &Session{
		id:           p.header.ID,
		path:         path,
		file:         f,
		entries:      p.entries,
		byID:         p.byID,
		leafID:       leafID,
		needsNewline: p.needsNewline,
	}, nil
}

// Append adds an entry after the current leaf, assigning ID, ParentID and
// Timestamp. On write failure the session state is left unchanged.
func (s *Session) Append(e Entry) (Entry, error) {
	e.ID = "e" + strconv.Itoa(len(s.entries)+1)
	e.ParentID = s.leafID
	e.Timestamp = time.Now().UTC().Format(time.RFC3339)
	e = cloneEntry(e)
	line, err := json.Marshal(e)
	if err != nil {
		return Entry{}, err
	}
	payload := make([]byte, 0, len(line)+2)
	if s.needsNewline {
		payload = append(payload, '\n')
	}
	payload = append(payload, line...)
	payload = append(payload, '\n')
	if _, err := s.file.Write(payload); err != nil {
		return Entry{}, err
	}
	s.needsNewline = false
	s.entries = append(s.entries, e)
	s.byID[e.ID] = e
	s.leafID = e.ID
	return cloneEntry(e), nil
}

// SetLeaf moves the active leaf. It is not persisted.
func (s *Session) SetLeaf(id string) error {
	if id == "" {
		s.leafID = ""
		return nil
	}
	if _, ok := s.byID[id]; !ok {
		return fmt.Errorf("unknown entry %q", id)
	}
	s.leafID = id
	return nil
}

// Branch returns the entries on the path from root to the active leaf.
func (s *Session) Branch() []Entry {
	if s.leafID == "" {
		return []Entry{}
	}
	var rev []Entry
	seen := map[string]bool{}
	id := s.leafID
	for id != "" {
		if seen[id] {
			break
		}
		seen[id] = true
		e, ok := s.byID[id]
		if !ok {
			break
		}
		rev = append(rev, cloneEntry(e))
		id = e.ParentID
	}
	out := make([]Entry, len(rev))
	for i := range rev {
		out[i] = rev[len(rev)-1-i]
	}
	return out
}

// All returns a copy of all entries in file order.
func (s *Session) All() []Entry {
	out := make([]Entry, len(s.entries))
	for i := range s.entries {
		out[i] = cloneEntry(s.entries[i])
	}
	return out
}

// LeafID returns the current active leaf ID, or "" for the root.
func (s *Session) LeafID() string { return s.leafID }

// ID returns the session ID.
func (s *Session) ID() string { return s.id }

// Path returns the session file path.
func (s *Session) Path() string { return s.path }

// Close closes the underlying session file.
func (s *Session) Close() error {
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}
