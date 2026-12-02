-- A transfer is immutable: a correction is another transfer in the opposite direction.
-- Only accepted transfers are stored here; a rejection lives with its idempotency key.

CREATE TABLE transfers (
    id              UUID         NOT NULL,              -- UUIDv7
    from_account_id UUID         NOT NULL,
    to_account_id   UUID         NOT NULL,
    amount          BIGINT       NOT NULL,              -- minor units, always positive
    currency        CHAR(3)      NOT NULL,
    description     VARCHAR(255) NOT NULL DEFAULT '',
    external_ref    VARCHAR(255) NOT NULL DEFAULT '',   -- such as checkout:ord_123
    created_at      TIMESTAMPTZ  NOT NULL,

    CONSTRAINT pk_transfers              PRIMARY KEY (id),
    CONSTRAINT fk_transfers_from_account FOREIGN KEY (from_account_id) REFERENCES accounts (id),
    CONSTRAINT fk_transfers_to_account   FOREIGN KEY (to_account_id) REFERENCES accounts (id),
    CONSTRAINT chk_transfers_amount      CHECK (amount > 0),
    CONSTRAINT chk_transfers_accounts    CHECK (from_account_id <> to_account_id),
    CONSTRAINT chk_transfers_currency    CHECK (currency ~ '^[A-Z]{3}$')
);
