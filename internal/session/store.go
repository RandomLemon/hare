package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type fileHeader struct {
	Type      string `json:"type"`
	Version   int    `json:"version"`
	ID        string `json:"id"`
	Cwd       string `json:"cwd"`
	CreatedAt string `json:"createdAt"`
}

// Summary describes a saved session for listing and resuming.
type Summary struct {
	ID               string
	Path             string
	CreatedAt        string
	EntryCount       int
	FirstUserPreview string
	ModTime          time.Time
}

// EncodeCwd encodes an absolute working directory for use as a directory name.
func EncodeCwd(cwd string) string {
	cleaned := filepath.Clean(cwd)
	encoded := strings.ReplaceAll(cleaned, "/", "-")
	if encoded == "" || encoded == "-" {
		return "-root"
	}
	return encoded
}

// PathFor returns the session file path for a given data directory, cwd and ID.
func PathFor(dataDir, cwd, id string) string {
	return filepath.Join(dataDir, "sessions", EncodeCwd(cwd), id+".jsonl")
}

type parsedSession struct {
	header       fileHeader
	entries      []Entry
	byID         map[string]Entry
	truncateAt   int64 // byte offset where a truncated final line begins, or -1
	needsNewline bool
}

type rawLine struct {
	num   int
	start int
	text  string
}

func splitLines(data []byte) []rawLine {
	var lines []rawLine
	start := 0
	num := 0
	for start < len(data) {
		num++
		idx := bytes.IndexByte(data[start:], '\n')
		var end int
		if idx < 0 {
			end = len(data)
		} else {
			end = start + idx
		}
		lines = append(lines, rawLine{num: num, start: start, text: string(data[start:end])})
		if idx < 0 {
			break
		}
		start = end + 1
	}
	return lines
}

func parseSessionData(path string, data []byte) (*parsedSession, error) {
	lines := splitLines(data)
	if len(lines) == 0 {
		return nil, fmt.Errorf("session: invalid header in %s", path)
	}
	var header fileHeader
	if err := json.Unmarshal([]byte(lines[0].text), &header); err != nil || header.Type != "header" || header.Version != 1 {
		return nil, fmt.Errorf("session: invalid header in %s", path)
	}

	lastNonEmpty := -1
	for i := len(lines) - 1; i >= 1; i-- {
		if strings.TrimSpace(lines[i].text) != "" {
			lastNonEmpty = i
			break
		}
	}

	truncateAt := int64(-1)
	entries := []Entry{}
	byID := map[string]Entry{}
	for i := 1; i < len(lines); i++ {
		li := lines[i]
		if strings.TrimSpace(li.text) == "" {
			continue
		}
		var e Entry
		if err := json.Unmarshal([]byte(li.text), &e); err != nil {
			if i == lastNonEmpty {
				// Ignore a possibly truncated final line so the session can
				// still be loaded and repaired.
				truncateAt = int64(li.start)
				break
			}
			return nil, fmt.Errorf("session: %s line %d: invalid entry: %v", path, li.num, err)
		}
		if e.ParentID != "" {
			if _, ok := byID[e.ParentID]; !ok {
				return nil, fmt.Errorf("session: %s line %d: unknown parent %q", path, li.num, e.ParentID)
			}
		}
		if _, dup := byID[e.ID]; dup {
			return nil, fmt.Errorf("session: %s line %d: duplicate entry id %q", path, li.num, e.ID)
		}
		entries = append(entries, e)
		byID[e.ID] = e
	}

	needsNewline := truncateAt < 0 && len(data) > 0 && data[len(data)-1] != '\n'
	return &parsedSession{
		header:       header,
		entries:      entries,
		byID:         byID,
		truncateAt:   truncateAt,
		needsNewline: needsNewline,
	}, nil
}

func singleLinePreview(s string, limit int) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	runes := []rune(s)
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return s
}

// List returns summaries of sessions for cwd under dataDir, newest first.
func List(dataDir, cwd string) ([]Summary, error) {
	dir := filepath.Join(dataDir, "sessions", EncodeCwd(cwd))
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []Summary
	for _, de := range dirEntries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".jsonl") {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(dir, de.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		p, err := parseSessionData(path, data)
		if err != nil {
			continue
		}
		preview := ""
		for _, e := range p.entries {
			if e.Type == EntryUser {
				preview = singleLinePreview(e.Content, 50)
				break
			}
		}
		out = append(out, Summary{
			ID:               p.header.ID,
			Path:             path,
			CreatedAt:        p.header.CreatedAt,
			EntryCount:       len(p.entries),
			FirstUserPreview: preview,
			ModTime:          info.ModTime(),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].ModTime.Equal(out[j].ModTime) {
			return out[i].ModTime.After(out[j].ModTime)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// Latest returns the most recently modified session for cwd, if any.
func Latest(dataDir, cwd string) (Summary, bool, error) {
	sums, err := List(dataDir, cwd)
	if err != nil {
		return Summary{}, false, err
	}
	if len(sums) == 0 {
		return Summary{}, false, nil
	}
	return sums[0], true, nil
}
