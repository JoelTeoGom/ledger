package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/JoelTeoGom/ledger/account-service/internal/domain"
	"github.com/JoelTeoGom/ledger/account-service/internal/ports"
)

type AccountService struct {
	accounts ports.AccountRepository
	clock    func() time.Time
}

var _ ports.AccountService = (*AccountService)(nil)

func NewAccountService(accounts ports.AccountRepository, clock func() time.Time) *AccountService {
	return &AccountService{accounts: accounts, clock: clock}
}

func (s *AccountService) Create(ctx context.Context, input ports.CreateAccountInput) (domain.Account, error) {
	accountID, err := uuid.NewV7()
	if err != nil {
		return domain.Account{}, fmt.Errorf("generate account id: %w", err)
	}

	account, err := domain.NewAccount(domain.NewAccountParams{
		ID:            accountID,
		Name:          input.Name,
		Currency:      input.Currency,
		AllowNegative: input.AllowNegative,
	}, s.now())
	if err != nil {
		return domain.Account{}, err
	}

	if err := s.accounts.Create(ctx, account); err != nil {
		return domain.Account{}, err
	}
	return account, nil
}

func (s *AccountService) Get(ctx context.Context, accountID uuid.UUID) (domain.Account, error) {
	return s.accounts.GetByID(ctx, accountID)
}

func (s *AccountService) List(ctx context.Context, page ports.PageRequest) (ports.AccountPage, error) {
	return s.accounts.List(ctx, page)
}

func (s *AccountService) Update(ctx context.Context, accountID uuid.UUID, input ports.UpdateAccountInput) (domain.Account, error) {
	now := s.now()
	return s.accounts.Update(ctx, accountID, func(account *domain.Account) error {
		if err := applyChanges(account, input); err != nil {
			return err
		}
		account.UpdatedAt = now
		return nil
	})
}

func (s *AccountService) Close(ctx context.Context, accountID uuid.UUID) (domain.Account, error) {
	now := s.now()
	return s.accounts.Update(ctx, accountID, func(account *domain.Account) error {
		if account.Status == domain.StatusClosed {
			return nil
		}
		return account.Close(now)
	})
}

// TIMESTAMPTZ keeps microseconds, so the returned account matches what was stored.
func (s *AccountService) now() time.Time {
	return s.clock().UTC().Truncate(time.Microsecond)
}

func applyChanges(account *domain.Account, input ports.UpdateAccountInput) error {
	if input.Name != nil {
		if err := account.Rename(*input.Name); err != nil {
			return err
		}
	}
	if input.AllowNegative != nil {
		if err := account.ChangeAllowNegative(*input.AllowNegative); err != nil {
			return err
		}
	}
	return nil
}
