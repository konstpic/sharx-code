-- IP address family selection and IPv4/IPv6 checks for nodes and balancers.
--
-- nodes.ip_version         which address the panel uses for API calls: auto (Address, or OS DNS), ipv4, ipv6
-- nodes.address_ipv6       optional IPv6 API URL, e.g. http://[2a12:bec4::1]:8080 (used when ip_version=ipv6)
-- nodes.ip_check           last IPv4/IPv6 reachability probe result (JSON), shown in the nodes list
-- nodes.iface_ipv4/ipv6    interface addresses reported by the node worker (/api/v1/status "interfaces", JSON array)
-- balancers.ip_version / api_address_ipv6   the same switch for the balancer agent API address
-- balancer_pools.backend_ip_version         address family the balancer uses to reach pool members (auto|ipv4|ipv6)
--
-- Idempotent: safe to run multiple times.

ALTER TABLE nodes ADD COLUMN IF NOT EXISTS ip_version VARCHAR(8) NOT NULL DEFAULT 'auto';
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS address_ipv6 VARCHAR(512) NOT NULL DEFAULT '';
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS ip_check TEXT NOT NULL DEFAULT '';
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS iface_ipv4 TEXT NOT NULL DEFAULT '';
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS iface_ipv6 TEXT NOT NULL DEFAULT '';

ALTER TABLE balancers ADD COLUMN IF NOT EXISTS ip_version VARCHAR(8) NOT NULL DEFAULT 'auto';
ALTER TABLE balancers ADD COLUMN IF NOT EXISTS api_address_ipv6 VARCHAR(512) NOT NULL DEFAULT '';
ALTER TABLE balancers ADD COLUMN IF NOT EXISTS ip_check TEXT NOT NULL DEFAULT '';

ALTER TABLE balancer_pools ADD COLUMN IF NOT EXISTS backend_ip_version VARCHAR(8) NOT NULL DEFAULT 'auto';
