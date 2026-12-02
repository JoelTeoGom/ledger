# account-service

Creates and manages the ledger's accounts. An account holds money in one currency; only transfers move it, so this service never touches the balance.

| Method | Path | Purpose |
|---|---|---|
| `POST` | `/accounts` | Create an account, optional `Idempotency-Key` |
| `GET` | `/accounts` | List accounts, cursor pagination |
| `GET` | `/accounts/{id}` | Get an account and its balance |
| `PATCH` | `/accounts/{id}` | Change `name` and `allow_negative` |
| `POST` | `/accounts/{id}/close` | Close an account |
| `GET` | `/health` | Health check |

## Use cases

### Create an account

An account is born `active` with balance `0`. The API cannot set a balance: sending `balance` gives `400`, because unknown fields are rejected. The currency is a 3-letter ISO 4217 code and never changes.

With an `Idempotency-Key`, a key already used returns the account it created with `200` instead of `201`, whatever the body. Another key is another request.

### Edit an account

Only `name` and `allow_negative` can change, and only the fields sent. `allow_negative` cannot be turned off while the balance is negative (`409`), and a closed account cannot be edited (`409`).

### Close an account

Only with balance `0`; any remainder has to leave through a transfer first (`409`). Closing a closed account returns it unchanged. There is no delete: the ledger keeps every account its movements point to.

## Design decisions

**Shared database with transfers.** A transfer locks both balances and writes its movements in one transaction, so accounts live in the same Postgres. Each service applies its own migrations, tracked in its own table (`account_service_migrations`).

**The database is the last line of defense.** `CHECK (allow_negative OR balance >= 0)` stops a negative balance and `CHECK (status = 'active' OR balance = 0)` keeps closed accounts empty, even if some code gets it wrong.

**Edits lock the row instead of versioning it.** `Update` takes `SELECT … FOR NO KEY UPDATE`, applies the change and saves it in one transaction, and never writes the balance. A `PATCH` cannot overwrite a balance a transfer just committed, and clients need no `If-Match`. `NO KEY` still waits for transfers but does not block inserts of rows that reference the account.

**The key alone identifies the request.** No body hash: the same key always means the same account. `UNIQUE (idempotency_key)` is the real guarantee; when two requests race, the loser gets a unique violation and returns the winner's account. Until services authenticate, keys are unique across clients, so they should be UUIDs. With mTLS the constraint becomes `(client_id, idempotency_key)`.

**UUIDv7 ids.** They are time-ordered, so `id` works as the pagination cursor.

**Seeds keep the books balanced.** The test accounts add up to zero per currency, with `system:external` negative as if it had topped up every wallet. There are no movements behind them yet, so a reconciler would flag them.

## Structure

```
cmd/api/                  wiring and process lifecycle
internal/
├── config/               environment variables and .env.local
├── domain/               Account, its rules and business errors
├── ports/                in.go: what the service offers; out.go: what it needs
├── service/              use cases
└── adapters/
    ├── in/httpapi/       server, routes, handlers and DTOs
    └── out/postgres/     account repository
migrations/               schema SQL
seeds/                    test accounts with balances
test/e2e/                 tests against the running service
```

## Run

The database is shared with the transfer-service, so it starts from the repo root: Postgres 17 on port `5433` with both services' migrations. The seeds are optional:

```bash
(cd .. && docker compose up -d && docker compose --profile seed up seed)
cp .env.example .env.local
go run ./cmd/api
```

The service listens on `:8080`.

## Test

```bash
go test ./...
go test -tags e2e -count=1 ./test/e2e
```

The e2e tests need the service running with the seeds loaded. `E2E_BASE_URL` points them elsewhere.
