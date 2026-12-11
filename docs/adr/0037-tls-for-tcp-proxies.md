# 0037. TLS for databases reached through a TCP proxy

- **Status:** Accepted
- **Date:** 2026-12-11

## Context

A TCP proxy publishes a service's port on the internet ([TCP proxies](../guides/tcp-proxy.md)).
For a database that means a client on a laptop or in another cloud sends its password and its data
across the internet. The proxy forwarded bytes as they came. Postgres, MongoDB and Valkey start
without TLS, so most of that traffic was plaintext. MySQL 8.4 and later and MariaDB 11.4 and later
make a self-signed certificate on their first start and encrypt when the client asks.

Railway answers this for Postgres alone, with its own image that makes a self-signed certificate
when the database is created. A self-signed certificate encrypts, but it cannot be verified, and
clients disagree about what to do with one. node-postgres treats `sslmode=require` as
`verify-full`, so a connection string that asks for TLS fails against a self-signed certificate,
while libpq-based clients accept it without checking anything.

The proxy is Servera's own code (`servera-agent proxy`). Its host name is either
`tcp.<base domain>` on the control-plane node or the node's public IP address on other nodes. The
edge on every node already obtains Let's Encrypt certificates, and since January 2026 Let's Encrypt
also issues certificates for IP addresses (six-day certificates only).

## Decision

1. **TLS ends at the TCP proxy.** The proxy speaks each database's own TLS negotiation and forwards
   the decrypted stream to the database on the node's environment network, which never leaves the
   node: a proxy runs only on the node that runs the service. No database is restarted or
   reconfigured, databases that already exist are covered the moment the agent is upgraded, and
   every engine is handled the same way.
2. **A certificate every client trusts.** The proxy presents the edge's certificate for its own
   host name: `tcp.<base domain>` from Let's Encrypt, or, on a node addressed by IP, Let's Encrypt's
   six-day IP-address certificate (the `shortlived` profile). The edge requests the name as soon as
   a proxy needs it (not on demand, since no HTTP request ever arrives for it). An installation
   without public certificates (`SERVERA_TLS_MODE=internal`, development) uses the edge's internal
   CA, whose root clients are given (the TCP proxy guide says how to read it).
3. **The proxy sees one key, not the edge's store.** The agent copies only that host's certificate
   and key from the edge into `/var/lib/servera/tcp-tls/` (mode 0600), and each proxy container
   mounts just that directory, read-only. The proxy reloads the files when they change, so renewals
   need no restart. A proxy reachable from the internet never holds the keys of other domains.
4. **Per protocol:**
   - **Postgres:** the proxy answers `SSLRequest` and accepts direct TLS (ALPN `postgresql`,
     Postgres 17 clients), declines `GSSENCRequest`, and passes `CancelRequest` through. The
     database sees a plain connection, so it does not offer SCRAM channel binding;
     `channel_binding=require` cannot be used through a proxy.
   - **MySQL and MariaDB:** the server speaks first, and a client that asks for TLS asks in its
     first packet. The proxy forwards that request to the database, opens TLS to the database's own
     certificate, and completes the client's TLS with the trusted certificate. The database
     therefore sees a secure connection (`caching_sha2_password` keeps working without RSA key
     exchange). A database that offers no TLS (MariaDB before 11.4 with its default settings) is
     passed through unchanged, and cannot require TLS.
   - **Redis (Valkey) and MongoDB:** TLS starts with the first byte. The proxy recognises a TLS
     record header (`0x16 0x03`), which neither protocol can start with, and terminates TLS; anything
     else is plaintext.
   - **Other services** (a game server, an MQTT broker) keep a raw TCP proxy: their protocols are
     theirs.
5. **Require TLS, on for new proxies.** Each proxy has a *Require TLS* setting. A refused plaintext
   client gets its protocol's own error ("this port requires TLS: connect with `sslmode=require`"),
   not a bare disconnect. New proxies require TLS. Proxies created before this release keep
   accepting plaintext, so no client that works today stops, until an owner turns it on; the
   dashboard shows which proxies still accept plaintext.
6. **Connection strings ask for TLS.** `DATABASE_PUBLIC_URL` ends in `?sslmode=require`,
   `REDIS_PUBLIC_URL` is `rediss://` and `MONGO_PUBLIC_URL` has `tls=true`. `MYSQL_PUBLIC_URL` stays
   as it is: MySQL clients write TLS options in incompatible ways, the common clients encrypt
   whenever the server offers it, and Require TLS refuses the others with an explanation. Turning
   Require TLS on rewrites a public URL that still has its old default value; a URL someone edited
   is left alone.
7. **The private network is unchanged.** Services reach databases on their environment network,
   which spans nodes over the encrypted WireGuard mesh ([ADR 0011](0011-multi-node.md)); nothing there goes through a TCP proxy.

## Alternatives considered

- **TLS in each database, as Railway does:** a restart for every existing database, a certificate
  inside each database's volume, and a rotation per engine (`pg_reload_conf`,
  `ALTER INSTANCE RELOAD TLS`, `rotateCertificates`, `CONFIG SET tls-cert-file`). With self-signed
  certificates it also breaks node-postgres and other verifying clients.
- **Terminating every protocol as raw TLS** (stunnel-style): Postgres and MySQL clients negotiate
  TLS inside their protocol and would not connect.
- **Caddy's layer-4 app** on the edge: a custom Caddy build, and Postgres and MySQL negotiation
  still need protocol-aware code.
- **Requiring TLS on existing proxies at upgrade:** the safest default, but it would break working
  clients without warning on an upgrade; owners turn it on per proxy instead.

## Consequences

- Clients that verify certificates work with the default connection strings, including
  node-postgres, and `sslmode=verify-full` works against the public host name.
- A node addressed by IP renews its certificate every few days. A renewal that fails leaves the
  previous certificate in place until it expires, as with HTTPS.
- `pg_stat_ssl` and MySQL's `Ssl_cipher` describe the hop from the proxy, not from the client.
- The edge needs port 80 or 443 reachable for the proxy's host name, which it already needs for
  HTTPS.
