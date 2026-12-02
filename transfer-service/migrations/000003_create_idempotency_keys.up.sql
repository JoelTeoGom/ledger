-- Idempotency of POST /transfers. The key alone identifies the request: a retry with it gets
-- the transfer it created or the rejection it got, without checking anything again.

CREATE TABLE idempotency_keys (
    key         VARCHAR(255) NOT NULL,   -- from the Idempotency-Key header
    transfer_id UUID         NULL,       -- set when the transfer was accepted
    rejection   VARCHAR(32)  NULL,       -- set when it was rejected, such as insufficient_funds
    created_at  TIMESTAMPTZ  NOT NULL,

    CONSTRAINT pk_idempotency_keys          PRIMARY KEY (key),
    CONSTRAINT fk_idempotency_keys_transfer FOREIGN KEY (transfer_id) REFERENCES transfers (id),
    -- Both are NULL only inside the transaction that claimed the key.
    CONSTRAINT chk_idempotency_keys_outcome CHECK (transfer_id IS NULL OR rejection IS NULL)
);
