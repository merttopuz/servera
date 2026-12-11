package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func pkt(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }

func TestParseRefAdvertisement(t *testing.T) {
	main := strings.Repeat("a", 40)
	dev := strings.Repeat("b", 40)
	tag := strings.Repeat("c", 40)
	body := pkt("# service=git-upload-pack\n") + "0000" +
		pkt(main+" HEAD\x00multi_ack symref=HEAD:refs/heads/main agent=git/2\n") +
		pkt(main+" refs/heads/main\n") +
		pkt(dev+" refs/heads/dev\n") +
		pkt(tag+" refs/tags/v1.0.0^{}\n") + "0000"

	refs, head, err := parseRefAdvertisement(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if head != "refs/heads/main" || refs[head] != main {
		t.Fatalf("default branch: got %q → %q", head, refs[head])
	}
	if refs["refs/heads/dev"] != dev || refs["refs/tags/v1.0.0^{}"] != tag {
		t.Fatalf("refs: %v", refs)
	}
}

// TestRemoteHeadLive talks to GitHub; run with SERVERA_NET_TESTS=1.
func TestRemoteHeadLive(t *testing.T) {
	if os.Getenv("SERVERA_NET_TESTS") == "" {
		t.Skip("set SERVERA_NET_TESTS=1 to run network tests")
	}
	sha, err := remoteHead(context.Background(), &http.Client{Timeout: 20 * time.Second}, "https://github.com/railwayapp/railpack.git", "", "", "")
	if err != nil || len(sha) != 40 {
		t.Fatalf("default branch head: %q %v", sha, err)
	}
	tag, err := remoteHead(context.Background(), &http.Client{Timeout: 20 * time.Second}, "https://github.com/railwayapp/railpack.git", "v0.45.0", "", "")
	if err != nil || len(tag) != 40 {
		t.Fatalf("tag head: %q %v", tag, err)
	}
}
