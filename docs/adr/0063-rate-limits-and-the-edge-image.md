# 0063. Rate limits and the edge image

- **Status:** Accepted
- **Date:** 2026-12-15

## Context

The edge was the stock `caddy:2.11-alpine` image. A domain could not limit how often one client
calls it: a scraper or a broken client took whatever the service could give, and the advice was to
put Cloudflare in front. Caddy limits requests only through a module the stock image does not have,
and modules are compiled in.

## Decision

1. **Servera publishes its own edge image**, `servera-edge`: the official Caddy image with one
   module more, caddy-ratelimit (by Caddy's author), pinned to a commit and checked against the Go
   checksum database when it is built. Built, tested, signed and published by the release workflow,
   like the Postgres image, for amd64 and arm64.
2. **It is versioned on its own** (`images/edge/VERSION`, `<Caddy version>-<revision>`), and a
   release publishes it only when that changes. The compose files name the version, so an upgrade
   replaces the edge container (a few seconds without connections on each server) only when the edge
   itself changed, as a new Caddy patch release did before.
3. **A domain may have a rate limit**: so many requests per second, minute or hour from one client
   address, in a sliding window; beyond it the edge answers `429` before sign-in (ADR 0058) and
   before the service. It applies at once, without a deploy.
4. **The client is the connection's address, or Cloudflare's word for it** (`Cf-Connecting-Ip`)
   when the connection comes from one of Cloudflare's published addresses (trusted proxies), so a
   domain behind the orange cloud limits each visitor, not each Cloudflare server, and a client that
   connects directly cannot pose as another. The access logs get the same client address, and since
   2026-12-25 so do the services: `X-Forwarded-For` and `X-Real-IP` hold this one address, and other
   headers for it (`True-Client-Ip` and the like) hold the same where a request has them. With IPv6 a limit counts the /64
   around the address ([ADR 0136](0136-visitors-over-ipv6.md)).
5. **An edge without the module still serves**: Caddy refuses the whole configuration with an
   unknown module, so the agent loads it again without the limits and reports that the edge needs
   Servera's image.

## Alternatives considered

- **Limits in the agent**, as a proxy in front of Caddy: one more hop for every request, and a
  second HTTP stack to keep.
- **Every Servera release rebuilds the edge**: the edge would restart on every upgrade.
- **A DNS provider module now**, for wildcard certificates (ADR 0061): it needs the user's DNS
  provider and an API key; it is added with that feature, as a new edge version.

## Consequences

- Limits count per server: a service served by several servers lets a client make up to the limit
  on each. caddy-ratelimit can share counts through storage, approximately; not used.
- Keeping Caddy current is Servera's job: a Caddy security release needs a new edge version.
- Cloudflare's address list is in the agent; a change to it needs a Servera release.
