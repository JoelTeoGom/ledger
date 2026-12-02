#!/bin/bash
# Runs once, when the primary's data directory is created.
set -euo pipefail

# A slot per replica makes the primary keep the WAL a replica has not received yet.
psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
CREATE ROLE replicator WITH REPLICATION LOGIN PASSWORD 'replicator';
SELECT pg_create_physical_replication_slot(slot_name)
FROM unnest(ARRAY['zone_b', 'zone_c', 'region_2']) AS slot_name;
SQL

echo "host replication replicator all scram-sha-256" >> "$PGDATA/pg_hba.conf"
