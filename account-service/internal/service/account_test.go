package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoelTeoGom/ledger/account-service/internal/domain"
	"github.com/JoelTeoGom/ledger/account-service/internal/ports"
	"github.com/JoelTeoGom/ledger/account-service/internal/service"
)

var testNow = time.Date(2026, time.December, 1, 12, 0, 0, 123456789, time.UTC)

// fakeRepository mirrors the SQL rules: unique idempotency keys, a failed change saves nothing
// and the balance is never written.
type fakeRepository struct {
	accounts        map[uuid.UUID]domain.Account
	idempotencyKeys map[string]uuid.UUID
	// raceWinner is inserted by a concurrent request after the lookup and before Create.
	raceWinner *domain.Account
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		accounts:        map[uuid.UUID]domain.Account{},
		idempotencyKeys: map[string]uuid.UUID{},
	}
}

func (f *fakeRepository) Create(_ context.Context, account domain.Account, idempotencyKey string) error {
	if f.raceWinner != nil {
		f.accounts[f.raceWinner.ID] = *f.raceWinner
		f.idempotencyKeys[idempotencyKey] = f.raceWinner.ID
		f.raceWinner = nil
		return domain.ErrDuplicateKey
	}
	if idempotencyKey != "" {
		if _, taken := f.idempotencyKeys[idempotencyKey]; taken {
			return domain.ErrDuplicateKey
		}
		f.idempotencyKeys[idempotencyKey] = account.ID
	}
	f.accounts[account.ID] = account
	return nil
}

func (f *fakeRepository) GetByIdempotencyKey(_ context.Context, idempotencyKey string) (domain.Account, error) {
	accountID, found := f.idempotencyKeys[idempotencyKey]
	if !found {
		return domain.Account{}, domain.ErrNotFound
	}
	return f.accounts[accountID], nil
}

func (f *fakeRepository) GetByID(_ context.Context, accountID uuid.UUID) (domain.Account, error) {
	account, found := f.accounts[accountID]
	if !found {
		return domain.Account{}, domain.ErrNotFound
	}
	return account, nil
}

func (f *fakeRepository) List(_ context.Context, _ ports.PageRequest) (ports.AccountPage, error) {
	accounts := make([]domain.Account, 0, len(f.accounts))
	for _, account := range f.accounts {
		accounts = append(accounts, account)
	}
	return ports.AccountPage{Accounts: accounts}, nil
}

func (f *fakeRepository) Update(_ context.Context, accountID uuid.UUID, change func(account *domain.Account) error) (domain.Account, error) {
	stored, found := f.accounts[accountID]
	if !found {
		return domain.Account{}, domain.ErrNotFound
	}

	changed := stored
	if err := change(&changed); err != nil {
		return domain.Account{}, err
	}
	changed.Balance = stored.Balance
	f.accounts[accountID] = changed
	return changed, nil
}

func newService(repository *fakeRepository) *service.AccountService {
	return service.NewAccountService(repository, func() time.Time { return testNow })
}

func seedAccount(repository *fakeRepository, balance int64, allowNegative bool, status domain.Status) domain.Account {
	account := domain.Account{
		ID:            uuid.Must(uuid.NewV7()),
		Name:          "wallet",
		Currency:      "EUR",
		Balance:       balance,
		AllowNegative: allowNegative,
		Status:        status,
		CreatedAt:     testNow.Add(-time.Hour),
		UpdatedAt:     testNow.Add(-time.Hour),
	}
	repository.accounts[account.ID] = account
	return account
}

func pointer[T any](value T) *T {
	return &value
}

func TestCreateStartsActiveWithZeroBalance(t *testing.T) {
	repository := newFakeRepository()

	account, alreadyCreated, err := newService(repository).Create(context.Background(), "", ports.CreateAccountInput{
		Name:     "  wallet of user 42  ",
		Currency: "eur",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if alreadyCreated {
		t.Error("a new account was reported as already created")
	}
	if account.ID.Version() != 7 {
		t.Errorf("id version = %d, want 7", account.ID.Version())
	}
	if account.Balance != 0 {
		t.Errorf("balance = %d, want 0", account.Balance)
	}
	if account.Status != domain.StatusActive {
		t.Errorf("status = %q, want active", account.Status)
	}
	if account.Currency != "EUR" || account.Name != "wallet of user 42" {
		t.Errorf("currency, name = %q, %q, want EUR, wallet of user 42", account.Currency, account.Name)
	}
	wantTime := testNow.Truncate(time.Microsecond)
	if !account.CreatedAt.Equal(wantTime) || !account.UpdatedAt.Equal(wantTime) {
		t.Errorf("timestamps = %v, %v, want %v", account.CreatedAt, account.UpdatedAt, wantTime)
	}
	if _, stored := repository.accounts[account.ID]; !stored {
		t.Error("account was not stored")
	}
}

func TestCreateRejectsInvalidInput(t *testing.T) {
	tests := map[string]ports.CreateAccountInput{
		"empty name":           {Name: "   ", Currency: "EUR"},
		"name too long":        {Name: string(make([]rune, 256)), Currency: "EUR"},
		"currency too short":   {Name: "wallet", Currency: "EU"},
		"currency with digits": {Name: "wallet", Currency: "E1R"},
		"empty currency":       {Name: "wallet"},
	}

	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			repository := newFakeRepository()

			_, _, err := newService(repository).Create(context.Background(), "", input)

			if !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("error = %v, want ErrInvalidInput", err)
			}
			if len(repository.accounts) != 0 {
				t.Error("an invalid account was stored")
			}
		})
	}
}

func TestCreateReplayWithTheSameKeyReturnsTheCurrentAccount(t *testing.T) {
	repository := newFakeRepository()
	accountService := newService(repository)
	input := ports.CreateAccountInput{Name: "wallet", Currency: "EUR"}

	first, _, err := accountService.Create(context.Background(), "request-1", input)
	if err != nil {
		t.Fatalf("first create: %v", err)
	}
	renamed, err := accountService.Update(context.Background(), first.ID, ports.UpdateAccountInput{Name: pointer("savings")})
	if err != nil {
		t.Fatalf("rename: %v", err)
	}

	replay, alreadyCreated, err := accountService.Create(context.Background(), "request-1", input)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}

	if !alreadyCreated {
		t.Error("the replay was reported as a new account")
	}
	if replay != renamed {
		t.Errorf("replay = %+v, want the current account %+v", replay, renamed)
	}
	if len(repository.accounts) != 1 {
		t.Errorf("stored %d accounts, want 1", len(repository.accounts))
	}
}

func TestCreateWithAUsedKeyIgnoresTheNewInput(t *testing.T) {
	repository := newFakeRepository()
	accountService := newService(repository)

	first, _, err := accountService.Create(context.Background(), "request-1", ports.CreateAccountInput{Name: "wallet", Currency: "EUR"})
	if err != nil {
		t.Fatalf("first create: %v", err)
	}

	replay, alreadyCreated, err := accountService.Create(context.Background(), "request-1", ports.CreateAccountInput{Name: "other", Currency: "USD"})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}

	if !alreadyCreated || replay != first {
		t.Errorf("got %+v (already created %v), want the first account %+v", replay, alreadyCreated, first)
	}
	if len(repository.accounts) != 1 {
		t.Errorf("stored %d accounts, want 1", len(repository.accounts))
	}
}

func TestCreateThatLosesTheRaceReturnsTheWinner(t *testing.T) {
	repository := newFakeRepository()
	winner := domain.Account{ID: uuid.Must(uuid.NewV7()), Name: "wallet", Currency: "EUR", Status: domain.StatusActive}
	repository.raceWinner = &winner

	account, alreadyCreated, err := newService(repository).Create(context.Background(), "request-1", ports.CreateAccountInput{
		Name:     "wallet",
		Currency: "EUR",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if !alreadyCreated || account != winner {
		t.Errorf("got %+v (already created %v), want the winner %+v", account, alreadyCreated, winner)
	}
	if len(repository.accounts) != 1 {
		t.Errorf("stored %d accounts, want 1", len(repository.accounts))
	}
}

func TestGetReturnsNotFound(t *testing.T) {
	_, err := newService(newFakeRepository()).Get(context.Background(), uuid.Must(uuid.NewV7()))

	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
}

func TestUpdateChangesOnlyTheGivenFields(t *testing.T) {
	repository := newFakeRepository()
	stored := seedAccount(repository, 500, false, domain.StatusActive)

	account, err := newService(repository).Update(context.Background(), stored.ID, ports.UpdateAccountInput{
		Name: pointer("savings"),
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}

	if account.Name != "savings" {
		t.Errorf("name = %q, want savings", account.Name)
	}
	if account.AllowNegative != stored.AllowNegative || account.Balance != stored.Balance || account.Currency != stored.Currency {
		t.Errorf("fields outside the input changed: %+v", account)
	}
	if !account.UpdatedAt.Equal(testNow.Truncate(time.Microsecond)) {
		t.Errorf("updated_at = %v, want %v", account.UpdatedAt, testNow)
	}
}

func TestUpdateRejectsInvalidChanges(t *testing.T) {
	tests := map[string]struct {
		balance int64
		status  domain.Status
		input   ports.UpdateAccountInput
		wantErr error
	}{
		"empty name": {
			status:  domain.StatusActive,
			input:   ports.UpdateAccountInput{Name: pointer("")},
			wantErr: domain.ErrInvalidInput,
		},
		"disallow negative while negative": {
			balance: -100,
			status:  domain.StatusActive,
			input:   ports.UpdateAccountInput{AllowNegative: pointer(false)},
			wantErr: domain.ErrNegativeBalance,
		},
		"closed account": {
			status:  domain.StatusClosed,
			input:   ports.UpdateAccountInput{Name: pointer("savings")},
			wantErr: domain.ErrAccountClosed,
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			repository := newFakeRepository()
			stored := seedAccount(repository, test.balance, true, test.status)

			_, err := newService(repository).Update(context.Background(), stored.ID, test.input)

			if !errors.Is(err, test.wantErr) {
				t.Fatalf("error = %v, want %v", err, test.wantErr)
			}
			if repository.accounts[stored.ID] != stored {
				t.Error("a rejected change was saved")
			}
		})
	}
}

func TestUpdateReturnsNotFound(t *testing.T) {
	_, err := newService(newFakeRepository()).Update(context.Background(), uuid.Must(uuid.NewV7()), ports.UpdateAccountInput{
		Name: pointer("savings"),
	})

	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
}

func TestCloseWithZeroBalance(t *testing.T) {
	repository := newFakeRepository()
	stored := seedAccount(repository, 0, false, domain.StatusActive)

	account, err := newService(repository).Close(context.Background(), stored.ID)
	if err != nil {
		t.Fatalf("close: %v", err)
	}

	if account.Status != domain.StatusClosed {
		t.Errorf("status = %q, want closed", account.Status)
	}
	if repository.accounts[stored.ID].Status != domain.StatusClosed {
		t.Error("closed status was not saved")
	}
}

func TestCloseRejectsNonZeroBalance(t *testing.T) {
	for _, balance := range []int64{1, -1} {
		repository := newFakeRepository()
		stored := seedAccount(repository, balance, true, domain.StatusActive)

		_, err := newService(repository).Close(context.Background(), stored.ID)

		if !errors.Is(err, domain.ErrNonZeroBalance) {
			t.Fatalf("balance %d: error = %v, want ErrNonZeroBalance", balance, err)
		}
		if repository.accounts[stored.ID].Status != domain.StatusActive {
			t.Errorf("balance %d: account was closed", balance)
		}
	}
}

func TestCloseAnAlreadyClosedAccountReturnsIt(t *testing.T) {
	repository := newFakeRepository()
	stored := seedAccount(repository, 0, false, domain.StatusClosed)

	account, err := newService(repository).Close(context.Background(), stored.ID)
	if err != nil {
		t.Fatalf("close: %v", err)
	}

	if account != stored {
		t.Errorf("account = %+v, want it unchanged: %+v", account, stored)
	}
}
