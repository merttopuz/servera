# 0136. Visitors over IPv6 come with their own address

- **Status:** Accepted
- **Date:** 2026-12-25
- **Related:** [0009 Private networking](0009-networking.md), [0063 Rate limits and the edge image](0063-rate-limits-and-the-edge-image.md),
  [0086 An installation with no public server](0086-an-installation-with-no-public-server.md), [0111 Passkeys](0111-passkeys.md)

## Context

Servera's Docker networks have IPv4 only. Docker still opens ports 80 and 443 on the server's IPv6 addresses, but it cannot
hand such a connection to a container without an IPv6 address. A small program of Docker's takes it and opens a new one over
IPv4. To the edge every visitor who comes straight over IPv6 is then the network's gateway: one address for all of them.
A rate limit counts them as one, the access log cannot tell them apart, and apps that go by the address do the same.
Behind Cloudflare it does not happen where the domain has an `A` record: Cloudflare then comes over IPv4 and says who the
visitor is.

## Decision

1. **The edge gets a second network with IPv6 only,** `servera-edge6`. Nothing else is on it. Docker then hands the connection
   on as it is. The networks of the environments, `servera-system` and everything between services stay as they are.
2. **The agent makes the network and joins the edge to it while it runs,** as it does with the networks of the environments.
   So servers that exist get it with the upgrade, without a new edge container. Requests over IPv4 do not notice. Connections
   over IPv6 that are open at that moment close, once.
3. **Only where it is of use:** a port of the edge is open on IPv6, so not behind a tunnel and not on a private installation,
   and the server has a public IPv6 address and a route out. The agent looks when the edge starts and then every hour, as
   IPv6 may be set up later. It takes Docker 29 or newer: Docker 28 closes the edge's IPv4 ports for a moment to join it.
4. **Not where the server could lose IPv6.** With such a network, Docker has the server pass IPv6 packets on between its
   interfaces. A Linux kernel that learned its route from the router's announcements forgets it at that moment (unless
   `accept_ra` is 2). Ubuntu's systemd-networkd listens to the announcements itself and keeps the route, and so do servers
   with a fixed route. Where the kernel does it, the agent changes nothing and says so in its log. It writes no kernel
   setting itself.
5. **It never stands in the way.** Where a step fails, the edge serves as before. Visitors now need the server to pass IPv6
   packets on, so the edge joins only once it does, and leaves the network again when the hourly look finds that it no longer
   does. Docker does not start a container with a network that it cannot set up, as happens once IPv6 is switched off in the
   kernel. The agent then takes the edge off the network and starts it. Docker still names the network
   then, but nothing can join it any more, so the agent never joins one that is left from before: it makes it anew.
6. **Limits count an IPv6 visitor by the /64 around the address.** That is what a visitor usually gets, and all of it is theirs
   to choose addresses from. Some hosting providers share one /64 between customers, who then count as one. It holds for the
   rate limits of domains, also behind Cloudflare, and for attempts to sign in.

## Alternatives considered

- **IPv6 on `servera-system`, in the compose file.** Docker cannot add it to a network that exists. Every container of Servera
  would have to stop, and it would give IPv6 to containers that have no use for it.
- **The edge on the host's network.** It would see every address, but would also reach every port of the server, and could
  not find services by name.
- **The PROXY protocol from a program of ours in front of the edge.** One more piece in the way of every request.
- **`net.ipv6.conf.….accept_ra=2` where the kernel listens to announcements.** It would keep the route, but changes the
  server's own network settings, and one mistake there cuts the server off.

## Consequences

- Measured on Ubuntu 26.04 with Docker 29: of 320 requests, half over IPv6, none failed while the edge joined. A server whose
  networkd took its route from announcements kept it on 24.04 and 26.04, also when networkd started again. One whose kernel
  took it lost it at once, which is what point 4 is for.
- Tried on 26.04: the edge is on its network after a restart of the edge, of Docker and of the server. With
  forwarding switched off it left the network when the agent looked, and visitors were served again. With IPv6 switched off in
  the kernel, the server came back and served over IPv4 without help, and with IPv6 again the edge was back on its network.
- Requests over IPv6 now pass Docker's firewall rules, as those over IPv4 always did, and not those of the host for incoming
  connections. Closing ports 80 and 443 in `ufw` for IPv6 alone no longer has an effect on the edge.
- With `"ip6tables": false` in Docker's settings, visitors stay one address, and Docker has the server pass IPv6 packets on
  without closing that way for other traffic. Whoever sets it writes the server's firewall rules themself.
- A request from the server itself to its public IPv6 address comes with that address, one to `[::1]` from the gateway of the
  new network.
- The edge itself may now connect out over IPv6, for example for a certificate.
- The upgrade-path test gives its server an IPv6 address and looks at what a visitor is seen as, after the upgrade and after
  the edge was made anew.
