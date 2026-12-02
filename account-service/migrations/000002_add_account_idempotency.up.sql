-- Idempotency of POST /accounts (optional). The key alone identifies the request: a retry with it
-- gets the account it created.

ALTER TABLE accounts
    ADD COLUMN idempotency_key VARCHAR(255) NULL,                         -- from the Idempotency-Key header
    ADD CONSTRAINT uq_accounts_idempotency_key UNIQUE (idempotency_key);  -- several NULLs allowed
