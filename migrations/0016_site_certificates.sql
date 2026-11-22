-- 0016_site_certificates: the site's TLS shape and the certificate metadata.
--
-- The certificate files live under /var/lib/saopanel/certs/<domain>/ and are
-- never stored in the database. This table only indexes what the panel needs
-- to answer "is there a certificate, when does it expire, and what was the
-- last failure". The private key is deliberately not represented here.
--
-- tls/force_https/hsts are site-shape switches, not certificate bytes:
--   tls          render the HTTPS server block
--   force_https  redirect the HTTP block except the ACME challenge
--   hsts         add Strict-Transport-Security to the TLS block (default off)

ALTER TABLE sp_sites ADD COLUMN tls         INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sp_sites ADD COLUMN force_https INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sp_sites ADD COLUMN hsts        INTEGER NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS sp_site_certificates (
    site_id            TEXT PRIMARY KEY,
    primary_domain     TEXT NOT NULL,
    domains            TEXT NOT NULL,             -- JSON array covered by the cert
    status             TEXT NOT NULL,             -- absent|pending|valid|expired|error
    not_before         INTEGER,
    not_after          INTEGER,
    serial             TEXT,
    fingerprint_sha256 TEXT,
    last_error         TEXT,
    issued_at          INTEGER,
    renewed_at         INTEGER,
    updated_at         INTEGER NOT NULL
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS sp_site_certificates_expiry
    ON sp_site_certificates(not_after);
