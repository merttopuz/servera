package agent

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"

	"github.com/servera-build/servera/internal/protocol"
)

const (
	address6 = "2a010db8000000000000000000000001 02 40 00 80 eth0\nfe80000000000000505555fffe80f84b 02 40 20 80 eth0\n00000000000000000000000000000001 01 80 10 80 lo\n"
	nowhere6 = "00000000000000000000000000000000 00 00000000000000000000000000000000 00 "
	reject6  = nowhere6 + "00000000000000000000000000000000 ffffffff 00000001 00000000 00200200 lo\n"
	gateway6 = nowhere6 + "fe800000000000000000000000000001 00000400 00000001 00000000 "
)

// Which servers get the network: the ones that visitors reach over IPv6, unless their kernel would lose its
// way out with it. The routes are as Ubuntu 24.04 and 26.04 show them.
func TestHostIPv6(t *testing.T) {
	for name, c := range map[string]struct {
		in  string
		fit bool
	}{
		"a fixed route": {"0\n--\n" + address6 + "--\n" + gateway6 + "00000003 eth0\n" + reject6, true},
		"systemd-networkd took it from the router":   {"0\n--\n" + address6 + "--\n" + gateway6 + "00400003 eth0\n" + reject6, true},
		"the kernel took it from the router":         {"0\n--\n" + address6 + "--\n" + gateway6 + "00450003 eth0\n" + reject6, false},
		"the kernel did, and passes packets already": {"1\n--\n" + address6 + "--\n" + gateway6 + "00450003 eth0\n" + reject6, true},
		"no way out":        {"0\n--\n" + address6 + "--\n" + reject6, false},
		"a private address": {"0\n--\n" + strings.Replace(address6, "2a01", "fd01", 1) + "--\n" + gateway6 + "00000003 eth0\n", false},
		"IPv6 off":          {"--\n--\n", false},
	} {
		h, err := parseHostIPv6(c.in)
		if err != nil || (h.unfit() == "") != c.fit {
			t.Errorf("%s: %+v, %q, %v", name, h, h.unfit(), err)
		}
	}
	if _, err := parseHostIPv6("sh: cat: not found"); err == nil {
		t.Error("took an answer of something else")
	}
}

func TestOpenOnIPv6(t *testing.T) {
	for want, ips := range map[bool][][]string{true: {{"0.0.0.0", "::"}, {"2001:db8::1"}}, false: {{"0.0.0.0"}, {"127.0.0.1"}, {"127.0.0.1", "::1"}, {}}} {
		for _, list := range ips {
			var bindings []network.PortBinding
			for _, ip := range list {
				bindings = append(bindings, network.PortBinding{HostIP: netip.MustParseAddr(ip), HostPort: "80"})
			}
			if got := openOnIPv6(&container.NetworkSettings{Ports: network.PortMap{network.MustParsePort("80/tcp"): bindings}}); got != want {
				t.Errorf("%v: %v", list, got)
			}
		}
	}
}

// The edge joins its network once, with its default route kept; a server that is not fit for it is asked
// again after an hour, and an edge that was started again at once. It never keeps visitors out: the edge
// leaves it where the server passes nothing on, and starts without it where Docker cannot set it up.
func TestEnsureEdge6(t *testing.T) {
	var log []string
	joined, made, started, host := false, false, "1", "0\n--\n--\n"
	forwards, failed := true, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		body, _ := io.ReadAll(r.Body)
		answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch {
		case path == "containers/"+edgeContainer+"/json":
			nets := map[string]any{systemNetwork: map[string]any{}}
			if joined {
				nets[edge6Network] = map[string]any{}
			}
			answer(map[string]any{"Id": "e", "State": map[string]any{"Running": failed == "", "Error": failed, "StartedAt": started}, "NetworkSettings": map[string]any{
				"Networks": nets, "Ports": map[string]any{"80/tcp": []any{map[string]any{"HostIp": "::", "HostPort": "80"}}}}})
		case strings.HasPrefix(path, "images/"):
			answer(map[string]any{"Id": "sha256:1"})
		case path == "containers/create":
			log = append(log, "look")
			answer(map[string]any{"Id": "l"})
		case path == "containers/l/wait":
			answer(map[string]any{"StatusCode": 0})
		case path == "containers/l/logs":
			w.Header().Set("Content-Type", "application/vnd.docker.multiplexed-stream")
			head := []byte{1, 0, 0, 0, 0, 0, 0, 0}
			binary.BigEndian.PutUint32(head[4:], uint32(len(host)))
			_, _ = w.Write(append(head, host...))
		case path == "networks/"+edge6Network && r.Method == http.MethodDelete:
			if !made {
				w.WriteHeader(http.StatusNotFound)
				answer(map[string]any{"message": "network not found"})
				return
			}
			made, log = false, append(log, "remove")
			w.WriteHeader(http.StatusNoContent)
		case path == "networks/create":
			var in network.CreateRequest
			_ = json.Unmarshal(body, &in)
			if in.EnableIPv4 == nil || *in.EnableIPv4 || in.EnableIPv6 == nil || !*in.EnableIPv6 || in.Labels[LabelManaged] != "true" {
				t.Errorf("made %s", body)
			}
			made, log = true, append(log, "make")
			if forwards {
				host = "1" + host[1:]
			}
			answer(map[string]any{"Id": "n"})
		case path == "networks/"+edge6Network+"/connect":
			if !strings.Contains(string(body), `"GwPriority":-1`) {
				t.Errorf("joined with %s", body)
			}
			joined, log = true, append(log, "join")
			answer(map[string]any{})
		case path == "networks/"+edge6Network+"/disconnect":
			joined, log = false, append(log, "leave")
		case path == "containers/e/start":
			failed, log = "", append(log, "start")
			w.WriteHeader(http.StatusNoContent)
		default:
			answer(map[string]any{})
		}
	}))
	defer srv.Close()
	newAgent := func(api string) *Agent {
		c, err := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion(api))
		if err != nil {
			t.Fatal(err)
		}
		quiet := slog.New(slog.DiscardHandler)
		return &Agent{log: quiet, runtime: NewRuntime(c, quiet, []string{edgeContainer}), cfg: Config{AgentImage: "agent:1"}}
	}
	step := func(a *Agent, when, want string) {
		t.Helper()
		log = nil
		if err := a.ensureEdge6(t.Context()); err != nil {
			t.Errorf("%s: %v", when, err)
		}
		if got := strings.Join(log, " "); got != want {
			t.Errorf("%s: %q, want %q", when, got, want)
		}
	}
	hour := func(a *Agent) { a.edge6.at = a.edge6.at.Add(-2 * time.Hour) }
	step(newAgent("1.51"), "Docker 28", "")
	a := newAgent("1.52")
	step(a, "no IPv6", "look")
	host = "0\n--\n" + address6 + "--\n" + gateway6 + "00000003 eth0\n"
	step(a, "a moment later", "")
	hour(a)
	step(a, "IPv6 since", "look make look join")
	step(a, "on it", "")
	joined, started = false, "2"
	step(a, "a new edge", "look remove make join")
	hour(a)
	step(a, "an hour later", "look")
	host = "0" + host[1:]
	hour(a)
	step(a, "forwarding switched off", "look leave")
	hour(a)
	step(a, "still off", "look")
	a = newAgent("1.52")
	step(a, "the server started again, the network unused", "look remove make look join")
	joined, forwards, host = false, false, "0"+host[1:]
	a = newAgent("1.52")
	step(a, "Docker does not switch it on", "look remove make look")
	hour(a)
	step(a, "nor an hour later", "look")
	failed = "failed to set up container networking"
	step(a, "stopped with another error", "")
	joined = true
	step(a, "Docker cannot set the network up", "leave start")
}

// Caddy counts a client by the same network as the control plane does: whatever address somebody takes from
// their /64, however short it is written, it is one client, and another /64 is another.
func TestClientNetwork(t *testing.T) {
	m := clientNetwork()
	key := func(ip netip.Addr) string {
		for _, x := range m["mappings"].([]obj) {
			re, s := regexp.MustCompile(x["input_regexp"].(string)), ip.String()
			if at := re.FindStringSubmatchIndex(s); at != nil {
				return string(re.ExpandString(nil, x["outputs"].([]string)[0], s, at))
			}
		}
		return ip.String()
	}
	keys, networks := map[netip.Prefix]string{}, map[string]netip.Prefix{}
	// Every pattern of zeros in the eight groups, with two values for the others.
	for zeros := range 256 {
		for _, v := range []uint16{1, 0x2a01} {
			var b [16]byte
			for g := range 8 {
				if zeros&(1<<g) == 0 {
					binary.BigEndian.PutUint16(b[2*g:], v)
				}
			}
			ip := netip.AddrFrom16(b)
			if b[0] == 0 && b[1] == 0 {
				continue // nobody has an address that starts with a group of zeros
			}
			net, _ := ip.Prefix(64)
			k := key(ip)
			if had, ok := keys[net]; ok && had != k {
				t.Errorf("%s is %s, others of %s are %s", ip, k, net, had)
			}
			if had, ok := networks[k]; ok && had != net {
				t.Errorf("%s is %s, as those of %s are", ip, k, had)
			}
			keys[net], networks[k] = k, net
		}
	}
	if len(keys) < 16 || key(netip.MustParseAddr("203.0.113.7")) != "203.0.113.7" || key(netip.MustParseAddr("2001:db8::7")) != "2001:db8:0:0" {
		t.Errorf("%d networks: %v", len(keys), keys)
	}
	h := rateLimit("a.example.com", protocol.RateLimit{Requests: 1, WindowSeconds: 1})
	if len(h) != 2 || !slices.Equal(h[0]["destinations"].([]string), []string{h[1]["rate_limits"].(obj)["a.example.com"].(obj)["key"].(string)}) {
		t.Errorf("the limit does not count by what the first handler gives: %v", h)
	}
}
