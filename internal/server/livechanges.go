package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Live changes: the dashboard follows what changes while it is open, whoever made the change (the
// dashboard itself, the CLI, an AI agent through MCP, a deploy finishing). Every audited action and
// every deployment event is published; GET /api/v1/changes streams them as server-sent events, and
// the dashboard refreshes what they touch. An event carries ids and an action name, never content.

type liveChange struct {
	workspace *uuid.UUID
	Project   *uuid.UUID `json:"project,omitempty"`
	Kind      string     `json:"kind"`
	Action    string     `json:"action"`
	Target    *uuid.UUID `json:"target,omitempty"`
}

type liveFeed struct {
	mu   sync.Mutex
	subs map[chan liveChange]struct{}
}

func (f *liveFeed) subscribe() chan liveChange {
	ch := make(chan liveChange, 64)
	f.mu.Lock()
	if f.subs == nil {
		f.subs = map[chan liveChange]struct{}{}
	}
	f.subs[ch] = struct{}{}
	f.mu.Unlock()
	return ch
}

func (f *liveFeed) unsubscribe(ch chan liveChange) {
	f.mu.Lock()
	delete(f.subs, ch)
	f.mu.Unlock()
}

// publish never blocks: a subscriber that falls behind misses events, and refreshes on its next one.
func (f *liveFeed) publish(c liveChange) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for ch := range f.subs {
		select {
		case ch <- c:
		default:
		}
	}
}

// publishChange publishes a change in a project (nil: installation settings, nodes). ws is the
// project's workspace when the caller knows it (a deleted project can no longer be looked up).
func (s *Server) publishChange(ctx context.Context, projectID, ws *uuid.UUID, kind, action string, target *uuid.UUID) {
	c := liveChange{Project: projectID, workspace: ws, Kind: kind, Action: action, Target: target}
	if projectID != nil && ws == nil {
		p, err := s.store.GetProject(ctx, *projectID)
		if err != nil {
			return
		}
		c.workspace = &p.WorkspaceID
	}
	s.live.publish(c)
}

// streamChanges is GET /api/v1/changes: the changes the signed-in person may see, as they happen.
func (s *Server) streamChanges(w http.ResponseWriter, r *http.Request) {
	p := principal(r.Context())
	fl, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	ch := s.live.subscribe()
	defer s.live.unsubscribe(ch)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	fmt.Fprint(w, ": open\n\n")
	fl.Flush()

	// Workspace → may see it, checked again after a while: someone removed from a workspace stops
	// getting its events within seconds, without reconnecting (ADR 0043).
	type seen struct {
		ok bool
		at time.Time
	}
	member := map[uuid.UUID]seen{}
	visible := func(c liveChange) bool {
		if c.workspace == nil {
			return true // installation-wide: settings and nodes, sent without ids
		}
		// A token limited to some projects sees their events, and no other project's.
		if c.Project != nil && !p.Scope.allowsProject(*c.Project) {
			return false
		}
		if m, known := member[*c.workspace]; known && time.Since(m.at) < 15*time.Second {
			return m.ok
		}
		role, err := s.store.WorkspaceRole(r.Context(), p.UserID, *c.workspace)
		member[*c.workspace] = seen{ok: err == nil && role != "", at: time.Now()}
		return member[*c.workspace].ok
	}
	beat := time.NewTicker(15 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			fmt.Fprint(w, ": keep-alive\n\n")
			fl.Flush()
		case c := <-ch:
			if !visible(c) {
				continue
			}
			if c.workspace == nil {
				c.Project, c.Target = nil, nil
			}
			raw, _ := json.Marshal(c)
			fmt.Fprintf(w, "event: change\ndata: %s\n\n", raw)
			fl.Flush()
		}
	}
}
