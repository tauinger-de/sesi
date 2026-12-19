// Package sessions discovers Claude Code sessions under ~/.claude/projects.
package sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// Session is one resumable Claude Code session.
type Session struct {
	ID         string
	Path       string    // transcript .jsonl
	ProjectDir string    // encoded project directory name
	Title      string    // display name: custom title, else AI title, else last prompt, else short ID
	Color      string    // Claude Code color name (e.g. "green"), empty if unset
	Cwd        string    // working directory to resume in
	LastActive time.Time // newest message timestamp, else file mtime
	// Continued lists the transcripts of hidden sessions that were continued
	// in this one (directly or through a chain), oldest link last. They are
	// part of this conversation: search reads them and delete removes them.
	Continued []string
}

// DefaultProjectsDir returns ~/.claude/projects.
func DefaultProjectsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "projects"), nil
}

// DefaultCachePath returns the index cache location (~/Library/Caches/sesi on macOS).
func DefaultCachePath() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "sesi", "index.json"), nil
}

const cacheVersion = 2

type cacheFile struct {
	Version int                   `json:"version"`
	Entries map[string]cacheEntry `json:"entries"` // keyed by transcript path
}

type cacheEntry struct {
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
	Meta    meta      `json:"meta"`
}

// Load returns all resumable sessions, most recently used first.
// cachePath may be empty to disable the cache. Sessions without a known cwd
// and sessions that were continued in another session are left out.
func Load(projectsDir, cachePath string) ([]Session, error) {
	paths, err := filepath.Glob(filepath.Join(projectsDir, "*", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	cache := readCache(cachePath)

	type job struct {
		path string
		info os.FileInfo
	}
	type result struct {
		path  string
		entry cacheEntry
		ok    bool
	}
	jobs := make(chan job)
	results := make(chan result)
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				e, ok := refresh(j.path, j.info, cache.Entries[j.path])
				results <- result{j.path, e, ok}
			}
		}()
	}
	go func() {
		for _, p := range paths {
			info, err := os.Stat(p)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			jobs <- job{p, info}
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()

	fresh := cacheFile{Version: cacheVersion, Entries: map[string]cacheEntry{}}
	var out []Session
	continuedIn := map[string][]string{} // successor ID -> predecessor transcripts
	for r := range results {
		if !r.ok {
			continue
		}
		fresh.Entries[r.path] = r.entry
		if next := r.entry.Meta.ContinuedIn; next != "" {
			continuedIn[next] = append(continuedIn[next], r.path)
		}
		if s, ok := toSession(r.path, r.entry); ok {
			out = append(out, s)
		}
	}
	writeCache(cachePath, fresh)
	for i := range out {
		out[i].Continued = predecessors(out[i].ID, continuedIn)
	}

	sort.Slice(out, func(i, j int) bool { return out[i].LastActive.After(out[j].LastActive) })
	return out, nil
}

// refresh brings a cache entry up to date with the file on disk. Transcripts
// are append-only, so a grown file is scanned only from the cached offset; a
// file that shrank is rescanned from the start.
func refresh(path string, info os.FileInfo, old cacheEntry) (cacheEntry, bool) {
	if old.Size == info.Size() && old.ModTime.Equal(info.ModTime()) {
		return old, true
	}
	m := old.Meta
	if info.Size() < m.Offset {
		m = meta{}
	}
	projectDir := filepath.Base(filepath.Dir(path))
	if err := scanFile(path, projectDir, &m); err != nil {
		return cacheEntry{}, false
	}
	return cacheEntry{Size: info.Size(), ModTime: info.ModTime(), Meta: m}, true
}

func toSession(path string, e cacheEntry) (Session, bool) {
	m := e.Meta
	cwd := m.MatchedCwd
	if cwd == "" {
		cwd = m.FirstCwd
	}
	if cwd == "" || m.ContinuedIn != "" {
		return Session{}, false
	}
	id := sessionID(path)
	return Session{
		ID:         id,
		Path:       path,
		ProjectDir: filepath.Base(filepath.Dir(path)),
		Title:      title(m, id),
		Color:      m.Color,
		Cwd:        cwd,
		LastActive: lastActive(m, e.ModTime),
	}, true
}

// predecessors follows continued-in links backwards from id.
func predecessors(id string, continuedIn map[string][]string) []string {
	var out []string
	seen := map[string]bool{id: true}
	queue := []string{id}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		paths := continuedIn[cur]
		sort.Strings(paths)
		for _, p := range paths {
			prev := sessionID(p)
			if seen[prev] {
				continue
			}
			seen[prev] = true
			out = append(out, p)
			queue = append(queue, prev)
		}
	}
	return out
}

func sessionID(path string) string { return strings.TrimSuffix(filepath.Base(path), ".jsonl") }

func lastActive(m meta, modTime time.Time) time.Time {
	if m.LastActivity.IsZero() {
		return modTime
	}
	return m.LastActivity
}

func title(m meta, id string) string {
	for _, t := range []string{m.CustomTitle, m.AITitle, m.LastPrompt} {
		if t = strings.Join(strings.Fields(t), " "); t != "" {
			return t
		}
	}
	return shortID(id)
}

func readCache(path string) cacheFile {
	empty := cacheFile{Version: cacheVersion, Entries: map[string]cacheEntry{}}
	if path == "" {
		return empty
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return empty
	}
	var c cacheFile
	if json.Unmarshal(data, &c) != nil || c.Version != cacheVersion || c.Entries == nil {
		return empty
	}
	return c
}

// writeCache is best effort: a failure only costs a full rescan next time.
func writeCache(path string, c cacheFile) {
	if path == "" {
		return
	}
	data, err := json.Marshal(c)
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "index-*.tmp")
	if err != nil {
		return
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), path) != nil {
		_ = os.Remove(tmp.Name())
	}
}
