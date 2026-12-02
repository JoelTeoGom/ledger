package domain

import "github.com/google/uuid"

type AccountStatus string

const (
	AccountStatusActive AccountStatus = "active"
	AccountStatusClosed AccountStatus = "closed"
)

// Account is the part of an account a transfer needs. The account-service owns the rest.
type Account struct {
	ID            uuid.UUID
	Currency      string
	Balance       int64
	AllowNegative bool
	Status        AccountStatus
}

func (a *Account) debit(amount int64) error {
	if !a.AllowNegative && a.Balance < amount {
		return RejectionInsufficientFunds
	}
	a.Balance -= amount
	return nil
}

func (a *Account) credit(amount int64) {
	a.Balance += amount
}
