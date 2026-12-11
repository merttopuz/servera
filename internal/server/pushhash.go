package server

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"slices"

	"github.com/tayfunerbilen/servera/internal/protocol"
)

// hashDesiredState returns a deterministic SHA-256 digest of ds covering every field except
// Revision. Map-derived slices are cloned and sorted so iteration order never causes spurious
// hash changes or redundant WebSocket pushes.
func hashDesiredState(ds protocol.DesiredState) ([32]byte, error) {
	ds.Revision = 0

	if len(ds.Networks) > 0 {
		ds.Networks = slices.Clone(ds.Networks)
		slices.SortFunc(ds.Networks, func(a, b protocol.Network) int {
			return cmp.Compare(a.Name, b.Name)
		})
	}
	if len(ds.Addresses) > 0 {
		ds.Addresses = slices.Clone(ds.Addresses)
		for i := range ds.Addresses {
			ds.Addresses[i].Aliases = sortedStrings(ds.Addresses[i].Aliases)
			ds.Addresses[i].Local = sortedStrings(ds.Addresses[i].Local)
			ds.Addresses[i].Remote = sortedStrings(ds.Addresses[i].Remote)
		}
		slices.SortFunc(ds.Addresses, func(a, b protocol.Address) int {
			return cmp.Compare(a.Name, b.Name)
		})
	}
	if len(ds.Volumes) > 0 {
		ds.Volumes = slices.Clone(ds.Volumes)
		slices.SortFunc(ds.Volumes, func(a, b protocol.Volume) int {
			return cmp.Compare(a.Name, b.Name)
		})
	}
	if len(ds.Workloads) > 0 {
		ds.Workloads = slices.Clone(ds.Workloads)
		for i := range ds.Workloads {
			ds.Workloads[i].Aliases = sortedStrings(ds.Workloads[i].Aliases)
			if len(ds.Workloads[i].Mounts) > 0 {
				ds.Workloads[i].Mounts = slices.Clone(ds.Workloads[i].Mounts)
				slices.SortFunc(ds.Workloads[i].Mounts, func(a, b protocol.Mount) int {
					return cmp.Compare(a.Path, b.Path)
				})
			}
		}
		slices.SortFunc(ds.Workloads, func(a, b protocol.Workload) int {
			return cmp.Compare(a.Name, b.Name)
		})
	}
	if len(ds.Routes) > 0 {
		ds.Routes = slices.Clone(ds.Routes)
		for i := range ds.Routes {
			ds.Routes[i].Upstreams = sortedStrings(ds.Routes[i].Upstreams)
		}
		slices.SortFunc(ds.Routes, func(a, b protocol.Route) int {
			if c := cmp.Compare(a.Host, b.Host); c != 0 {
				return c
			}
			if c := cmp.Compare(a.ServiceID, b.ServiceID); c != 0 {
				return c
			}
			return cmp.Compare(a.EnvironmentID, b.EnvironmentID)
		})
	}
	if len(ds.Proxies) > 0 {
		ds.Proxies = slices.Clone(ds.Proxies)
		for i := range ds.Proxies {
			ds.Proxies[i].Aliases = sortedStrings(ds.Proxies[i].Aliases)
		}
		slices.SortFunc(ds.Proxies, func(a, b protocol.Proxy) int {
			return cmp.Compare(a.Name, b.Name)
		})
	}
	if ds.Mesh != nil {
		m := *ds.Mesh
		if len(m.Peers) > 0 {
			m.Peers = slices.Clone(m.Peers)
			for i := range m.Peers {
				m.Peers[i].AllowedIPs = sortedStrings(m.Peers[i].AllowedIPs)
			}
			slices.SortFunc(m.Peers, func(a, b protocol.MeshPeer) int {
				return cmp.Compare(a.PublicKey, b.PublicKey)
			})
		}
		if len(m.EnvRules) > 0 {
			m.EnvRules = slices.Clone(m.EnvRules)
			for i := range m.EnvRules {
				m.EnvRules[i].PeerSubnets = sortedStrings(m.EnvRules[i].PeerSubnets)
			}
			slices.SortFunc(m.EnvRules, func(a, b protocol.MeshEnvRule) int {
				return cmp.Compare(a.LocalSubnet, b.LocalSubnet)
			})
		}
		m.PublicTargets = sortedStrings(m.PublicTargets)
		ds.Mesh = &m
	}
	if ds.Takeover != nil {
		tk := *ds.Takeover
		if len(tk.Registers) > 0 {
			tk.Registers = slices.Clone(tk.Registers)
			for i := range tk.Registers {
				tk.Registers[i].Voters = sortedStrings(tk.Registers[i].Voters)
			}
			slices.SortFunc(tk.Registers, func(a, b protocol.TakeoverRegister) int {
				return cmp.Compare(a.Key, b.Key)
			})
		}
		ds.Takeover = &tk
	}

	raw, err := json.Marshal(ds)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(raw), nil
}

func sortedStrings(in []string) []string {
	if len(in) <= 1 {
		return in
	}
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}
