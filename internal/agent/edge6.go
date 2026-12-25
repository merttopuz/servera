package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/moby/moby/client/pkg/versions"
)

// edge6Network carries the visitors who come to the server over IPv6 (ADR 0136). Servera's other networks
// have IPv4 only, and there Docker passes such a connection on itself: to the edge it comes from the
// network's gateway, the same address for every visitor. With an IPv6 address of its own the edge gets the
// connection as it is. Only the edge is on this network.
const edge6Network = "servera-edge6"

// edge6Every is how long the agent waits before it looks at the server's IPv6 again: it may be set up later,
// or no longer let the edge's visitors through.
const edge6Every = time.Hour

// edge6Tried is the last look at whether the edge can have the network.
type edge6Tried struct {
	start string // of the edge's container
	at    time.Time
	why   string // what was in the way, said once
}

// ensureEdge6 joins the edge to its IPv6 network where visitors can come over IPv6, and takes it off again
// where the network is in their way. It returns an error only for the log: without the network the edge
// serves everybody as before, and only does not know who they are.
func (a *Agent) ensureEdge6(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	r := a.runtime
	insp, err := r.docker.ContainerInspect(ctx, edgeContainer, client.ContainerInspectOptions{})
	if err != nil {
		return err
	}
	edge := insp.Container
	if edge.State == nil || edge.NetworkSettings == nil {
		return nil
	}
	joined := edge.NetworkSettings.Networks[edge6Network] != nil
	if !edge.State.Running {
		// Docker starts no container that has a network it could not set up, for example since IPv6 was
		// switched off in the kernel, and does not try again. One that was stopped has no error.
		if !joined || edge.State.Error == "" {
			return nil
		}
		a.log.Warn("the edge does not start; starting it without its IPv6 network", "err", edge.State.Error)
		if err := r.leaveEdge6(ctx); err != nil {
			return err
		}
		_, err := r.docker.ContainerStart(ctx, edge.ID, client.ContainerStartOptions{})
		return err
	}
	if !joined && !openOnIPv6(edge.NetworkSettings) {
		return nil
	}
	start := edge.ID + " " + edge.State.StartedAt
	if a.edge6.start == start && time.Since(a.edge6.at) < edge6Every {
		return nil
	}
	a.edge6.start, a.edge6.at = start, time.Now()
	// Docker 28 can make the network too, but takes the edge's IPv4 ports away for a moment to join it.
	if !joined && versions.LessThan(r.docker.ClientVersion(), "1.52") {
		a.edge6Not("Docker is older than 29")
		return nil
	}
	host, err := r.hostIPv6(ctx, a.cfg.AgentImage)
	if err != nil {
		return fmt.Errorf("look at the server's IPv6: %w", err)
	}
	if joined {
		if host.forwarding {
			return nil
		}
		a.edge6Not(notForwarded)
		return r.leaveEdge6(ctx)
	}
	if why := host.unfit(); why != "" {
		a.edge6Not(why)
		return nil
	}
	if !host.forwarding && a.edge6.why == notForwarded {
		return nil // whoever switched it off since the agent started means it: a new network would switch it on
	}
	// One that is left from before is made anew. After a start without IPv6 in the kernel Docker still names
	// the network, but no container can join it.
	_, _ = r.docker.NetworkRemove(ctx, edge6Network, client.NetworkRemoveOptions{})
	no, yes := false, true
	// Docker picks the addresses, from the range it made for this server (fd00::/8).
	if _, err := r.docker.NetworkCreate(ctx, edge6Network, client.NetworkCreateOptions{
		Driver: "bridge", EnableIPv4: &no, EnableIPv6: &yes, Labels: map[string]string{LabelManaged: "true"},
	}); err != nil {
		return fmt.Errorf("create the network %s: %w", edge6Network, err)
	}
	if !host.forwarding {
		// Docker enables it with the network, unless its settings say not to ("ip-forward": false).
		if host, err = r.hostIPv6(ctx, a.cfg.AgentImage); err != nil {
			return fmt.Errorf("look at the server's IPv6: %w", err)
		}
		if !host.forwarding {
			a.edge6Not(notForwarded)
			return nil
		}
	}
	if err := r.connect(ctx, edge6Network, edgeContainer, nil, netip.Addr{}); err != nil {
		return fmt.Errorf("join the edge to %s: %w", edge6Network, err)
	}
	a.edge6.why = ""
	a.log.Info("the edge joined its network for visitors over IPv6")
	return nil
}

// notForwarded is in the way where the server passes no IPv6 packets on: none would reach the edge.
const notForwarded = "the server does not pass IPv6 packets on (net.ipv6.conf.all.forwarding is 0)"

// leaveEdge6 takes the edge off its IPv6 network. Docker then passes the connections on itself again.
func (r *Runtime) leaveEdge6(ctx context.Context) error {
	_, err := r.docker.NetworkDisconnect(ctx, edge6Network, client.NetworkDisconnectOptions{Container: edgeContainer, Force: true})
	if err != nil {
		return fmt.Errorf("take the edge off %s: %w", edge6Network, err)
	}
	return nil
}

// edge6Not says once why visitors over IPv6 are not told apart.
func (a *Agent) edge6Not(why string) {
	if a.edge6.why != why {
		a.log.Info("visitors over IPv6 are not told apart", "why", why)
	}
	a.edge6.why = why
}

// openOnIPv6 reports whether Docker publishes one of the edge's ports on the server's IPv6 addresses. Behind
// a tunnel and on a private installation it is open on 127.0.0.1 only.
func openOnIPv6(s *container.NetworkSettings) bool {
	for _, bindings := range s.Ports {
		for _, b := range bindings {
			if ip := b.HostIP; ip.Is6() && !ip.Is4In6() && !ip.IsLoopback() {
				return true
			}
		}
	}
	return false
}

// hostIPv6 is what the agent has to know of the server's IPv6 before it makes a network with it.
type hostIPv6 struct {
	public     bool // it has an address that visitors can reach
	forwarding bool // it passes packets on between its interfaces
	routed     bool // it has a way out
	kernelRA   bool // and the kernel itself learned it from the router's announcements
}

// unfit says why the server gets no IPv6 network, or nothing when it does.
//
// With such a network Docker has the server pass IPv6 packets on. A kernel that learned its way out from
// the router's announcements forgets it at that moment, because a router does not listen to them: the
// server would lose IPv6 altogether (unless accept_ra is 2, which is not looked at). systemd-networkd and
// NetworkManager, which Ubuntu uses, listen themselves and keep it. Docker enables it only where it is
// off, so a server that does so already loses nothing.
func (h hostIPv6) unfit() string {
	switch {
	case !h.public || !h.routed:
		return "the server has no public IPv6 address"
	case h.kernelRA && !h.forwarding:
		return "the server's kernel takes its IPv6 route from the router's announcements, and would lose it"
	}
	return ""
}

// hostIPv6 reads the server's IPv6 addresses and routes, from a container of a moment on its network.
func (r *Runtime) hostIPv6(ctx context.Context, image string) (hostIPv6, error) {
	if err := r.ensureImage(ctx, image); err != nil {
		return hostIPv6{}, err
	}
	const name = "servera-edge6-look"
	_, _ = r.docker.ContainerRemove(ctx, name, client.ContainerRemoveOptions{Force: true})
	created, err := r.docker.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name:  name,
		Image: image,
		Config: &container.Config{
			// Where IPv6 is off there is none of these files.
			Entrypoint: []string{"sh", "-c", "cd /proc; cat sys/net/ipv6/conf/all/forwarding; echo --; cat net/if_inet6; echo --; cat net/ipv6_route; true"},
			Labels:     map[string]string{LabelManaged: "true", LabelKind: "exec"},
		},
		HostConfig: &container.HostConfig{
			NetworkMode: "host", CapDrop: []string{"ALL"}, SecurityOpt: []string{"no-new-privileges:true"}, ReadonlyRootfs: true,
		},
	})
	if err != nil {
		return hostIPv6{}, err
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, _ = r.docker.ContainerRemove(rctx, created.ID, client.ContainerRemoveOptions{Force: true})
	}()
	wait := r.docker.ContainerWait(ctx, created.ID, client.ContainerWaitOptions{Condition: container.WaitConditionNextExit})
	if _, err := r.docker.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		return hostIPv6{}, err
	}
	select {
	case err := <-wait.Error:
		return hostIPv6{}, err
	case <-wait.Result:
	}
	logs, err := r.docker.ContainerLogs(ctx, created.ID, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
	if err != nil {
		return hostIPv6{}, err
	}
	defer logs.Close()
	var out, stderr bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &stderr, logs); err != nil {
		return hostIPv6{}, err
	}
	return parseHostIPv6(out.String())
}

// The kernel's marks on a route (include/uapi/linux/ipv6_route.h, route.h).
const (
	routeUp       = 0x0001
	routeReject   = 0x0200
	routeAddrConf = 0x00040000 // the kernel made it from a router's announcement
)

// parseHostIPv6 reads /proc/sys/net/ipv6/conf/all/forwarding, /proc/net/if_inet6 and /proc/net/ipv6_route,
// divided by lines of "--".
func parseHostIPv6(s string) (hostIPv6, error) {
	parts := strings.Split(s, "--\n")
	if len(parts) != 3 {
		return hostIPv6{}, errors.New("unexpected answer")
	}
	h := hostIPv6{forwarding: strings.TrimSpace(parts[0]) == "1"}
	for line := range strings.Lines(parts[1]) {
		// 2a010db8000000000000000000000001 02 40 00 80 eth0: the address, and the scope as the fourth.
		f := strings.Fields(line)
		if len(f) == 6 && f[3] == "00" && slices.Contains([]string{"2", "3"}, f[0][:1]) {
			h.public = true
		}
	}
	nowhere := strings.Repeat("0", 32)
	for line := range strings.Lines(parts[2]) {
		// Destination, its length, source, its length, next hop, metric, references, uses, flags, interface.
		f := strings.Fields(line)
		if len(f) != 10 || f[0] != nowhere || f[1] != "00" || f[9] == "lo" {
			continue
		}
		flags, err := strconv.ParseUint(f[8], 16, 32)
		if err != nil || flags&routeUp == 0 || flags&routeReject != 0 {
			continue
		}
		h.routed = true
		if flags&routeAddrConf != 0 {
			h.kernelRA = true
		}
	}
	return h, nil
}
