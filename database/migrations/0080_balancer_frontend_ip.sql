-- Existing listeners stay on IPv4 until the operator explicitly enables both families.
ALTER TABLE balancer_pools ADD COLUMN IF NOT EXISTS frontend_ip_version VARCHAR(8) NOT NULL DEFAULT 'ipv4'
    CHECK (frontend_ip_version IN ('ipv4', 'dual'));
