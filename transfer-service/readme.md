# transfer-service

Moves money between the ledger's accounts. A transfer is one database transaction that writes two movements summing to zero and updates both balances; a retry with the same idempotency key never moves the money twice.

| Method | Path | Purpose |
|---|---|---|
| `POST` | `/transfers` | Create a transfer, `Idempotency-Key` required |
| `GET` | `/transfers/{id}` | Get a transfer and its two movements |
| `GET` | `/accounts/{id}/movements` | History of an account, newest first, cursor pagination |
| `GET` | `/health` | Health check |

## Use cases

### Create a transfer

```json
{
  "from_account_id": "01938000-0000-7000-8000-000000000002",
  "to_account_id": "01938000-0000-7000-8000-000000000003",
  "amount": 250,
  "currency": "EUR",
  "metadata": { "description": "lunch", "external_ref": "checkout:ord_123" }
}
```

`amount` is in minor units (`250` = 2.50 EUR) and always positive. `currency` is what the caller expects both accounts to hold; it is a safety check, not a conversion. Answers `201` with a `Location` header and the movements: `-250` on the source, `+250` on the destination.

The request is refused with `400`, before anything is locked or stored, when the key is missing, both accounts are the same, the amount is not positive, the currency is not a 3-letter code, the metadata is too long or the body has unknown fields.

### Rejections

A valid request can still be refused by the state of the accounts. The answer is `422` with a `code` for callers to branch on:

| `code` | When |
|---|---|
| `account_not_found` | either account does not exist |
| `account_closed` | either account is closed |
| `currency_mismatch` | either account holds another currency |
| `insufficient_funds` | the source would go below zero and is not `allow_negative` |

A rejection moves nothing and writes nothing to the books.

### Retry with the same key

A key already used returns what it got the first time, whatever the body: the same transfer with `200` instead of `201`, or the same rejection. A rejected transfer is not checked again: topping up the account and retrying with the same key still answers `insufficient_funds`. A new attempt is a new key.

### Read

`GET /transfers/{id}` returns the transfer with its movements. `GET /accounts/{id}/movements?limit=50&cursor=…` returns the history newest first, with `next_cursor` while older movements remain. `limit` goes from 1 to 100.

## Design decisions

**One transaction, in this order.**

1. Claim the idempotency key with `INSERT … ON CONFLICT DO NOTHING`. If it was already used, return what it stored.
2. Lock both accounts with `SELECT … ORDER BY id FOR NO KEY UPDATE`.
3. The domain checks status, currency and funds on what was just read.
4. Accepted: insert the transfer and its two movements, add each movement to its account's balance, point the key at the transfer and commit. Rejected: store the rejection with the key and commit.

The repository runs the transaction and the domain decides, through a closure, as the account-service does with `Update`.

**The key is claimed first.** A second request with the same key waits on the unique index until the first one commits, then reads its outcome, so twenty identical requests at once create one transfer. If the first rolls back, the key is free again and the second does the transfer. A waiting request holds no account lock yet, so it cannot take part in a deadlock.

**Accounts are locked in id order.** `ORDER BY id` sorts the rows before they are locked, whatever the order of `from` and `to`. A→B and B→A both take the lower id first, so they queue instead of deadlocking. `NO KEY UPDATE` is enough because only the balance changes. Reads of the account are not blocked: MVCC serves them the previous version.

**The balance moves only by its movements.** Each movement runs `balance = balance + amount`, so every balance stays equal to the sum of its movements.

**Rejections live with the key, not in the books.** `transfers` and `movements` hold only money that moved. A rejection is a column of `idempotency_keys`, so a replay answers the same without checking again.

**Invalid requests never claim the key.** The request is validated before the transaction, so a caller can fix a `400` and retry with the same key.

**The key alone identifies the request.** There is no body hash, as in the account-service. Until services authenticate, keys are unique across clients, so they should be UUIDs. With mTLS the key becomes `(client_id, key)`.

**Movements have no id of their own.** A transfer touches two different accounts, so `(account_id, transfer_id)` is unique and is the primary key. Its account-first order serves the history. The transfer id is a UUIDv7, time-ordered, so it is also the cursor.

**Shared database with the account-service.** The balances to lock and the movements to write must be in one transaction, so this service reads and locks the `accounts` table owned by the account-service. Its migrations reference that table and are tracked in `transfer_service_migrations`.

**The database is the last line of defense.** Positive amounts, two different accounts, non-zero movements and at most one outcome per key are `CHECK` constraints. The `accounts` checks still stop a negative balance or money on a closed account if the code gets it wrong.

## Structure

```
cmd/api/                  wiring and process lifecycle
internal/
├── config/               environment variables and .env.local
├── domain/               Transfer, Movement, the part of Account a transfer needs, rejections
├── ports/                in.go: what the service offers; out.go: what it needs
├── service/              use cases
└── adapters/
    ├── in/httpapi/       server, routes, handlers and DTOs
    └── out/postgres/     transfer repository and its transaction
migrations/               schema SQL
test/e2e/                 tests against both running services
```

## Run

The database is shared with the account-service, so it starts from the repo root: Postgres 17 on port `5433`, the account migrations, then these. The seeds hold the `system:external` account the e2e tests fund from:

```bash
(cd .. && docker compose up -d && docker compose --profile seed up seed)
cp .env.example .env.local
go run ./cmd/api
```

The service listens on `:8081`.

## Test

```bash
go test ./...
go test -tags e2e -count=1 ./test/e2e
```

The e2e tests need both services running and the seeds loaded. Each test creates its own accounts through the account-service and funds them from the seeded `system:external` account, so they can run again and again. `E2E_TRANSFER_URL` and `E2E_ACCOUNT_URL` point them elsewhere.
