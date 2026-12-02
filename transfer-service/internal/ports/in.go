package ports

import (
	"context"

	"github.com/google/uuid"

	"github.com/JoelTeoGom/ledger/transfer-service/internal/domain"
)

type TransferService interface {
	// Create with an idempotency key already used returns its transfer or its rejection again, without checking anything.
	Create(ctx context.Context, idempotencyKey string, input CreateTransferInput) (transfer domain.Transfer, alreadyCreated bool, err error)
	Get(ctx context.Context, transferID uuid.UUID) (domain.Transfer, error)
	ListMovements(ctx context.Context, accountID uuid.UUID, page PageRequest) (MovementPage, error)
}

type CreateTransferInput struct {
	FromAccountID uuid.UUID
	ToAccountID   uuid.UUID
	Amount        int64
	Currency      string
	Metadata      domain.TransferMetadata
}

type PageRequest struct {
	Cursor string
	Limit  int
}

// MovementPage is newest first.
type MovementPage struct {
	Movements  []domain.Movement
	NextCursor string
}
