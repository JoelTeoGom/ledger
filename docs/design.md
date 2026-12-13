# Ledger service

> The money core of a wallet: every transfer is one database transaction with two movements that sum to zero, retries are safe through idempotency keys, concurrent transfers lock accounts in a fixed order, and a CDC stream plus a reconciler prove the books balance.

**What you'll learn**

- Double entry: why a transfer is two rows, and why customer balances are liabilities.
- Idempotency done right: claim the key first, return the stored response, never re-run the check.
- Concurrency: row locks in the database, not in Redis, and lock ordering to kill the A→B vs B→A deadlock.
- CP over AP for money, synchronous replication across zones (RPO = 0) and what it costs in latency.
- Events without dual writes: CDC from the WAL into Kafka, at-least-once, consumers that dedupe.
- Cursor pagination over OFFSET, and why a sorted B-tree finds values but not positions.
- How a reconciler proves nothing was lost or created.

**Before reading**: [The WAL](../../database-internals/01-wal/README.md), [Sync vs async replication](../../database-internals/03-sync-vs-async-replication/README.md) and [CDC and Kafka](../../database-internals/04-cdc-and-kafka/README.md). The code lives in its own repo; this page is the design.

---

## 1. Requirements

### Functional

1. Internal services can **create accounts**, each with a fixed currency and a flag saying whether it may go negative.
2. Services can **transfer** an amount between two accounts of the same currency. All-or-nothing, and **rejected** if it would take a non-negative account below zero.
3. **Retrying** with the same idempotency key returns the original result and never moves money twice.
4. Services can **read** an account's balance, its history of movements, and a single transfer.
5. Every committed transfer is **published as an event** that other teams consume.
6. Finance can run a **reconciliation** check at any time that proves every balance is correct and nothing was lost or created.

**Out of scope:** currency exchange, holds (authorise/capture), multi-leg transfers, card networks, authentication.

### Non-functional

- **Correctness first (CP).** No partial transfer; a balance is never wrong, even for a moment someone could read. Under a partition or failover, reject rather than risk an inconsistent write. (Why CP and not CA/AP → decision 2.10.)
- **Availability 99.99%** for transfers (~4.3 min/month). The error budget counts 5xx and timeouts, **not** business rejections like insufficient funds.
- **Durability, RPO = 0.** Once the ledger answers "done", the transfer survives the loss of any node or zone.
- **Exactly-once effect.** Exactly-once *delivery* doesn't exist; we get at-least-once + idempotency. No transfer applied twice; no lost and no phantom events.
- **Latency.** p99 < 100 ms per transfer.
- **Event freshness.** Events reach consumers in < 5 s.
- **Auditability.** Append-only history; mistakes are fixed with reversals.

### Scale and back of the envelope

- 10M accounts, 2M daily active. 5,000 transfers/s peak, 500 avg. One merchant takes up to 10% at peak (~500/s).
- 500/s × 86,400 s ≈ **43M transfers/day**, ≈ **86M movements/day**.
- ~300 B per transfer, ~150 B per movement, ×2 for indexes → **~50 GB/day, ~15–20 TB/year**. History will need partitioning or archiving; balances (10M rows) stay small.
- Peak: 5,000 × (transfer + 2 movements + 2 balance updates + idempotency row) ≈ **30,000 row writes/s** on one primary.
- **The primary DB is both the bottleneck and the single point of failure.**

---

## 2. Domain model

- Only internal services call the ledger. The user's app goes through a wallet service.
- In a wallet, **the ledger is the money**: writing the transfer *is* moving the money.
- Every money movement is a **transfer from account A to account B**, same currency. Money is never created or destroyed.

| Business operation | Ledger transfer |
|---|---|
| A pays B | `wallet:A` → `wallet:B` |
| Pay a merchant | `wallet:A` → `merchant:X` |
| Top-up | `system:external` → `wallet:A` |
| Payout | `merchant:X` → `system:external` |
| Refund / correction | new transfer in the opposite direction, referencing the original |

### Tables

<img src="diagrams/tables.png" alt="Tables: accounts, transfers, movements, idempotency_keys" width="784">

- One transfer → two movements: `−amount` on the source, `+amount` on the destination. They sum to 0.
- Movements belong to an **account**, not a user. A user can have several accounts.
- Cards are not ledger entities: the card service maps card → account and calls the ledger with account IDs. A card ID can travel in transfer metadata as an external reference.
- `idempotency_keys` is unique on `client_id + key` (two services may pick the same key), and `request_hash` detects "same key, different body". On success it's written **in the same transaction** as the transfer and movements. On rejection it's written alone. The rejection lives here, not in the books.

**The transaction, step by step (Postgres syntax)**

```sql
BEGIN;

-- 1. Claim the key FIRST (before touching accounts)
INSERT INTO idempotency_keys (client_id, key, request_hash, created_at)
VALUES (:client, :key, :hash, now())
ON CONFLICT (client_id, key) DO NOTHING
RETURNING 1;
-- 0 rows → the key already exists → ROLLBACK, then:
--   SELECT request_hash, response_code, response_body FROM idempotency_keys WHERE …
--   hash differs → 422 "key reused with a different body"
--   hash equal   → return the stored response as-is

-- 2. Lock both accounts, lower ID first
SELECT id, balance, currency, allow_negative
FROM accounts WHERE id IN (:from, :to) ORDER BY id FOR UPDATE;

-- 3. Checks in Go: same currency? enough funds (unless allow_negative)?
--    Rejected → store the rejection and commit (no transfer, no movements):
UPDATE idempotency_keys SET response_code = 422, response_body = :rejection WHERE …;
COMMIT;

-- 4. Accepted → write everything
INSERT INTO transfers (…) VALUES (…) RETURNING id;
INSERT INTO movements (transfer_id, account_id, amount)
VALUES (:t, :from, -:amount), (:t, :to, :amount);
UPDATE accounts SET balance = balance - :amount WHERE id = :from;
UPDATE accounts SET balance = balance + :amount WHERE id = :to;
UPDATE idempotency_keys SET transfer_id = :t, response_code = 201, response_body = :resp WHERE …;
COMMIT;
```

MySQL: same flow with a plain `INSERT` and catching error 1062 (duplicate key), or `INSERT IGNORE` + checking affected rows.

**Why INSERT first and not "SELECT, and if not found, INSERT"**

<img src="diagrams/idempotency-race.png" alt="SELECT first vs INSERT first" width="1035">

- A `SELECT` never sees another transaction's uncommitted row, so it can't detect a concurrent duplicate. **The unique constraint is what guarantees correctness**; inserting first uses it directly.
- Claiming the key first means a duplicate fails **before** taking account locks: no wasted lock time on the hot account.
- Because everything happens inside one DB transaction, the concurrent duplicate just **waits** on the unique index and then sees the final result. No explicit `in_progress` status needed. That status only matters if the work spans beyond one transaction (e.g. an external call in the middle).

**Same table (`transfers.idempotency_key` + `status = rejected`) vs separate table**

Both are valid. Same table: rejected transfers stay in `transfers` with no movements and no balance change; the books still balance because movements are what count. A separate table buys:

- ✓ **Expiry:** idempotency keys can be purged after a few days (nobody retries a month-old request); `transfers` is append-only forever.
- ✓ **Clean CDC stream:** if CDC captures `transfers`, every rejection becomes an event consumers must filter ("event exists ⇒ money moved" breaks).
- ✓ **Generic:** `POST /accounts` needs idempotency too, and has no transfer to hang it on.
- ✗ One more table, written in the same transaction.

**Storing rejected transfers and moving them later with a poller**

- It *works*: copy first (idempotent upsert by `transfer_id`), then delete. A crash in between only repeats the copy, which is harmless. At-least-once + idempotency.
- But it deletes from `transfers`, which we defined as append-only (an exception to explain in an audit), and it's three operations + a background job where one write in the final place would do. Correct, but unnecessary.

## 2b. API

| Method | Path | What |
|---|---|---|
| `POST` | `/accounts` | create account (currency, allow_negative) |
| `GET` | `/accounts/{id}` | account + balance |
| `POST` | `/transfers` | create transfer · header `Idempotency-Key` |
| `GET` | `/transfers/{id}` | one transfer + its movements |
| `GET` | `/accounts/{id}/movements?cursor=…&limit=50` | history, newest first |

```json
POST /transfers
Idempotency-Key: 7f3c…
{
  "from_account_id": "acc_A",
  "to_account_id":   "acc_B",
  "amount":          1050,
  "currency":        "EUR",
  "metadata": { "description": "Order 123", "external_ref": "checkout:ord_123" }
}
```

- `amount`: **int64 in minor units** (1050 = 10.50 EUR).
- `currency` is sent even though both accounts have one: it's a **safety check**. If the caller thinks it's EUR and the account is GBP, reject instead of moving 10.50 GBP.
- **Idempotency key in a header:** it's metadata about the delivery, not business data. A middleware can apply idempotency to any endpoint without parsing each body. Stripe's convention.
- No `status` on transfers: the call is synchronous, so a transfer either exists (done) or never existed.

### Balance reads

- From `accounts.balance`.
- A plain `SELECT` doesn't block on the row lock: under MVCC (InnoDB, Postgres) it reads the last committed version. Readers don't block writers. Gap locks only affect locking reads and writes.
- **Isolation level is not the real choice here.** Any normal read in Postgres/InnoDB returns a committed version. `READ COMMITTED` vs `REPEATABLE READ` only differ in *when* the snapshot is taken inside a longer transaction; for a single `SELECT` both return the latest committed value.
- **The real choice is primary vs replica:** a replica can lag by seconds. The spec says a balance is never wrong for a moment someone could read, and a user who just paid and still sees the old balance calls support. A primary-key read on the primary is cheap → **balance from the primary; history can go to a replica.**
- **Idempotency key in a header, not the body:** the body is business data, headers are delivery data. A middleware can read the header and enforce idempotency on any endpoint without parsing the (bigger) body.

### History pagination: cursor, not OFFSET

**❌ OFFSET (rejected)**

```sql
SELECT … ORDER BY created_at DESC LIMIT 50 OFFSET 5000000
```

- The DB walks and discards 5M rows to return 50. Gets slower with every page.
- New inserts shift every page: duplicates or skipped rows.

**✅ Keyset / cursor (chosen)**

```sql
-- index: (account_id, created_at, id)
SELECT … WHERE account_id = ? AND (created_at, id) < (:last_created_at, :last_id)
ORDER BY created_at DESC, id DESC LIMIT 50
```

- Jumps straight to the right spot in the index: same cost on page 1 and page 100,000.
- New inserts appear at the top and don't shift older pages.
- `cursor` = opaque token encoding `(last_created_at, last_id)`.

**Decision: history uses cursor (keyset) pagination, not LIMIT/OFFSET.** Both use `LIMIT` (how many rows). The difference is how you say *where to start*:

- `OFFSET N` → by **position**: "skip the first N rows".
- cursor → by **value**, in the `WHERE`: "start right after this row `(created_at, id)`". The server returns a `next_cursor` token with each page; the client sends it back.

**Why OFFSET is slow — a sorted index finds values, not positions**

**Cursor: descend the tree comparing keys, then read 50**

<img src="diagrams/btree-cursor.png" alt="B-tree descent with a cursor" width="712">

**OFFSET: walk the leaves and count every entry**

<img src="diagrams/btree-offset.png" alt="OFFSET walking leaf by leaf" width="291">

Like a dictionary: sorted, so you find "perro" in seconds (compare, go left or right). But "the 5,000th word" means counting, because pages hold different numbers of words.

**Why databases don't store "how many entries below" in each node** (order-statistic trees exist, Postgres/InnoDB don't use them):

1. **Every write would update counts up to the root.** Each insert/delete adds/subtracts 1 on every node of its path, root included. Thousands of writes/s fighting over the root page → huge bottleneck.
2. **Under MVCC, "position N" isn't a fixed thing.** Each transaction sees its own snapshot: uncommitted inserts by others, deleted rows not yet cleaned up… Row #5,000,000 for you may not be #5,000,000 for someone else. Even with counts, the DB would still have to check visibility entry by entry, which is exactly OFFSET's cost.

It's not a full table scan: it's a scan of the index from the start of that account's range up to offset + limit. But that range is everything before your page, and it grows with every page.

**When LIMIT/OFFSET is still fine:** small tables, shallow pages, or admin UIs that need "go to page 37". Problem only with deep pages on big tables that keep changing.

**Why OFFSET duplicates rows when new data arrives**

<img src="diagrams/offset-duplicates.png" alt="OFFSET duplicates rows, cursor does not" width="782">

- **New rows while scrolling with a cursor:** in newest-first order, new movements land at the top, before page 1. Scrolling down ("older than X") never sees them, and nothing shifts: no duplicates, no skips. The user sees them on refresh, or with a second cursor "newer than the first item I have".
- **One edge case:** a movement with an *older* `created_at` that commits *late* (timestamp taken at insert, commit a few ms later) can land behind a cursor you already passed. You miss it on this scroll; it shows up on refresh. Fine for a UI history; not fine for a consumer that needs every row → that's why other teams get events via CDC/Kafka, not by polling with a cursor (decision 3.8).
- The ledger is append-only (no deletes, no edits), which is the best case for cursors.
- `id` is in the cursor as a tie-breaker: two movements can share `created_at`.
- ✓ Constant cost per page, stable under inserts.
- ✗ No "jump to page 37" (only next/previous). Fine for a history feed (infinite scroll).

### Closing an account

- Never deleted: it has movements in an immutable ledger. It is **frozen/closed**, and only when its balance is 0 (any remainder goes out as a payout first).
- Old movements are archived (moved to cold storage), never deleted: regulation requires keeping financial records for years.

---

## 2c. High-level design

![Architecture](diagrams/architecture.png)

- **Write path (synchronous):** internal services call the Ledger Service with service auth (mTLS) and an `Idempotency-Key`. One DB transaction per transfer.
- **Two services, one database.** An account-service owns `accounts` and a transfer-service owns `transfers`, `movements` and `idempotency_keys`, all in the same DB. A separate DB for accounts would break "lock balance + write transfer in one transaction". Accounts are created by an internal service (onboarding/wallet) via `POST /accounts`, not by users through the gateway.
- **Database:** Postgres primary, two sync replicas in other zones (quorum ANY 1), one async replica in another region for DR and reads.
- **Replicas replicate the WAL directly** (physical replication). They never consume from Kafka: that would lose the sync guarantee and the DB's exact order.
- **Stream:** Debezium reads the WAL → Kafka → consumers (fraud, analytics, notifications) and ClickHouse. All after the commit.
- **Reconciler, two levels:**
  - on a **Postgres replica**: every balance = Σ its movements, everything sums to 0. The replica is a byte copy of the primary, so this checks the books without loading the primary.
  - on **ClickHouse**: heavy historical checks and **pipeline completeness** (every transfer in the DB has its event, and vice versa). ClickHouse alone isn't enough: it's a CDC copy, so it would validate the copy, not the books.
- **ClickHouse locally:** one container (`clickhouse/clickhouse-server`).

Open questions for this block:

- Fraud pre-filter: inside the ledger (sync call) or before it, in checkout? What happens to p99 and 99.99% if fraud is slow or down?
- Debezium on the primary vs on a replica (logical decoding from a standby, Postgres 16+). What do you lose if that replica lags?
- Walk one transfer A→B end to end, from checkout's POST to fraud receiving the event, and what happens if something dies in between.

---

## 3. Design decisions

### 3.1 One POST per transfer, not two

<img src="diagrams/one-post.png" alt="Two calls vs one call" width="583">

- ✓ A half-written transfer can never exist.
- ✓ No sync logic between two calls.
- ✗ None worth mentioning.

### 3.2 The balance check lives inside the ledger

<img src="diagrams/balance-check.png" alt="Balance check in checkout vs in the ledger" width="741">

- ✓ The check and the write are atomic; nothing can happen in between.
- ✗ The ledger has to lock, which costs latency (and hurts on the hot account → deep dive 4).

### 3.3 Lock in the database, not in Redis

<img src="diagrams/redis-vs-db-lock.png" alt="Redis lock vs DB row lock" width="1207">

- ✓ The lock lives **inside the same transaction** as the write; it can't expire mid-write.
- ✓ One less system on the critical path.
- ✗ Lock contention is now the DB's problem (fine for normal wallets, not for the hot merchant).

### 3.4 Lock both accounts, always in the same order

Locking only the payer isn't enough: the `UPDATE` on the receiver's balance takes an exclusive row lock anyway.

<img src="diagrams/lock-ordering.png" alt="Lock ordering" width="784">

- **Why it always works:** a deadlock needs a cycle, i.e. someone holding a "high" lock while waiting for a "low" one. With a global order nobody asks for a lower lock than one they hold, so the holder of the highest lock in any chain can always finish.
- Many crossed transfers (A→B, B→C, D→B, A→D) still can't deadlock: they queue, never cycle.
- In code: **one function** `lockAccounts(ids...)` that sorts the IDs and locks. Nothing else locks accounts.
- Caveat: InnoDB also takes its own locks (unique keys, gap locks on inserts into `transfers`, `movements`, idempotency table). Those don't follow our order, so the DB can still return a deadlock error (MySQL 1213). Ordering removes the classic A→B vs B→A deadlock, not every possible one.
- A deadlock **does not corrupt data**: the DB aborts one transaction and rolls it back. The reconciler is not the fix for deadlocks; ordering is.

### 3.5 SELECT … FOR UPDATE + UPDATE (chosen) vs conditional UPDATE

```sql
-- CHOSEN: explicit
SELECT balance FROM accounts WHERE id IN ('A','B') ORDER BY id FOR UPDATE;
-- check in Go → clear error "has 30, needs 50"
UPDATE accounts SET balance = balance - 50 WHERE id = 'A';
UPDATE accounts SET balance = balance + 50 WHERE id = 'B';

-- ALTERNATIVE: one statement
UPDATE accounts SET balance = balance - 50 WHERE id = 'A' AND balance >= 50;
-- 0 rows affected → insufficient funds → rollback
```

| | SELECT FOR UPDATE + UPDATE | Conditional UPDATE |
|---|---|---|
| Round-trips | more | one less |
| Lock held | longer | shorter (matters on the hot account) |
| Error detail | "has 30, needs 50" | only "0 rows" |
| Business rule | in Go | in SQL |

### 3.6 Synchronous answer, not Kafka in the write path

<img src="diagrams/sync-vs-kafka.png" alt="Kafka in front vs synchronous call" width="784">

- ✓ Checkout knows the real result immediately; it can tell the user "payment complete".
- ✓ One transaction with 3–5 writes is a few ms; p99 < 100 ms is comfortable.
- ✗ Spikes hit the DB directly instead of being absorbed by a queue.
- Kafka in front doesn't remove DB locks anyway: A→B and B→A land in different partitions and still write the same rows.

### 3.7 Transfers and movements live together in the ledger

<img src="diagrams/transfers-and-movements.png" alt="Separate service vs one transaction" width="784">

- ✓ "If the event exists, money moved" holds by construction.
- ✗ The ledger owns more tables (acceptable: they are the same domain).

### 3.8 Broker (Kafka) vs HTTP feed for consumers

<img src="diagrams/http-feed-trap.png" alt="HTTP feed cursor trap" width="1048">

**HTTP feed** (`GET /transfers?after=<cursor>`)
- ✓ No extra infrastructure; each consumer reads at its own pace.
- ✗ Load on our DB grows with every new consumer team.
- ✗ The cursor trap above: auto-increment IDs aren't committed in order.

**Broker** — chosen
- ✓ Many consumers without touching our DB; replay; one offset per consumer group.
- ✓ A consumer down for an hour doesn't affect us.
- ✗ Extra infrastructure; consumers couple to the event schema; we must solve the dual write (→ 3.9).

### 3.9 CDC instead of dual write

<img src="diagrams/dual-write-vs-cdc.png" alt="Dual write vs CDC" width="784">

- ✓ One write only; the event is derived from what actually committed. No lost and no phantom events.
- ✓ Publishing is off the request path, so it doesn't add latency to transfers.
- ✗ Extra infrastructure (Debezium / Kafka Connect).
- ✗ At-least-once delivery → consumers must dedupe (e.g. by `transfer_id`).
- ✗ Capturing the raw `transfers` table couples consumers to our schema. Alternative: an explicit **outbox table** written in the same transaction, and CDC on that (→ deep dive 5).
- Reference: Martin Kleppmann (*Designing Data-Intensive Applications*; worked on stream processing at LinkedIn) on why dual writes are a bad idea and the database log is the source of truth. Jay Kreps (Kafka co-creator): *The Log*.

### 3.10 CP, not AP (and CA doesn't exist)

<img src="diagrams/split-brain.png" alt="Split brain under AP" width="784">

- **Why not CA:** partitions are not optional in a distributed system; the network will split. The only real choice is what to do when it happens. CA only exists on a single node.
- **Why not AP:** both sides accept writes → split brain: contradictory balances, money spent twice. A failed transfer is far cheaper.
- **PACELC:** with a Partition choose A or C; Else (normal operation) choose Latency or Consistency. RPO = 0 means every commit waits for a replica → a few ms per transfer. That's the price of consistency when nothing is broken.

### 3.11 Synchronous replication, in another zone of the same region

<img src="diagrams/async-vs-sync-replication.png" alt="Async vs sync replication" width="848">

| Where the sync replica lives | Extra per commit | Survives |
|---|---|---|
| Same zone | < 0.5 ms | node loss, **not** zone loss |
| **Other zone, same region** ← chosen | **1–2 ms** | node + zone loss |
| Other region | 50–100 ms | region loss, but breaks p99 < 100 ms |

- **Sync** replicas: other zones of the same region (RPO = 0 for node/zone loss).
- **Async** replicas: other regions, for reads and disaster recovery. Losing a whole region may lose the last few transfers; that's an accepted trade-off.

**Topology**

<img src="diagrams/replication-topology.png" alt="Replication topology" width="628">

**If the sync replica dies** (there is no NACK; the primary detects it by timeout):

| Option | ✓ | ✗ |
|---|---|---|
| 1 sync replica, wait | RPO = 0 always | replica down → no writes (pure CP) |
| **2 sync replicas, quorum of 1** ← chosen | one replica down, writes go on, RPO = 0 | one more machine |
| Drop dead replica from sync set (Patroni, MySQL semi-sync fallback) | writes resume fast | running without a net: if the primary dies now, data is lost. Must be a conscious, alerted decision |

- MySQL semi-sync silently falls back to async after a timeout → you lose RPO = 0 without noticing. Configure it not to, or alert on it.

**Locks are held while waiting for the ack** (Postgres; MySQL `AFTER_SYNC`):

- A transfer goes from ~2 ms to ~5 ms with locks held.
- Normal wallet: irrelevant (one transfer every few minutes). Group commit keeps global throughput up.
- Hot merchant: every transfer queues on its row. 5 ms each → max 1000 / 5 = **200/s**, but it needs 500/s → queue grows, pool fills, back pressure. → deep dive 4.
- Mitigations: short transactions (validate before BEGIN), lock as late as possible, quorum of replicas, timeouts + bounded pool (fail fast with 503).

### 3.12 Lost acks in sync replication

<img src="diagrams/lost-acks.png" alt="Lost acks" width="669">

- The ack is not a one-off message; it's a **position**, reported continuously. The next report covers the lost one.
- Connection drops → the replica reconnects: "I'm at 1000, send from there". Nothing applied twice, nothing skipped.
- A commit can't be "discarded": it's already in the primary's WAL.
- **Primary dies while waiting:**
  - Replica had the WAL → transfer exists after failover. Client got a timeout and learns the truth by retrying with the same idempotency key.
  - Replica didn't have it → client never got "done", nothing promised was lost. The old primary must be rewound (`pg_rewind`) before rejoining, or it's split brain.
- **Sync replication + idempotency key** together cover failover: one guarantees nothing you said was done is lost; the other lets the client find out what happened to what was left hanging.

### 3.13 Unknown outcome: never turn it into "failed"

<img src="diagrams/unknown-outcome.png" alt="Unknown outcome" width="699">

- On a timeout the ledger returns "unknown, retry" (503/504), never a 4xx "failed".
- A retry with the same key returns the **stored response**, it does not re-run the check:

<img src="diagrams/stored-response.png" alt="Retry returns the stored response" width="901">

---

## 4. Concepts

### TCP: what it guarantees and what it doesn't

<img src="diagrams/tcp-guarantees.png" alt="What TCP guarantees" width="784">

Losing a packet on a healthy connection is not the problem: TCP retransmits in milliseconds. The problems are what TCP can't see:

1. **The TCP ACK comes from the kernel, not the app.** Bytes reached the remote buffer; that doesn't mean the process read, processed or persisted them.
2. **The connection can die with data in flight.** Process or host crash → buffers lost. Switch/route down → TCP retries with backoff for minutes, then gives up. You don't know what got processed before the cut.
3. **Slow and dead look the same.** GC pause, saturated disk or crash: from outside, all are silence. Only timeouts, and every timeout is a guess. There is no perfect failure detector.
4. **The last message can never be confirmed** (two generals problem). Confirming the confirmation needs another confirmation, forever.

→ The pattern everywhere (replication, the ledger API): **positions or idempotency keys + retries**. Don't try to never lose anything; make repeating harmless.

### Glossary

- **RPO (Recovery Point Objective):** how much data you can lose after a failure, in time. RPO = 0 → synchronous replication.
- **RTO (Recovery Time Objective):** how long until the service is back. Failover in 30 s → RTO = 30 s.
- **Bottleneck vs SPOF:** bottleneck = what saturates first under load; SPOF = what stops everything when it dies. The primary is both.
- **Split brain:** two nodes both believe they're primary and accept conflicting writes.
- **Group commit:** many transactions share one fsync / one replica ack, keeping throughput high.

### Checklist for every box you draw

1. What if it **goes down**?
2. What if it gets **slow**?
3. What if **two requests hit it at once**?
4. What if the same thing **happens twice**?
5. What **saturates first at 10×** load?
6. Where is the **source of truth**, and can it ever be wrong?

---

## 5. Open questions

- [ ] What does the service do when the DB returns a deadlock error (MySQL 1213)?
- [ ] Hot account: 500/s on one row when the lock allows ~200/s. (Deep dive 4.)
- [ ] CDC details: raw table vs outbox table, delivery guarantee, message key. (Deep dive 5.)
- [ ] Can history/balance reads go to a replica, given "a balance is never wrong, even for a moment"?
- [ ] Can a single primary absorb ~30k row writes/s at peak?
- [ ] Idempotency: which response code for a retry whose first attempt hit a 5xx before committing (nothing stored)? Key expiry window?
- [ ] High-level design (next block).
