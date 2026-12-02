-- Accounts hold money in one currency. Only transfers change the balance, never this service's API.

CREATE TABLE accounts (
    id             UUID         NOT NULL,                  -- UUIDv7: time-ordered, so the list cursor is the id
    name           VARCHAR(255) NOT NULL,
    currency       CHAR(3)      NOT NULL,                  -- ISO 4217, fixed for the life of the account
    balance        BIGINT       NOT NULL DEFAULT 0,        -- minor units: 1050 = 10.50 EUR
    allow_negative BOOLEAN      NOT NULL DEFAULT FALSE,    -- system accounts such as system:external
    status         VARCHAR(16)  NOT NULL DEFAULT 'active',
    created_at     TIMESTAMPTZ  NOT NULL,
    updated_at     TIMESTAMPTZ  NOT NULL,

    CONSTRAINT pk_accounts           PRIMARY KEY (id),
    CONSTRAINT chk_accounts_currency CHECK (currency ~ '^[A-Z]{3}$'),
    CONSTRAINT chk_accounts_status   CHECK (status IN ('active', 'closed')),
    CONSTRAINT chk_accounts_balance  CHECK (allow_negative OR balance >= 0),
    CONSTRAINT chk_accounts_closed   CHECK (status = 'active' OR balance = 0)  -- no transfer can touch a closed account
);
