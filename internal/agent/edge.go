package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/tayfunerbilen/servera/internal/protocol"
)

// Edge configures the node's Caddy edge proxy through its admin API.
//
// The whole configuration is rendered from the desired routes and loaded atomically with
// POST /load, so the proxy never holds a half-applied state. Caddy keeps serving the
// previous config if a load fails.
type Edge struct {
	AdminURL string // e.g. http://servera-edge:2019
	// ACMEEmail enables automatic HTTPS for routes with TLS "acme".
	ACMEEmail string
	// AskURL is served by the agent itself (never by the control plane) so certificate
	// decisions keep working when the control plane is unreachable.
	AskURL string
	// AccessSocket is where Caddy streams access logs (next to the admin socket); empty
	// when the admin API is reached over TCP.
	AccessSocket string

	http        *http.Client
	adminListen string
	lastHash    string
}

// NewEdge creates an edge client. adminURL may be http://host:port or unix:///path/to.sock;
// a unix socket keeps the admin API unreachable from workloads that share a network with
// the proxy.
func NewEdge(adminURL, acmeEmail, askURL string) *Edge {
	e := &Edge{AdminURL: adminURL, ACMEEmail: acmeEmail, AskURL: askURL, http: &http.Client{Timeout: 30 * time.Second}}
	if strings.HasPrefix(adminURL, "unix://") {
		sock := strings.TrimPrefix(adminURL, "unix://")
		e.adminListen = "unix/" + sock
		e.AccessSocket = filepath.Join(filepath.Dir(sock), "access.sock")
		e.AdminURL = "http://caddy-admin"
		e.http.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		}}
	} else if u, err := url.Parse(adminURL); err == nil {
		e.adminListen = ":" + u.Port()
	}
	return e
}

// CertHost is a name the edge keeps a certificate for without serving HTTP on it: a TCP
// proxy's host (ADR 0037). TLS is acme or internal.
type CertHost struct{ Host, TLS string }

// Apply loads the routes into Caddy if they changed since the last successful load, with
// certificates kept for certs as well.
func (e *Edge) Apply(ctx context.Context, routes []protocol.Route, certs ...CertHost) error {
	cfg := e.render(routes, certs...)
	body, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	hash := fmt.Sprintf("%x", body)
	if hash == e.lastHash {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.AdminURL+"/load", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.HasPrefix(e.adminListen, "unix/") {
		req.Host = "" // Caddy accepts only an empty Host on unix-socket admin endpoints
	}
	resp, err := e.http.Do(req)
	if err != nil {
		return fmt.Errorf("edge admin api: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("edge rejected config: %s: %s", resp.Status, msg)
	}
	e.lastHash = hash
	return nil
}

type obj = map[string]any

// sortRoutes orders routes the way the first matching one should win: exact hosts before
// wildcards, and a more specific wildcard before a broader one (*.dev.example.com before
// *.example.com), so mcp.example.com reaches its own service even when *.example.com is another
// service's. Ties sort by name, so the config is stable.
func sortRoutes(routes []protocol.Route) {
	sort.SliceStable(routes, func(i, j int) bool {
		a, b := routes[i].Host, routes[j].Host
		wa, wb := strings.HasPrefix(a, "*."), strings.HasPrefix(b, "*.")
		if wa != wb {
			return !wa
		}
		if wa {
			if la, lb := strings.Count(a, "."), strings.Count(b, "."); la != lb {
				return la > lb
			}
		}
		return a < b
	})
}

func (e *Edge) render(routes []protocol.Route, certs ...CertHost) obj {
	sorted := append([]protocol.Route(nil), routes...)
	sortRoutes(sorted)

	var httpRoutes, httpsRoutes []obj
	var acmeHosts, internalHosts []string
	for _, r := range sorted {
		if len(r.Upstreams) == 0 {
			continue
		}
		ups := make([]obj, 0, len(r.Upstreams))
		for _, u := range r.Upstreams {
			ups = append(ups, obj{"dial": u})
		}
		route := obj{
			"match": []obj{{"host": []string{r.Host}}},
			"handle": []obj{{
				"handler":   "reverse_proxy",
				"upstreams": ups,
				// Retry other replicas briefly instead of failing the request during a rollout, each try
				// on the next replica (round robin), so a replica on a server that just died costs a
				// request one short dial timeout, not the whole try (ADR 0031).
				"load_balancing": obj{"selection_policy": obj{"policy": "round_robin"}, "try_duration": "5s", "try_interval": "250ms"},
				"transport":      obj{"protocol": "http", "dial_timeout": "1s"},
				// Every request gets an ID, passed to the app and returned to the client,
				// so a request can be found in the HTTP logs (servera logs --http --request-id).
				"headers": obj{
					"request": obj{"set": obj{
						"X-Forwarded-Host": []string{"{http.request.host}"},
						"X-Request-Id":     []string{"{http.request.uuid}"},
					}},
					"response": obj{"set": obj{"X-Request-Id": []string{"{http.request.uuid}"}}},
				},
			}},
			"terminal": true,
		}
		switch r.TLS {
		case "acme":
			acmeHosts = append(acmeHosts, r.Host)
			httpsRoutes = append(httpsRoutes, route)
		case "internal":
			internalHosts = append(internalHosts, r.Host)
			httpsRoutes = append(httpsRoutes, route)
		default:
			httpRoutes = append(httpRoutes, route)
		}
	}

	notFound := obj{"handle": []obj{{
		"handler":     "static_response",
		"status_code": 404,
		"body":        "No service is deployed at this address.\n",
	}}}
	servers := obj{
		"http": withEdgeTimeouts(obj{
			"listen":          []string{":80"},
			"routes":          append(httpRoutes, notFound),
			"automatic_https": obj{"disable_redirects": len(httpsRoutes) == 0},
			"logs":            obj{},
		}),
	}
	if len(httpsRoutes) > 0 {
		servers["https"] = withEdgeTimeouts(obj{
			"listen": []string{":443"},
			"routes": append(httpsRoutes, notFound),
			"logs":   obj{},
		})
	}
	apps := obj{"http": obj{"servers": servers}}

	var policies []obj
	if len(acmeHosts) > 0 {
		issuer := obj{"module": "acme"}
		if e.ACMEEmail != "" {
			issuer["email"] = e.ACMEEmail
		}
		// On-demand: a certificate is requested only when the first TLS handshake for the
		// host arrives (and the agent's ask endpoint approves it). Imported or newly added
		// domains whose DNS does not point here yet therefore never trigger failing ACME
		// orders that would burn Let's Encrypt rate limits.
		policies = append(policies, obj{"subjects": acmeHosts, "issuers": []obj{issuer}, "on_demand": true})
	}
	if len(internalHosts) > 0 {
		policies = append(policies, obj{"subjects": internalHosts, "issuers": []obj{{"module": "internal"}}})
	}
	// TCP proxy hosts: requested up front, since no HTTP request ever asks for them. Let's
	// Encrypt issues an IP address only a six-day certificate (the shortlived profile).
	var automate []string
	routed := map[string]bool{}
	for _, h := range append(acmeHosts, internalHosts...) {
		routed[h] = true
	}
	for _, c := range certs {
		if c.Host == "" || routed[c.Host] || slices.Contains(automate, c.Host) {
			continue
		}
		automate = append(automate, c.Host)
		issuer := obj{"module": "internal"}
		if c.TLS == "acme" {
			issuer = obj{"module": "acme"}
			if e.ACMEEmail != "" {
				issuer["email"] = e.ACMEEmail
			}
			if net.ParseIP(c.Host) != nil {
				issuer["profile"] = "shortlived"
			}
		}
		policies = append(policies, obj{"subjects": []string{c.Host}, "issuers": []obj{issuer}})
	}
	if len(policies) > 0 {
		tlsApp := obj{"automation": obj{"policies": policies}}
		if e.AskURL != "" {
			tlsApp["automation"].(obj)["on_demand"] = obj{"permission": obj{"module": "http", "endpoint": e.AskURL}}
		}
		if len(automate) > 0 {
			tlsApp["certificates"] = obj{"automate": automate}
		}
		apps["tls"] = tlsApp
	}
	cfg := obj{
		"admin": obj{"listen": e.adminListen, "config": obj{"persist": true}},
		"apps":  apps,
	}
	if e.AccessSocket != "" {
		// Access logs go only to the agent's socket (not the container log). soft_start
		// lets Caddy load the config and keep serving while the agent is not listening.
		cfg["logging"] = obj{"logs": obj{
			"default": obj{"exclude": []string{"http.log.access"}},
			"access": obj{
				"writer":  obj{"output": "net", "address": "unix/" + e.AccessSocket, "soft_start": true},
				"encoder": obj{"format": "json"},
				"include": []string{"http.log.access"},
			},
		}}
	}
	return cfg
}

// withEdgeTimeouts bounds what a client can hold open without sending a request: its headers must
// arrive within 15 seconds (a client trickling them in, slowloris, cannot tie up connections),
// and an idle keep-alive connection closes after two minutes. Bodies and responses have no limit:
// uploads, server-sent events and WebSockets run as long as they need.
func withEdgeTimeouts(server obj) obj {
	server["read_header_timeout"] = "15s"
	server["idle_timeout"] = "2m"
	return server
}
