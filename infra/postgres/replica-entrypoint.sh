#!/bin/bash
# A replica starts as a byte copy of the primary and then streams its WAL.
# REPLICA_NAME is its replication slot and the application_name the primary sees.
set -euo pipefail

if [ ! -s "$PGDATA/PG_VERSION" ]; then
    until pg_basebackup --host=postgres --username=replicator --pgdata="$PGDATA" \
        --wal-method=stream --slot="$REPLICA_NAME" --checkpoint=fast; do
        echo "waiting for the primary"
        rm -rf "${PGDATA:?}"/*
        sleep 2
    done
    touch "$PGDATA/standby.signal"
    chmod 700 "$PGDATA"
fi

exec postgres \
    -c primary_conninfo="host=postgres user=replicator password=$PGPASSWORD application_name=$REPLICA_NAME" \
    -c primary_slot_name="$REPLICA_NAME"
