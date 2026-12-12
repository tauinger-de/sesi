// Package agents reports which Claude Code sessions are running right now,
// via `claude agents --json`.
package agents

import (
	"context"
	"encoding/json"
	"os/exec"
	"time"
)

// Agent is one running session as `claude agents --json` reports it.
type Agent struct {
	ID        string `json:"id"` // short background id for `claude attach`; empty for interactive
	PID       int    `json:"pid"`
	Kind      string `json:"kind"` // "interactive" or "background"
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
	Name      string `json:"name"`
	Status    string `json:"status"` // e.g. "idle", "busy"
	State     string `json:"state"`  // background only, e.g. "blocked", "done"
}

// Background reports whether the session runs detached and must be attached
// to rather than resumed.
func (a Agent) Background() bool { return a.Kind == "background" }

// Running returns active sessions keyed by session ID.
func Running(claude string) (map[string]Agent, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, claude, "agents", "--json").Output()
	if err != nil {
		return nil, err
	}
	return parse(out)
}

func parse(data []byte) (map[string]Agent, error) {
	var list []Agent
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	m := make(map[string]Agent, len(list))
	for _, a := range list {
		if a.SessionID != "" {
			m[a.SessionID] = a
		}
	}
	return m, nil
}
