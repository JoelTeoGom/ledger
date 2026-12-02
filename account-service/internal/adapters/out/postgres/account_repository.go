package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoelTeoGom/ledger/account-service/internal/domain"
	"github.com/JoelTeoGom/ledger/account-service/internal/ports"
)

const uniqueViolation = "23505"

type AccountRepository struct {
	pool *pgxpool.Pool
}

var _ ports.AccountRepository = (*AccountRepository)(nil)

func NewAccountRepository(pool *pgxpool.Pool) *AccountRepository {
	return &AccountRepository{pool: pool}
}

// Create leaves balance to its column default, so no account is ever born with money.
func (r *AccountRepository) Create(ctx context.Context, account domain.Account, idempotencyKey string) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO accounts (
			id, name, currency,
			allow_negative,
			status,
			idempotency_key,
			created_at, updated_at
		) VALUES (
			$1, $2, $3,
			$4,
			$5,
			$6,
			$7, $8
		)`,
		account.ID, account.Name, account.Currency,
		account.AllowNegative,
		account.Status,
		nullableString(idempotencyKey),
		account.CreatedAt, account.UpdatedAt)
	if isUniqueViolation(err) {
		return domain.ErrDuplicateKey
	}
	if err != nil {
		return fmt.Errorf("postgres: insert account: %w", err)
	}
	return nil
}

func (r *AccountRepository) GetByID(ctx context.Context, accountID uuid.UUID) (domain.Account, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT `+accountColumns()+`
		FROM accounts
		WHERE id = $1`,
		accountID)

	account, err := scanAccount(row)
	if err != nil {
		return domain.Account{}, translateSelectError(err)
	}
	return account, nil
}

func (r *AccountRepository) GetByIdempotencyKey(ctx context.Context, idempotencyKey string) (domain.Account, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT `+accountColumns()+`
		FROM accounts
		WHERE idempotency_key = $1`,
		idempotencyKey)

	account, err := scanAccount(row)
	if err != nil {
		return domain.Account{}, translateSelectError(err)
	}
	return account, nil
}

func (r *AccountRepository) List(ctx context.Context, page ports.PageRequest) (ports.AccountPage, error) {
	// One extra row tells whether a next page exists.
	query := `
		SELECT ` + accountColumns() + `
		FROM accounts
		ORDER BY id
		LIMIT $1`
	values := []any{page.Limit + 1}

	if page.Cursor != "" {
		cursor, err := uuid.Parse(page.Cursor)
		if err != nil {
			return ports.AccountPage{}, fmt.Errorf("%w: invalid cursor", domain.ErrInvalidInput)
		}
		query = `
			SELECT ` + accountColumns() + `
			FROM accounts
			WHERE id > $1
			ORDER BY id
			LIMIT $2`
		values = []any{cursor, page.Limit + 1}
	}

	rows, err := r.pool.Query(ctx, query, values...)
	if err != nil {
		return ports.AccountPage{}, fmt.Errorf("postgres: list accounts: %w", err)
	}
	defer rows.Close()

	accounts := make([]domain.Account, 0, page.Limit+1)
	for rows.Next() {
		account, err := scanAccount(rows)
		if err != nil {
			return ports.AccountPage{}, fmt.Errorf("postgres: scan account: %w", err)
		}
		accounts = append(accounts, account)
	}
	if err := rows.Err(); err != nil {
		return ports.AccountPage{}, fmt.Errorf("postgres: list accounts: %w", err)
	}

	if len(accounts) <= page.Limit {
		return ports.AccountPage{Accounts: accounts}, nil
	}
	accounts = accounts[:page.Limit]
	return ports.AccountPage{Accounts: accounts, NextCursor: accounts[len(accounts)-1].ID.String()}, nil
}

func (r *AccountRepository) Update(ctx context.Context, accountID uuid.UUID, change func(account *domain.Account) error) (domain.Account, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.Account{}, fmt.Errorf("postgres: begin: %w", err)
	}
	defer tx.Rollback(ctx)

	// NO KEY UPDATE still waits for transfers, but lets other transactions insert rows that reference the id.
	row := tx.QueryRow(ctx, `
		SELECT `+accountColumns()+`
		FROM accounts
		WHERE id = $1
		FOR NO KEY UPDATE`,
		accountID)

	account, err := scanAccount(row)
	if err != nil {
		return domain.Account{}, translateSelectError(err)
	}

	if err := change(&account); err != nil {
		return domain.Account{}, err
	}

	_, err = tx.Exec(ctx, `
		UPDATE accounts
		SET name           = $1,
		    allow_negative = $2,
		    status         = $3,
		    updated_at     = $4
		WHERE id = $5`,
		account.Name, account.AllowNegative, account.Status, account.UpdatedAt, account.ID)
	if err != nil {
		return domain.Account{}, fmt.Errorf("postgres: update account: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.Account{}, fmt.Errorf("postgres: commit: %w", err)
	}
	return account, nil
}

func translateSelectError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	return fmt.Errorf("postgres: select account: %w", err)
}

func isUniqueViolation(err error) bool {
	var postgresError *pgconn.PgError
	return errors.As(err, &postgresError) && postgresError.Code == uniqueViolation
}
