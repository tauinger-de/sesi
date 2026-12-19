package sessions

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// DefaultTrashDir returns the macOS Trash (~/.Trash), or "" where there is
// none, in which case Remove deletes for good.
func DefaultTrashDir() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	dir := filepath.Join(home, ".Trash")
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return ""
	}
	return dir
}

// Files lists what Claude Code keeps on disk for s and its continued
// predecessors: the transcript, the <id>/ directory next to it (subagents,
// tool results), and ~/.claude/file-history/<id>, session-env/<id> and
// tasks/<id>. Only paths that exist are returned; the transcript comes first.
// claudeDir is ~/.claude.
func Files(s Session, claudeDir string) []string {
	var out []string
	add := func(p string) {
		if _, err := os.Lstat(p); err == nil {
			out = append(out, p)
		}
	}
	for _, t := range append([]string{s.Path}, s.Continued...) {
		id := sessionID(t)
		if id == "" || strings.ContainsAny(id, `/\`) || id == "." || id == ".." {
			continue
		}
		add(t)
		add(strings.TrimSuffix(t, ".jsonl"))
		for _, sub := range []string{"file-history", "session-env", "tasks"} {
			add(filepath.Join(claudeDir, sub, id))
		}
	}
	return out
}

// Remove deletes the files of s (see Files). With a trashDir they are moved
// into one folder there, "sesi <title> <id>", keeping their paths relative
// to claudeDir, so they can be put back by hand. Without one they are
// deleted for good. The transcript goes first: if that fails, nothing else
// is touched.
func Remove(s Session, claudeDir, trashDir string) error {
	files := Files(s, claudeDir)
	if len(files) == 0 {
		return fmt.Errorf("session %s: no files found", s.ID)
	}
	if trashDir == "" {
		for _, p := range files {
			if err := os.RemoveAll(p); err != nil {
				return err
			}
		}
		return nil
	}
	dest, err := trashFolder(s, trashDir)
	if err != nil {
		return err
	}
	for _, p := range files {
		rel, err := filepath.Rel(claudeDir, p)
		if err != nil || strings.HasPrefix(rel, "..") {
			rel = filepath.Base(p)
		}
		target := filepath.Join(dest, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		if err := os.Rename(p, target); err != nil {
			return err
		}
	}
	return nil
}

// trashFolder creates a new, uniquely named folder for s in trashDir.
func trashFolder(s Session, trashDir string) (string, error) {
	name := strings.Map(func(r rune) rune {
		if r == '/' || r == ':' || r < ' ' {
			return '-'
		}
		return r
	}, s.Title)
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60])
	}
	base := filepath.Join(trashDir, strings.TrimSpace("sesi "+name)+" "+shortID(s.ID))
	dir := base
	for i := 2; ; i++ {
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			return dir, nil
		}
		if !os.IsExist(err) || i > 100 {
			return "", err
		}
		dir = fmt.Sprintf("%s (%d)", base, i)
	}
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
