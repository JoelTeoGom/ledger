ALTER TABLE accounts
    DROP CONSTRAINT IF EXISTS uq_accounts_idempotency_key,
    DROP COLUMN IF EXISTS idempotency_key;
