package domain

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	maxNameLength  = 255
	currencyLength = 3
)

// Status is the lifecycle of the account. A closed account is kept forever because its movements are.
type Status string

const (
	StatusActive Status = "active"
	StatusClosed Status = "closed"
)

type Account struct {
	ID            uuid.UUID
	Name          string
	Currency      string // ISO 4217, fixed for the life of the account
	Balance       int64  // minor units, only transfers change it
	AllowNegative bool
	Status        Status
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type NewAccountParams struct {
	ID            uuid.UUID
	Name          string
	Currency      string
	AllowNegative bool
}

func NewAccount(params NewAccountParams, now time.Time) (Account, error) {
	currency, err := parseCurrency(params.Currency)
	if err != nil {
		return Account{}, err
	}

	account := Account{
		ID:            params.ID,
		Currency:      currency,
		AllowNegative: params.AllowNegative,
		Status:        StatusActive,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := account.Rename(params.Name); err != nil {
		return Account{}, err
	}
	return account, nil
}

func (a *Account) Rename(name string) error {
	if a.Status == StatusClosed {
		return ErrAccountClosed
	}

	name = strings.TrimSpace(name)
	if length := utf8.RuneCountInString(name); length == 0 || length > maxNameLength {
		return invalid("name must be between 1 and 255 characters")
	}
	a.Name = name
	return nil
}

func (a *Account) ChangeAllowNegative(allowNegative bool) error {
	if a.Status == StatusClosed {
		return ErrAccountClosed
	}
	if !allowNegative && a.Balance < 0 {
		return ErrNegativeBalance
	}
	a.AllowNegative = allowNegative
	return nil
}

// Close needs a zero balance: any remainder has to leave through a transfer first.
func (a *Account) Close(now time.Time) error {
	if a.Balance != 0 {
		return ErrNonZeroBalance
	}
	a.Status = StatusClosed
	a.UpdatedAt = now
	return nil
}

func parseCurrency(currency string) (string, error) {
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if len(currency) != currencyLength {
		return "", invalid("currency must be a 3-letter ISO 4217 code")
	}
	for i := 0; i < len(currency); i++ {
		if currency[i] < 'A' || currency[i] > 'Z' {
			return "", invalid("currency must be a 3-letter ISO 4217 code")
		}
	}
	return currency, nil
}
