-- Two movements per transfer, summing to zero. The balance of an account is the sum of its movements.

CREATE TABLE movements (
    account_id  UUID        NOT NULL,
    transfer_id UUID        NOT NULL,   -- UUIDv7: time-ordered, so the history cursor is the transfer id
    amount      BIGINT      NOT NULL,   -- negative on the source, positive on the destination
    created_at  TIMESTAMPTZ NOT NULL,

    -- Account first: it also serves the history of one account, newest first.
    CONSTRAINT pk_movements          PRIMARY KEY (account_id, transfer_id),
    CONSTRAINT fk_movements_account  FOREIGN KEY (account_id) REFERENCES accounts (id),
    CONSTRAINT fk_movements_transfer FOREIGN KEY (transfer_id) REFERENCES transfers (id),
    CONSTRAINT chk_movements_amount  CHECK (amount <> 0)
);
