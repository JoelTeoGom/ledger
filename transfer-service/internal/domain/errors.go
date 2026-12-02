package domain

import (
	"errors"
	"fmt"
	"strings"
)

var (
	ErrNotFound     = errors.New("transfer not found")
	ErrInvalidInput = errors.New("invalid input")
)

// Rejection is a business refusal of a transfer. It is stored with the idempotency key,
// so a retry gets the same answer instead of being checked again.
type Rejection string

const (
	RejectionAccountNotFound   Rejection = "account_not_found"
	RejectionAccountClosed     Rejection = "account_closed"
	RejectionCurrencyMismatch  Rejection = "currency_mismatch"
	RejectionInsufficientFunds Rejection = "insufficient_funds"
)

func (r Rejection) Error() string {
	return strings.ReplaceAll(string(r), "_", " ")
}

func invalid(message string) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, message)
}
