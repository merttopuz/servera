-- TLS for databases reached through a TCP proxy (ADR 0037).

-- +goose Up
-- Proxies that already exist keep accepting plaintext until an owner turns this on; new ones
-- require TLS.
ALTER TABLE tcp_proxies ADD COLUMN require_tls boolean NOT NULL DEFAULT false;
ALTER TABLE tcp_proxies ALTER COLUMN require_tls SET DEFAULT true;

-- +goose Down
ALTER TABLE tcp_proxies DROP COLUMN require_tls;
