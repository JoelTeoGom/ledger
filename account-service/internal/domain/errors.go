package domain

import (
	"errors"
	"fmt"
)

var (
	ErrNotFound        = errors.New("account not found")
	ErrInvalidInput    = errors.New("invalid input")
	ErrAccountClosed   = errors.New("account is closed")
	ErrNonZeroBalance  = errors.New("account balance is not zero")
	ErrNegativeBalance = errors.New("account balance is negative")
	ErrDuplicateKey    = errors.New("duplicate key")
)

func invalid(message string) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, message)
}
