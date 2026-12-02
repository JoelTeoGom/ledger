package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/JoelTeoGom/ledger/transfer-service/internal/domain"
	"github.com/JoelTeoGom/ledger/transfer-service/internal/ports"
)

type TransferService struct {
	transfers ports.TransferRepository
	clock     func() time.Time
}

var _ ports.TransferService = (*TransferService)(nil)

func NewTransferService(transfers ports.TransferRepository, clock func() time.Time) *TransferService {
	return &TransferService{transfers: transfers, clock: clock}
}

func (s *TransferService) Create(ctx context.Context, idempotencyKey string, input ports.CreateTransferInput) (domain.Transfer, bool, error) {
	transferID, err := uuid.NewV7()
	if err != nil {
		return domain.Transfer{}, false, fmt.Errorf("generate transfer id: %w", err)
	}

	params := domain.NewTransferParams{
		ID:            transferID,
		FromAccountID: input.FromAccountID,
		ToAccountID:   input.ToAccountID,
		Amount:        input.Amount,
		Currency:      input.Currency,
		Metadata:      input.Metadata,
	}

	// A malformed request never claims the key, so the caller can fix it and retry with the same one.
	if err := params.Validate(); err != nil {
		return domain.Transfer{}, false, err
	}

	return s.transfers.Create(ctx, idempotencyKey, params.FromAccountID, params.ToAccountID, func(from, to *domain.Account) (domain.Transfer, error) {
		// Taken once the accounts are locked, so it is close to the commit.
		return domain.NewTransfer(params, from, to, s.now())
	})
}

func (s *TransferService) Get(ctx context.Context, transferID uuid.UUID) (domain.Transfer, error) {
	return s.transfers.GetByID(ctx, transferID)
}

func (s *TransferService) ListMovements(ctx context.Context, accountID uuid.UUID, page ports.PageRequest) (ports.MovementPage, error) {
	return s.transfers.ListMovements(ctx, accountID, page)
}

// TIMESTAMPTZ keeps microseconds, so the returned transfer matches what was stored.
func (s *TransferService) now() time.Time {
	return s.clock().UTC().Truncate(time.Microsecond)
}
