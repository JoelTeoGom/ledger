# ledger

The money core of a wallet, written in Go. Every transfer is one database transaction that writes two movements summing to zero, retries are safe through idempotency keys, concurrent transfers lock accounts in a fixed order, and a reconciler proves the books balance.

![High-level design](docs/diagrams/architecture.png)

> Work in progress. This page describes the architecture being followed; it will change as the pieces land. The full reasoning, with every trade-off, is in [docs/design.md](docs/design.md).

## What it does

- Internal services (checkout, payouts, onboarding) **create accounts**, each with a fixed currency and a flag saying whether it may go negative.
- They **transfer** money between two accounts of the same currency. All or nothing, and rejected if it would take a non-negative account below zero.
- A **retry** with the same idempotency key returns the original answer and never moves money twice.
- They **read** an account's balance, a transfer, and an account's history.
- Every committed transfer is **published as an event** for other teams.
- A **reconciler** checks at any time that every balance is right and that nothing was lost or created.

Out of scope: currency exchange, holds, multi-leg transfers, card networks and end-user authentication.

## Targets

| | |
|---|---|
| Consistency | CP: under a partition or failover, reject rather than risk a wrong balance |
| Durability | RPO = 0: a confirmed transfer survives the loss of any node or zone |
| Effect | exactly once, through at-least-once delivery plus idempotency |
| Latency | p99 < 100 ms per transfer |
| Availability | 99.99% for transfers |
| Events | reach consumers in under 5 s |
| Audit | append-only history; mistakes are fixed with a compensating transfer |

Scale assumed: 10M accounts, 5,000 transfers/s at peak, about 43M transfers a day.

## Architecture

The diagram above is numbered in three groups.

### 1–2 · Write path

- Callers reach the ledger over HTTP with an `Idempotency-Key` header. The answer is synchronous: a transfer either exists or never existed, so the transfer has no status.
- One transfer is **one Postgres transaction**:
  1. Claim the key with `INSERT … ON CONFLICT DO NOTHING`. If it was used before, return the stored answer without checking anything again.
  2. Lock both accounts with `SELECT … ORDER BY id FOR NO KEY UPDATE`. A→B and B→A take the lower id first, so they queue instead of deadlocking.
  3. Check status, currency and funds on the rows just locked.
  4. Accepted: insert the transfer and its two movements (`-x`, `+x`), update both balances and point the key at the transfer. Rejected: store the rejection with the key and commit; nothing reaches the books.
- Money is an `int64` in minor units plus a currency. Requests are validated before the transaction, so an invalid one never claims the key.
- The lock lives in the database, inside the same transaction as the write, not in Redis: it cannot expire halfway.

### 3–4 · The books

- **One Postgres for accounts and transfers.** Locking the balances and writing the movements must happen in one transaction, so both services share the database. Each one owns its tables and its migrations.
- The database is the last line of defense: `CHECK` constraints stop a negative balance, money on a closed account, a non-positive amount or a second outcome for the same key, even if the code gets it wrong.
- History uses **cursor pagination** on time-ordered UUIDv7 ids, never `OFFSET`: the same cost on page 1 and page 100,000, and new rows do not shift older pages.
- **Replication:** a primary with two synchronous replicas in other zones (`ANY 1`, so one replica down does not stop writes) and one asynchronous replica in another region. Losing a zone loses nothing; losing a region may lose the last seconds. Waiting for another region would break the latency target.

### 5–8 · Stream and checks

- **CDC instead of dual writes.** Debezium reads the WAL and publishes to Kafka after the commit. One write only, so there are no lost or phantom events, and publishing adds no latency to a transfer.
- Delivery is at-least-once: fraud, analytics and notifications read with their own consumer groups and dedupe by `transfer_id`. A slow consumer means lag, not slower payments.
- **The reconciler** reads a consistent snapshot from a replica, never the primary, and checks the invariants:
  - the movements of a transfer add up to zero;
  - all movements of a currency add up to zero;
  - every balance equals the sum of its account's movements;
  - no account without `allow_negative` is below zero.

  It also compares the database with ClickHouse to prove every transfer has its event and every event its transfer. It never fixes anything: it publishes a report and metrics, Grafana alerts the owning team, and the fix is a compensating transfer, never an `UPDATE`.

## Services

| Service | Port | Does |
|---|---|---|
| [account-service](account-service/readme.md) | `8080` | creates, edits and closes accounts; never touches a balance |
| [transfer-service](transfer-service/readme.md) | `8081` | moves money, serves transfers and account history |

Each follows the same hexagonal layout: `domain` with the rules, `ports` for what it offers and needs, `service` with the use cases, and `adapters` for HTTP in and Postgres out. Each readme explains how to run and test it.

## Status

- [x] account-service
- [x] transfer-service, with idempotency, lock ordering and e2e tests
- [ ] Shared local infrastructure: one compose for the database and its three replicas
- [ ] Reconciler against a replica, with report, metrics and alerts
- [ ] CDC with Debezium and Kafka
- [ ] ClickHouse and the event completeness check
- [ ] Service authentication with mTLS, so idempotency keys become `(client_id, key)`

## Stack

Go, PostgreSQL 17, Docker Compose. Planned: Debezium, Kafka, ClickHouse, Prometheus and Grafana.
