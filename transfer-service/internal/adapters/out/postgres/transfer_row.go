package postgres

import (
	"github.com/JoelTeoGom/ledger/transfer-service/internal/domain"
)

type rowScanner interface {
	Scan(destinations ...any) error
}

func scanTransfer(scanner rowScanner) (domain.Transfer, error) {
	var transfer domain.Transfer

	err := scanner.Scan(
		&transfer.ID, &transfer.FromAccountID, &transfer.ToAccountID,
		&transfer.Amount, &transfer.Currency,
		&transfer.Metadata.Description, &transfer.Metadata.ExternalRef,
		&transfer.CreatedAt,
	)
	if err != nil {
		return domain.Transfer{}, err
	}

	// pgx returns TIMESTAMPTZ in the local zone; the domain works in UTC.
	transfer.CreatedAt = transfer.CreatedAt.UTC()
	return transfer, nil
}

func scanMovement(scanner rowScanner) (domain.Movement, error) {
	var movement domain.Movement

	err := scanner.Scan(
		&movement.TransferID, &movement.AccountID,
		&movement.Amount,
		&movement.CreatedAt,
	)
	if err != nil {
		return domain.Movement{}, err
	}

	movement.CreatedAt = movement.CreatedAt.UTC()
	return movement, nil
}

func scanAccount(scanner rowScanner) (domain.Account, error) {
	var account domain.Account

	err := scanner.Scan(
		&account.ID, &account.Currency,
		&account.Balance, &account.AllowNegative,
		&account.Status,
	)
	if err != nil {
		return domain.Account{}, err
	}
	return account, nil
}

func transferColumns() string {
	return `id, from_account_id, to_account_id,
	amount, currency,
	description, external_ref,
	created_at`
}

func movementColumns() string {
	return `transfer_id, account_id,
	amount,
	created_at`
}

// The account-service owns the rest of the row.
func accountColumns() string {
	return `id, currency,
	balance, allow_negative,
	status`
}
