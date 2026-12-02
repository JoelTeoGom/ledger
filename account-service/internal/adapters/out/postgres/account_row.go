package postgres

import (
	"github.com/JoelTeoGom/ledger/account-service/internal/domain"
)

type rowScanner interface {
	Scan(destinations ...any) error
}

func scanAccount(scanner rowScanner) (domain.Account, error) {
	var account domain.Account

	err := scanner.Scan(
		&account.ID, &account.Name, &account.Currency,
		&account.Balance, &account.AllowNegative,
		&account.Status,
		&account.CreatedAt, &account.UpdatedAt,
	)
	if err != nil {
		return domain.Account{}, err
	}

	// pgx returns TIMESTAMPTZ in the local zone; the domain works in UTC.
	account.CreatedAt = account.CreatedAt.UTC()
	account.UpdatedAt = account.UpdatedAt.UTC()
	return account, nil
}

func nullableString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func accountColumns() string {
	return `id, name, currency,
	balance, allow_negative,
	status,
	created_at, updated_at`
}
