package agent

import (
	"errors"
	"strings"
	"testing"
)

func TestPullErrorNamesAMissingProcessorBuild(t *testing.T) {
	err := pullError("mattermost/mattermost-team-edition:12.2.0",
		errors.New("Error response from daemon: no matching manifest for linux/arm64/v8 in the manifest list entries"))
	if !strings.Contains(err.Error(), "has no build for this server's processor") {
		t.Fatalf("got %v", err)
	}
	other := pullError("nginx:1", errors.New("unauthorized"))
	if other.Error() != "pull nginx:1: unauthorized" {
		t.Fatalf("got %v", other)
	}
}
