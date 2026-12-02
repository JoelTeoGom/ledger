package ports

import (
	"context"

	"github.com/google/uuid"

	"github.com/JoelTeoGom/ledger/account-service/internal/domain"
)

type AccountRepository interface {
	Create(ctx context.Context, account domain.Account) error
	GetByID(ctx context.Context, accountID uuid.UUID) (domain.Account, error)
	List(ctx context.Context, page PageRequest) (AccountPage, error)
	// Update locks the row, applies change and saves it in one transaction. It never writes the
	// balance, so it cannot overwrite one a transfer just committed.
	Update(ctx context.Context, accountID uuid.UUID, change func(account *domain.Account) error) (domain.Account, error)
}
