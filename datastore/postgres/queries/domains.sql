-- Domain reads for the management API. Domains decide nothing, so the
-- snapshot never holds them.

-- name: ListDomains :many
SELECT name, display_name, logo_url FROM domains WHERE newest_version IS NOT NULL ORDER BY name;
