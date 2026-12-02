package ports

import (
	"context"

	"github.com/google/uuid"

	"github.com/JoelTeoGom/ledger/account-service/internal/domain"
)

type AccountService interface {
	Create(ctx context.Context, input CreateAccountInput) (domain.Account, error)
	Get(ctx context.Context, accountID uuid.UUID) (domain.Account, error)
	List(ctx context.Context, page PageRequest) (AccountPage, error)
	Update(ctx context.Context, accountID uuid.UUID, input UpdateAccountInput) (domain.Account, error)
	Close(ctx context.Context, accountID uuid.UUID) (domain.Account, error)
}

type CreateAccountInput struct {
	Name          string
	Currency      string
	AllowNegative bool
}

// UpdateAccountInput has PATCH semantics: a nil field stays unchanged.
type UpdateAccountInput struct {
	Name          *string
	AllowNegative *bool
}

type PageRequest struct {
	Cursor string
	Limit  int
}

type AccountPage struct {
	Accounts   []domain.Account
	NextCursor string
}
