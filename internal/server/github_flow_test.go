package server

import (
	"testing"
	"time"
)

// A trip through GitHub comes back to the page it started from, once, within the hour.
func TestGitHubFlowReturnsWhereItStarted(t *testing.T) {
	c := &ghClient{states: map[string]githubFlow{}}
	welcome := c.newFlow("welcome")
	f, ok := c.takeFlow(welcome)
	if !ok || githubReturn(f.returnTo, "installed") != "/welcome?step=github&github=installed" {
		t.Fatalf("welcome flow returns to %q (ok=%v)", githubReturn(f.returnTo, "installed"), ok)
	}
	if _, ok := c.takeFlow(welcome); ok {
		t.Fatal("a state was good twice")
	}
	settings := c.newFlow("settings")
	f, _ = c.takeFlow(settings)
	if got := githubReturn(f.returnTo, "error"); got != "/settings?github=error#github" {
		t.Fatalf("settings flow returns to %q", got)
	}
	// No state (a later change on GitHub) or an unknown one: Settings → Git.
	if _, ok := c.takeFlow(""); ok {
		t.Fatal("an empty state was accepted")
	}
	if got := githubReturn("", "installed"); got != "/settings?github=installed#github" {
		t.Fatalf("default return %q", got)
	}
	old := c.newFlow("welcome")
	c.states[old] = githubFlow{at: time.Now().Add(-2 * time.Hour), returnTo: "welcome"}
	if _, ok := c.takeFlow(old); ok {
		t.Fatal("an expired state was accepted")
	}
}
