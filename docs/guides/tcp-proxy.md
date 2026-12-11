# TCP proxies: public ports for databases and non-HTTP services

HTTP services get domains through the edge. Everything else (a database you want to open from
your laptop, a game server, an MQTT broker) can get a **TCP proxy**: a public port on the node that
runs the service, forwarded to a port inside the service. This is Railway's TCP proxy, with the
same variables.

## Create one

Dashboard: service → Settings → **TCP proxy** → *Enable public access* (databases) or *Add TCP
proxy* (other services, enter the port the service listens on).

```bash
servera tcp-proxy create -s Postgres            # databases: their own port by default
servera tcp-proxy create -s mqtt --port 1883
servera tcp-proxy list -s Postgres              # tcp.apps.example.com:24817 → 5432, TLS required
servera tcp-proxy update 24817 -s Postgres --require-tls=false
servera tcp-proxy delete 24817 -s Postgres -y
```

MCP: `create-tcp-proxy`, `list-tcp-proxies`, `update-tcp-proxy`, `delete-tcp-proxy`.

Public ports come from `SERVERA_TCP_PROXY_PORTS` (default `20000-29999`) and are unique across
the installation, so a proxy keeps its port when the service moves to another node.

## Address and variables

| Variable (on the proxied service) | Value |
|---|---|
| `SERVERA_TCP_PROXY_DOMAIN` (`RAILWAY_TCP_PROXY_DOMAIN`) | host to connect to |
| `SERVERA_TCP_PROXY_PORT` (`RAILWAY_TCP_PROXY_PORT`) | public port |
| `SERVERA_TCP_APPLICATION_PORT` (`RAILWAY_TCP_APPLICATION_PORT`) | port inside the service |

The host is `SERVERA_TCP_PROXY_DOMAIN` of the server configuration (default `tcp.<base domain>`,
which the wildcard DNS record already covers) when the service runs on the control-plane node, and
the node's public address when it runs on another node. Databases also get a ready-made connection
string while they have a proxy, named as in Railway's templates: `DATABASE_PUBLIC_URL` (Postgres,
ending in `?sslmode=require`), `MYSQL_PUBLIC_URL`, `REDIS_PUBLIC_URL` (`rediss://`) and
`MONGO_PUBLIC_URL` (`/?tls=true`). It is removed with the proxy unless you edited it. Services that
reference these variables pick up changes on their next deployment.

Railway projects imported with their TCP proxies get new proxies automatically; their
`DATABASE_PUBLIC_URL` keeps working because the `RAILWAY_TCP_PROXY_*` names resolve. Clients
outside Servera must switch to the new host and port.

## TLS for databases

A database's TCP proxy encrypts the connection with TLS
([ADR 0037](../adr/0037-tls-for-tcp-proxies.md)). It speaks each database's own way of starting TLS,
so clients connect as they would to a managed database, and it presents a certificate for its own
host name that clients can verify:

- `tcp.<base domain>`: a Let's Encrypt certificate, like the dashboard's.
- A node addressed by its IP: Let's Encrypt's certificate for an IP address, valid six days and
  renewed every few days by the edge.
- An installation with `SERVERA_TLS_MODE=internal` (no public certificates): the edge's own CA. Give
  clients its root, from the control plane's server:
  `docker exec servera-edge cat /data/caddy/pki/authorities/local/root.crt > servera-ca.pem`.

| Database | Connect with TLS | Verify the host name too |
|---|---|---|
| Postgres | `sslmode=require` (in `DATABASE_PUBLIC_URL`) | `sslmode=verify-full` |
| MySQL, MariaDB | `--ssl-mode=REQUIRED` (most clients ask for TLS on their own) | `--ssl-mode=VERIFY_IDENTITY` |
| Redis (Valkey) | `rediss://` (in `REDIS_PUBLIC_URL`), `redis-cli --tls` | on by default |
| MongoDB | `tls=true` (in `MONGO_PUBLIC_URL`) | on by default |

node-postgres checks the certificate when the URL says `sslmode=require`, which works because the
certificate is a real one. Postgres 17's direct TLS (`sslnegotiation=direct`) works too.

**Require TLS** (service → Settings → Public network, or `servera tcp-proxy update`) refuses clients
that do not encrypt, with an error that says so: `this port requires TLS: connect with
sslmode=require`. It is on for every proxy created since v0.1.0-rc.10. A proxy created earlier lets
plaintext clients in until you turn it on, and the dashboard marks it with an open lock; turning it
on also moves its `*_PUBLIC_URL` to the TLS form if you had not edited it, so update clients outside
Servera that copied the old one.

What to know:

- The database sees the connection from the proxy, which runs on the same server. MySQL and MariaDB
  see TLS on that hop as well; Postgres, Redis and MongoDB see a plain local connection, so
  `pg_stat_ssl` says `false` and Postgres does not offer SCRAM channel binding
  (`channel_binding=require` cannot be used through a proxy).
- A MariaDB older than 11.4 has no TLS of its own, so its proxy forwards plaintext whatever the
  setting says.
- Turning Require TLS on or off restarts the proxy: open connections through it are dropped once.
- Proxies of other services (a game server, an MQTT broker) forward raw TCP: their protocol is
  theirs, and so is its encryption.

## How it works

The agent on the node that runs the service starts a small proxy container
(`srv-tcp-<service>-<port>`, the agent image running `servera-agent proxy`). It publishes the
public port through Docker's default bridge and joins the service's environment network only to
dial the service by its private name, so it follows replicas and redeploys and never exposes the
environment network itself; the mesh firewall keeps container ranges closed to outside traffic.
With several replicas, connections are spread by Docker's DNS round-robin.

For a database, the edge keeps a certificate for the proxy's host name, and the agent copies just
that certificate and its key into `/var/lib/servera/tcp-tls/`, which is all the proxy container
mounts (read-only); it never sees the keys of other domains. Renewals reach the proxy within a
minute, without a restart.

## Security

A TCP proxy makes the service reachable from the whole internet. For databases that means anyone
who has the password can connect: the generated passwords are long and random, keep them that way,
and remove the proxy when you no longer need it. Prefer `servera connect` (a shell inside the
container, no open port) for one-off queries. Keep **Require TLS** on, so no client sends the
password in plain text.

The installer opens the default range in `ufw`; Docker-published ports bypass `ufw` in any case,
so a cloud firewall in front of the server is the place to restrict source addresses.
