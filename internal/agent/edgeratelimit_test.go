package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/servera-build/servera/internal/protocol"
)

func TestEdgeRateLimit(t *testing.T) {
	e := &Edge{}
	routes := []protocol.Route{
		{Host: "api.example.com", Upstreams: []string{"a:80"}, TLS: "acme", AuthURL: "http://servera-server:8080/api/edge/check",
			RateLimit: &protocol.RateLimit{Requests: 100, WindowSeconds: 60}},
		{Host: "web.example.com", Upstreams: []string{"b:80"}, TLS: "acme"},
	}
	cfg := e.render(routes)
	srv := cfg["apps"].(obj)["http"].(obj)["servers"].(obj)["https"].(obj)
	var api, web []obj
	for _, r := range srv["routes"].([]obj) {
		m, _ := r["match"].([]obj)
		if len(m) == 0 {
			continue
		}
		switch m[0]["host"].([]string)[0] {
		case "api.example.com":
			api = r["handle"].([]obj)
		case "web.example.com":
			web = r["handle"].([]obj)
		}
	}
	// The stream guard is first (ADR 0096), then the limit, before sign-in and the service.
	if len(api) == 0 || api[0]["handler"] != "servera_stream_guard" || len(web) == 0 || web[0]["handler"] != "servera_stream_guard" {
		t.Fatalf("no stream guard first: %v / %v", api, web)
	}
	api, web = api[1:], web[1:]
	if len(api) == 0 || api[0]["handler"] != "map" {
		t.Fatalf("no network of the client first: %v", api)
	}
	api = api[1:]
	if len(api) != 3 || api[0]["handler"] != "rate_limit" || api[1]["handler"] != "reverse_proxy" {
		t.Fatalf("api handlers: %v", api)
	}
	zone := api[0]["rate_limits"].(obj)["api.example.com"].(obj)
	if zone["key"] != "{servera.client_network}" || zone["window"] != "60s" || zone["max_events"] != 100 {
		t.Fatalf("zone %v", zone)
	}
	if len(web) != 1 {
		t.Fatalf("an unlimited route got %d handlers", len(web))
	}
	// Cloudflare's word for the client is taken only from Cloudflare.
	if srv["client_ip_headers"].([]string)[0] != "Cf-Connecting-Ip" || len(srv["trusted_proxies"].(obj)["ranges"].([]string)) != 22 {
		t.Fatalf("trusted proxies: %v %v", srv["client_ip_headers"], srv["trusted_proxies"])
	}
	plain, _ := json.Marshal(e.renderWith(routes, renderOpts{guard: true}))
	if strings.Contains(string(plain), "rate_limit") || !strings.Contains(string(plain), "api.example.com") {
		t.Fatal("without limits: the routes stay, the limits go")
	}
}

// Stock Caddy refuses a configuration with a rate limit: the edge loads the routes without their
// limits, and says so on every apply until the configuration changes.
func TestEdgeWithoutRateLimitModule(t *testing.T) {
	var loaded []string
	admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"rate_limit"`) {
			http.Error(w, `{"error":"loading new config: http.handlers.rate_limit: unknown module"}`, http.StatusBadRequest)
			return
		}
		loaded = append(loaded, string(body))
	}))
	defer admin.Close()
	e := NewEdge(admin.URL, "", "")
	routes := []protocol.Route{{Host: "api.example.com", Upstreams: []string{"a:80"}, TLS: "none", RateLimit: &protocol.RateLimit{Requests: 5, WindowSeconds: 1}}}
	err := e.Apply(context.Background(), routes)
	if err == nil || !strings.Contains(err.Error(), "no rate limit module") || len(loaded) != 1 || !strings.Contains(loaded[0], "api.example.com") {
		t.Fatalf("err %v, loaded %d", err, len(loaded))
	}
	if err := e.Apply(context.Background(), routes); err == nil || len(loaded) != 1 {
		t.Fatalf("again: err %v, loaded %d", err, len(loaded))
	}
	// Without limits, nothing is degraded.
	if err := e.Apply(context.Background(), []protocol.Route{{Host: "api.example.com", Upstreams: []string{"a:80"}, TLS: "none"}}); err != nil || len(loaded) != 2 {
		t.Fatalf("plain: err %v, loaded %d", err, len(loaded))
	}
}

// A route that sleeps goes to the agent, after the domain's limit and sign-in, with its service
// named for the agent to wake (ADR 0066).
func TestEdgeAsleepRoute(t *testing.T) {
	e := NewEdge("unix:///run/servera-edge/admin.sock", "", "http://servera-agent:9090/ask")
	cfg := e.render([]protocol.Route{{Host: "pr-7.example.com", TLS: "acme", ServiceID: "s1", EnvironmentID: "e1", Asleep: true,
		AuthURL: "http://servera-server:8080/api/edge/check", RateLimit: &protocol.RateLimit{Requests: 10, WindowSeconds: 1}}})
	raw, _ := json.Marshal(cfg)
	s := string(raw)
	for _, want := range []string{`"dial":"servera-agent.servera-system:9090"`, `"X-Servera-Wake":["s1/e1"]`, `"handler":"rate_limit"`, `"X-Servera-Host"`, `"on_demand":true`} {
		if !strings.Contains(s, want) {
			t.Errorf("asleep route lacks %s", want)
		}
	}
	if strings.Index(s, `"handler":"rate_limit"`) > strings.Index(s, `"X-Servera-Wake"`) {
		t.Error("the wake proxy must come after the limit and sign-in")
	}
}
