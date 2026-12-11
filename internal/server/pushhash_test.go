package server

import (
	"fmt"
	"testing"

	"github.com/tayfunerbilen/servera/internal/protocol"
)

func TestHashDesiredStateDeterministic(t *testing.T) {
	a := protocol.DesiredState{
		Revision: 100,
		Networks: []protocol.Network{
			{Name: "servera-env-b", Subnet: "10.200.2.0/24"},
			{Name: "servera-env-a", Subnet: "10.200.1.0/24"},
		},
		Addresses: []protocol.Address{
			{Name: "srv-addr-web", Aliases: []string{"web.servera.internal", "web"}, Local: []string{"w-2", "w-1"}, Remote: []string{"10.127.0.3", "10.127.0.2"}},
			{Name: "srv-addr-api", Aliases: []string{"api", "api.servera.internal"}, Local: []string{"a-1"}},
		},
		Volumes: []protocol.Volume{{Name: "vol-b"}, {Name: "vol-a"}},
		Workloads: []protocol.Workload{
			{Name: "srv-web-1", Image: "img:1", Env: map[string]string{"B": "2", "A": "1"}, Aliases: []string{"b", "a"}, Mounts: []protocol.Mount{{Volume: "v2", Path: "/z"}, {Volume: "v1", Path: "/a"}}},
			{Name: "srv-api-0", Image: "img:2"},
		},
		Routes: []protocol.Route{
			{Host: "web.example.com", Upstreams: []string{"10.0.0.2:80", "10.0.0.1:80"}, TLS: "acme"},
			{Host: "api.example.com", Upstreams: []string{"10.0.0.3:8080"}, TLS: "acme"},
		},
		Proxies: []protocol.Proxy{
			{Name: "srv-proxy-b", Aliases: []string{"b.internal", "b"}, Target: "10.127.0.2:5432"},
			{Name: "srv-proxy-a", Aliases: []string{"a", "a.internal"}, Target: "10.127.0.3:6379"},
		},
		Mesh: &protocol.Mesh{
			Index:      1,
			Address:    "10.127.0.1/16",
			ListenPort: 51820,
			Peers: []protocol.MeshPeer{
				{Index: 3, PublicKey: "pk-3", AllowedIPs: []string{"10.200.3.0/24", "10.127.0.3/32"}},
				{Index: 2, PublicKey: "pk-2", AllowedIPs: []string{"10.127.0.2/32", "10.200.2.0/24"}},
			},
			EnvRules: []protocol.MeshEnvRule{
				{LocalSubnet: "10.200.2.0/24", PeerSubnets: []string{"10.201.2.0/24", "10.202.2.0/24"}},
				{LocalSubnet: "10.200.1.0/24", PeerSubnets: []string{"10.202.1.0/24", "10.201.1.0/24"}},
			},
			PublicTargets: []string{"10.200.1.5:80", "10.200.1.4:80"},
		},
		Takeover: &protocol.Takeover{
			Self:   "node-1",
			Secret: "sec",
			Listen: "10.127.0.1:9191",
			Peers:  map[string]string{"node-3": "10.127.0.3:9191", "node-2": "10.127.0.2:9191"},
			Registers: []protocol.TakeoverRegister{
				{Key: "db-2/env/1", Voters: []string{"node-3", "node-1", "node-2"}},
				{Key: "db-1/env/1", Voters: []string{"node-2", "node-1", "node-3"}},
			},
		},
	}

	// Same logical state with different Revision and reversed slice orders.
	b := protocol.DesiredState{
		Revision: 999999,
		Networks: []protocol.Network{
			{Name: "servera-env-a", Subnet: "10.200.1.0/24"},
			{Name: "servera-env-b", Subnet: "10.200.2.0/24"},
		},
		Addresses: []protocol.Address{
			{Name: "srv-addr-api", Aliases: []string{"api.servera.internal", "api"}, Local: []string{"a-1"}},
			{Name: "srv-addr-web", Aliases: []string{"web", "web.servera.internal"}, Local: []string{"w-1", "w-2"}, Remote: []string{"10.127.0.2", "10.127.0.3"}},
		},
		Volumes: []protocol.Volume{{Name: "vol-a"}, {Name: "vol-b"}},
		Workloads: []protocol.Workload{
			{Name: "srv-api-0", Image: "img:2"},
			{Name: "srv-web-1", Image: "img:1", Env: map[string]string{"A": "1", "B": "2"}, Aliases: []string{"a", "b"}, Mounts: []protocol.Mount{{Volume: "v1", Path: "/a"}, {Volume: "v2", Path: "/z"}}},
		},
		Routes: []protocol.Route{
			{Host: "api.example.com", Upstreams: []string{"10.0.0.3:8080"}, TLS: "acme"},
			{Host: "web.example.com", Upstreams: []string{"10.0.0.1:80", "10.0.0.2:80"}, TLS: "acme"},
		},
		Proxies: []protocol.Proxy{
			{Name: "srv-proxy-a", Aliases: []string{"a.internal", "a"}, Target: "10.127.0.3:6379"},
			{Name: "srv-proxy-b", Aliases: []string{"b", "b.internal"}, Target: "10.127.0.2:5432"},
		},
		Mesh: &protocol.Mesh{
			Index:      1,
			Address:    "10.127.0.1/16",
			ListenPort: 51820,
			Peers: []protocol.MeshPeer{
				{Index: 2, PublicKey: "pk-2", AllowedIPs: []string{"10.200.2.0/24", "10.127.0.2/32"}},
				{Index: 3, PublicKey: "pk-3", AllowedIPs: []string{"10.127.0.3/32", "10.200.3.0/24"}},
			},
			EnvRules: []protocol.MeshEnvRule{
				{LocalSubnet: "10.200.1.0/24", PeerSubnets: []string{"10.201.1.0/24", "10.202.1.0/24"}},
				{LocalSubnet: "10.200.2.0/24", PeerSubnets: []string{"10.202.2.0/24", "10.201.2.0/24"}},
			},
			PublicTargets: []string{"10.200.1.4:80", "10.200.1.5:80"},
		},
		Takeover: &protocol.Takeover{
			Self:   "node-1",
			Secret: "sec",
			Listen: "10.127.0.1:9191",
			Peers:  map[string]string{"node-2": "10.127.0.2:9191", "node-3": "10.127.0.3:9191"},
			Registers: []protocol.TakeoverRegister{
				{Key: "db-1/env/1", Voters: []string{"node-1", "node-2", "node-3"}},
				{Key: "db-2/env/1", Voters: []string{"node-1", "node-2", "node-3"}},
			},
		},
	}

	ha, err := hashDesiredState(a)
	if err != nil {
		t.Fatal(err)
	}
	hb, err := hashDesiredState(b)
	if err != nil {
		t.Fatal(err)
	}
	if ha != hb {
		t.Fatalf("equivalent DesiredStates produced different hashes: %x != %x", ha, hb)
	}
}

func TestHashDesiredStateSensitive(t *testing.T) {
	base := protocol.DesiredState{
		Revision: 1,
		Routes:   []protocol.Route{{Host: "app.example.com", Upstreams: []string{"10.0.0.1:80"}, TLS: "acme"}},
		Proxies:  []protocol.Proxy{{Name: "p1", Target: "10.127.0.2:5432"}},
		Mesh:     &protocol.Mesh{Index: 1, Address: "10.127.0.1/16"},
		Takeover: &protocol.Takeover{Self: "node-1", Registers: []protocol.TakeoverRegister{{Key: "k/1", Voters: []string{"node-1"}}}},
	}
	h0, err := hashDesiredState(base)
	if err != nil {
		t.Fatal(err)
	}

	// Changing a route upstream must change the hash.
	rChanged := base
	rChanged.Routes = []protocol.Route{{Host: "app.example.com", Upstreams: []string{"10.0.0.2:80"}, TLS: "acme"}}
	if h, _ := hashDesiredState(rChanged); h == h0 {
		t.Fatal("route change did not change hash")
	}

	// nil Addresses vs empty []Address{} must differ (nil means leave holders alone).
	aChanged := base
	aChanged.Addresses = []protocol.Address{}
	if h, _ := hashDesiredState(aChanged); h == h0 {
		t.Fatal("nil vs empty Addresses did not change hash")
	}

	// Takeover register change must change the hash.
	tChanged := base
	tChanged.Takeover = &protocol.Takeover{Self: "node-1", Registers: []protocol.TakeoverRegister{{Key: "k/2", Voters: []string{"node-1"}}}}
	if h, _ := hashDesiredState(tChanged); h == h0 {
		t.Fatal("takeover change did not change hash")
	}
}

func BenchmarkHashDesiredState(b *testing.B) {
	ds := protocol.DesiredState{Revision: 1}
	for i := 0; i < 50; i++ {
		ds.Workloads = append(ds.Workloads, protocol.Workload{
			Name:  fmt.Sprintf("srv-app-%02d", i),
			Image: "ghcr.io/example/app:latest",
			Env:   map[string]string{"PORT": "8080", "NODE_ENV": "production"},
		})
		ds.Routes = append(ds.Routes, protocol.Route{
			Host:      fmt.Sprintf("app-%02d.example.com", i),
			Upstreams: []string{fmt.Sprintf("10.200.0.%d:8080", i+2)},
			TLS:       "acme",
		})
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := hashDesiredState(ds); err != nil {
			b.Fatal(err)
		}
	}
}
