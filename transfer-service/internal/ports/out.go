package ports

import (
	"context"

	"github.com/google/uuid"

	"github.com/JoelTeoGom/ledger/transfer-service/internal/domain"
)

// Execute gets both accounts locked, nil when one does not exist, and returns the transfer to write.
type Execute func(from, to *domain.Account) (domain.Transfer, error)

type TransferRepository interface {
	// Create claims the idempotency key, locks both accounts in id order and runs execute, all in one
	// transaction. A key already claimed returns what it stored: its transfer, or its Rejection.
	// A Rejection from execute is stored with the key; any other error rolls everything back.
	Create(ctx context.Context, idempotencyKey string, fromAccountID, toAccountID uuid.UUID, execute Execute) (transfer domain.Transfer, alreadyCreated bool, err error)
	GetByID(ctx context.Context, transferID uuid.UUID) (domain.Transfer, error)
	ListMovements(ctx context.Context, accountID uuid.UUID, page PageRequest) (MovementPage, error)
}
