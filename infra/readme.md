# infra

The local infrastructure every service shares, started from the repo root with `docker compose`. For now it is the ledger database: one primary and three replicas.

| Service | Port | Role |
|---|---|---|
| `postgres` | `5433` | primary, the only one that accepts writes |
| `replica-zone-b` | `5434` | synchronous replica, another zone of the region |
| `replica-zone-c` | `5435` | synchronous replica, another zone of the region |
| `replica-region-2` | `5436` | asynchronous replica, another region |

The services connect to the primary only. The replicas are read-only.

## Replication

**Physical streaming.** A replica starts as a byte copy of the primary (`pg_basebackup`) and then applies its WAL. It is the same database, not a copy rebuilt from events. Each replica has a replication slot, so the primary keeps the WAL a replica has not received yet.

**Two synchronous zones, quorum of one.** `synchronous_standby_names = 'ANY 1 (zone_b, zone_c)'`: a commit returns once one of the two zone replicas has it on disk. Losing the primary loses no confirmed transfer (RPO = 0), and losing one zone replica does not stop writes. `region_2` stays asynchronous: waiting for another region would break latency, so losing a whole region may lose the last few transfers.

**CP, not AP.** With both zone replicas down, commits wait instead of going on without a copy. The ledger stops writing rather than risk confirming money it could lose.

**No automatic failover yet.** If the primary dies, a replica must be promoted by hand and the others pointed at it.

## Check it

```bash
docker compose exec postgres psql -U ledger -d ledger \
  -c "SELECT application_name, state, sync_state FROM pg_stat_replication"
```

`zone_b` and `zone_c` show `quorum`, `region_2` shows `async`.

## Failure drills

Measured locally with the transfer-service running:

| Drill | Result |
|---|---|
| All replicas up | `201` in ~20 ms |
| `docker compose stop replica-zone-b` | `201` in ~5 ms: `zone_c` is enough for the quorum |
| Both zone replicas stopped | the request waits with the commit pending; a client that gives up after 3 s gets nothing back |
| `docker compose start replica-zone-b` while a request waits | the waiting request completes with `201` |
| Retry, with the same key, of the request the client gave up on | `200` with the transfer: it had committed |

**A cancelled wait is not a rollback.** When the client gives up, the service cancels the query, but the commit is already in the primary's WAL: Postgres only stops waiting for the replica, and other sessions already see the row. The service logs `context canceled` and the client never learns the outcome. That is why a transfer is retried with the same idempotency key, never with a new one. If that retry arrives while both zone replicas are still down, it reads the locally committed transfer and answers `200` for something no replica holds yet.

## Reset

The primary's replication setup runs only when its volume is created. To start from scratch:

```bash
docker compose --profile seed down -v
docker compose up -d
docker compose --profile seed up seed
```
