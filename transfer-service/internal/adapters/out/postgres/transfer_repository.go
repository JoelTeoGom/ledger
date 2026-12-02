package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoelTeoGom/ledger/transfer-service/internal/domain"
	"github.com/JoelTeoGom/ledger/transfer-service/internal/ports"
)

type TransferRepository struct {
	pool *pgxpool.Pool
}

var _ ports.TransferRepository = (*TransferRepository)(nil)

func NewTransferRepository(pool *pgxpool.Pool) *TransferRepository {
	return &TransferRepository{pool: pool}
}

func (r *TransferRepository) Create(ctx context.Context, idempotencyKey string, fromAccountID, toAccountID uuid.UUID, execute ports.Execute) (domain.Transfer, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.Transfer{}, false, fmt.Errorf("postgres: begin: %w", err)
	}
	defer tx.Rollback(ctx)

	// A concurrent request with the same key waits here until the first one commits or rolls back.
	claim, err := tx.Exec(ctx, `
		INSERT INTO idempotency_keys (key, created_at)
		VALUES ($1, now())
		ON CONFLICT (key) DO NOTHING`,
		idempotencyKey)
	if err != nil {
		return domain.Transfer{}, false, fmt.Errorf("postgres: claim idempotency key: %w", err)
	}
	if claim.RowsAffected() == 0 {
		tx.Rollback(ctx)
		return r.storedOutcome(ctx, idempotencyKey)
	}

	from, to, err := lockAccounts(ctx, tx, fromAccountID, toAccountID)
	if err != nil {
		return domain.Transfer{}, false, err
	}

	transfer, err := execute(from, to)
	var rejection domain.Rejection
	if errors.As(err, &rejection) {
		if err := saveRejection(ctx, tx, idempotencyKey, rejection); err != nil {
			return domain.Transfer{}, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return domain.Transfer{}, false, fmt.Errorf("postgres: commit: %w", err)
		}
		return domain.Transfer{}, false, rejection
	}
	if err != nil {
		return domain.Transfer{}, false, err
	}

	if err := saveTransfer(ctx, tx, idempotencyKey, transfer); err != nil {
		return domain.Transfer{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Transfer{}, false, fmt.Errorf("postgres: commit: %w", err)
	}
	return transfer, false, nil
}

func (r *TransferRepository) GetByID(ctx context.Context, transferID uuid.UUID) (domain.Transfer, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT `+transferColumns()+`
		FROM transfers
		WHERE id = $1`,
		transferID)

	transfer, err := scanTransfer(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Transfer{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Transfer{}, fmt.Errorf("postgres: select transfer: %w", err)
	}

	// Both accounts are given so the lookup uses the primary key, which starts with the account.
	rows, err := r.pool.Query(ctx, `
		SELECT `+movementColumns()+`
		FROM movements
		WHERE account_id IN ($1, $2) AND transfer_id = $3
		ORDER BY amount`,
		transfer.FromAccountID, transfer.ToAccountID, transfer.ID)
	if err != nil {
		return domain.Transfer{}, fmt.Errorf("postgres: select movements: %w", err)
	}

	transfer.Movements, err = collectMovements(rows, 2)
	if err != nil {
		return domain.Transfer{}, err
	}
	return transfer, nil
}

func (r *TransferRepository) ListMovements(ctx context.Context, accountID uuid.UUID, page ports.PageRequest) (ports.MovementPage, error) {
	// One extra row tells whether a next page exists.
	query := `
		SELECT ` + movementColumns() + `
		FROM movements
		WHERE account_id = $1
		ORDER BY transfer_id DESC
		LIMIT $2`
	values := []any{accountID, page.Limit + 1}

	if page.Cursor != "" {
		cursor, err := uuid.Parse(page.Cursor)
		if err != nil {
			return ports.MovementPage{}, fmt.Errorf("%w: invalid cursor", domain.ErrInvalidInput)
		}
		query = `
			SELECT ` + movementColumns() + `
			FROM movements
			WHERE account_id = $1 AND transfer_id < $2
			ORDER BY transfer_id DESC
			LIMIT $3`
		values = []any{accountID, cursor, page.Limit + 1}
	}

	rows, err := r.pool.Query(ctx, query, values...)
	if err != nil {
		return ports.MovementPage{}, fmt.Errorf("postgres: list movements: %w", err)
	}

	movements, err := collectMovements(rows, page.Limit+1)
	if err != nil {
		return ports.MovementPage{}, err
	}

	if len(movements) <= page.Limit {
		return ports.MovementPage{Movements: movements}, nil
	}
	movements = movements[:page.Limit]
	return ports.MovementPage{Movements: movements, NextCursor: movements[len(movements)-1].TransferID.String()}, nil
}

func (r *TransferRepository) storedOutcome(ctx context.Context, idempotencyKey string) (domain.Transfer, bool, error) {
	var transferID uuid.NullUUID
	var rejection sql.NullString

	err := r.pool.QueryRow(ctx, `
		SELECT transfer_id, rejection
		FROM idempotency_keys
		WHERE key = $1`,
		idempotencyKey).Scan(&transferID, &rejection)
	if err != nil {
		return domain.Transfer{}, false, fmt.Errorf("postgres: select idempotency key: %w", err)
	}

	if rejection.Valid {
		return domain.Transfer{}, false, domain.Rejection(rejection.String)
	}
	if !transferID.Valid {
		return domain.Transfer{}, false, errors.New("postgres: idempotency key stored without an outcome")
	}

	transfer, err := r.GetByID(ctx, transferID.UUID)
	if err != nil {
		return domain.Transfer{}, false, err
	}
	return transfer, true, nil
}

// Locking in id order means two transfers between the same accounts queue instead of deadlocking.
// NO KEY UPDATE is enough because only the balance changes.
func lockAccounts(ctx context.Context, tx pgx.Tx, fromAccountID, toAccountID uuid.UUID) (from, to *domain.Account, err error) {
	rows, err := tx.Query(ctx, `
		SELECT `+accountColumns()+`
		FROM accounts
		WHERE id IN ($1, $2)
		ORDER BY id -- rows are sorted before they are locked, whatever the order of from and to
		FOR NO KEY UPDATE`,
		fromAccountID, toAccountID)
	if err != nil {
		return nil, nil, fmt.Errorf("postgres: lock accounts: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		account, err := scanAccount(rows)
		if err != nil {
			return nil, nil, fmt.Errorf("postgres: scan account: %w", err)
		}
		switch account.ID {
		case fromAccountID:
			from = &account
		case toAccountID:
			to = &account
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("postgres: lock accounts: %w", err)
	}
	return from, to, nil
}

func saveRejection(ctx context.Context, tx pgx.Tx, idempotencyKey string, rejection domain.Rejection) error {
	_, err := tx.Exec(ctx, `
		UPDATE idempotency_keys
		SET rejection = $1
		WHERE key = $2`,
		string(rejection), idempotencyKey)
	if err != nil {
		return fmt.Errorf("postgres: save rejection: %w", err)
	}
	return nil
}

func saveTransfer(ctx context.Context, tx pgx.Tx, idempotencyKey string, transfer domain.Transfer) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO transfers (`+transferColumns()+`)
		VALUES (
			$1, $2, $3,
			$4, $5,
			$6, $7,
			$8
		)`,
		transfer.ID, transfer.FromAccountID, transfer.ToAccountID,
		transfer.Amount, transfer.Currency,
		transfer.Metadata.Description, transfer.Metadata.ExternalRef,
		transfer.CreatedAt)
	if err != nil {
		return fmt.Errorf("postgres: insert transfer: %w", err)
	}

	for _, movement := range transfer.Movements {
		_, err := tx.Exec(ctx, `
			INSERT INTO movements (`+movementColumns()+`)
			VALUES (
				$1, $2,
				$3,
				$4
			)`,
			movement.TransferID, movement.AccountID,
			movement.Amount,
			movement.CreatedAt)
		if err != nil {
			return fmt.Errorf("postgres: insert movement: %w", err)
		}

		// The balance only ever changes by the movement that explains it.
		_, err = tx.Exec(ctx, `
			UPDATE accounts
			SET balance = balance + $1
			WHERE id = $2`,
			movement.Amount, movement.AccountID)
		if err != nil {
			return fmt.Errorf("postgres: update balance: %w", err)
		}
	}

	_, err = tx.Exec(ctx, `
		UPDATE idempotency_keys
		SET transfer_id = $1
		WHERE key = $2`,
		transfer.ID, idempotencyKey)
	if err != nil {
		return fmt.Errorf("postgres: save idempotency key: %w", err)
	}
	return nil
}

func collectMovements(rows pgx.Rows, capacity int) ([]domain.Movement, error) {
	defer rows.Close()

	movements := make([]domain.Movement, 0, capacity)
	for rows.Next() {
		movement, err := scanMovement(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan movement: %w", err)
		}
		movements = append(movements, movement)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list movements: %w", err)
	}
	return movements, nil
}
