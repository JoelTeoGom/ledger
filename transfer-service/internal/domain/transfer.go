package domain

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	currencyLength       = 3
	maxDescriptionLength = 255
	maxExternalRefLength = 255
)

// Transfer moves an amount between two accounts of the same currency. It is never edited:
// a correction is another transfer in the opposite direction.
type Transfer struct {
	ID            uuid.UUID
	FromAccountID uuid.UUID
	ToAccountID   uuid.UUID
	Amount        int64 // minor units, always positive
	Currency      string
	Metadata      TransferMetadata
	Movements     []Movement
	CreatedAt     time.Time
}

type TransferMetadata struct {
	Description string
	ExternalRef string // such as checkout:ord_123
}

type NewTransferParams struct {
	ID            uuid.UUID
	FromAccountID uuid.UUID
	ToAccountID   uuid.UUID
	Amount        int64
	Currency      string // what the caller expects both accounts to hold
	Metadata      TransferMetadata
}

// Validate checks the request alone, so a malformed one is refused before any account is locked.
// REALLY IMPORTANTO TO ENSURE THIS IS CALLED BEFORE LOCKING ACCOUNTS, OTHERWISE YOU COULD LOCK AN ACCOUNT AND THEN RETURN AN ERROR.
func (p NewTransferParams) Validate() error {
	if p.FromAccountID == uuid.Nil || p.ToAccountID == uuid.Nil {
		return invalid("from_account_id and to_account_id are required")
	}
	if p.FromAccountID == p.ToAccountID {
		return invalid("cannot transfer to the same account")
	}
	if p.Amount <= 0 {
		return invalid("amount must be positive")
	}
	if _, err := parseCurrency(p.Currency); err != nil {
		return err
	}
	if utf8.RuneCountInString(p.Metadata.Description) > maxDescriptionLength {
		return invalid("description must be at most 255 characters")
	}
	if utf8.RuneCountInString(p.Metadata.ExternalRef) > maxExternalRefLength {
		return invalid("external_ref must be at most 255 characters")
	}
	return nil
}

// NewTransfer runs the checks that need the locked accounts and moves their balances.
func NewTransfer(params NewTransferParams, from, to *Account, now time.Time) (Transfer, error) {
	if err := params.Validate(); err != nil {
		return Transfer{}, err
	}
	currency, _ := parseCurrency(params.Currency)

	if from == nil || to == nil {
		return Transfer{}, RejectionAccountNotFound
	}
	if from.Status != AccountStatusActive || to.Status != AccountStatusActive {
		return Transfer{}, RejectionAccountClosed
	}
	if from.Currency != currency || to.Currency != currency {
		return Transfer{}, RejectionCurrencyMismatch
	}
	if err := from.debit(params.Amount); err != nil {
		return Transfer{}, err
	}
	to.credit(params.Amount)

	return Transfer{
		ID:            params.ID,
		FromAccountID: from.ID,
		ToAccountID:   to.ID,
		Amount:        params.Amount,
		Currency:      currency,
		Metadata:      params.Metadata,
		Movements: []Movement{
			{TransferID: params.ID, AccountID: from.ID, Amount: -params.Amount, CreatedAt: now},
			{TransferID: params.ID, AccountID: to.ID, Amount: params.Amount, CreatedAt: now},
		},
		CreatedAt: now,
	}, nil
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
