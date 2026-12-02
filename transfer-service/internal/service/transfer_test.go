package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoelTeoGom/ledger/transfer-service/internal/domain"
	"github.com/JoelTeoGom/ledger/transfer-service/internal/ports"
	"github.com/JoelTeoGom/ledger/transfer-service/internal/service"
)

var testNow = time.Date(2026, time.December, 1, 12, 0, 0, 123456789, time.UTC)

type storedOutcome struct {
	transferID uuid.UUID
	rejection  domain.Rejection
}

// fakeRepository mirrors the SQL transaction: a used key returns what it stored, a rejection is
// stored with its key, any other error saves nothing, and balances move only by the movements.
type fakeRepository struct {
	accounts        map[uuid.UUID]domain.Account
	transfers       map[uuid.UUID]domain.Transfer
	idempotencyKeys map[string]storedOutcome
	createCalls     int
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		accounts:        map[uuid.UUID]domain.Account{},
		transfers:       map[uuid.UUID]domain.Transfer{},
		idempotencyKeys: map[string]storedOutcome{},
	}
}

func (f *fakeRepository) Create(_ context.Context, idempotencyKey string, fromAccountID, toAccountID uuid.UUID, execute ports.Execute) (domain.Transfer, bool, error) {
	f.createCalls++

	if outcome, used := f.idempotencyKeys[idempotencyKey]; used {
		if outcome.rejection != "" {
			return domain.Transfer{}, false, outcome.rejection
		}
		return f.transfers[outcome.transferID], true, nil
	}

	transfer, err := execute(f.lockedCopy(fromAccountID), f.lockedCopy(toAccountID))
	var rejection domain.Rejection
	if errors.As(err, &rejection) {
		f.idempotencyKeys[idempotencyKey] = storedOutcome{rejection: rejection}
		return domain.Transfer{}, false, rejection
	}
	if err != nil {
		return domain.Transfer{}, false, err
	}

	for _, movement := range transfer.Movements {
		account := f.accounts[movement.AccountID]
		account.Balance += movement.Amount
		f.accounts[movement.AccountID] = account
	}
	f.transfers[transfer.ID] = transfer
	f.idempotencyKeys[idempotencyKey] = storedOutcome{transferID: transfer.ID}
	return transfer, false, nil
}

func (f *fakeRepository) GetByID(_ context.Context, transferID uuid.UUID) (domain.Transfer, error) {
	transfer, found := f.transfers[transferID]
	if !found {
		return domain.Transfer{}, domain.ErrNotFound
	}
	return transfer, nil
}

func (f *fakeRepository) ListMovements(_ context.Context, accountID uuid.UUID, _ ports.PageRequest) (ports.MovementPage, error) {
	var movements []domain.Movement
	for _, transfer := range f.transfers {
		for _, movement := range transfer.Movements {
			if movement.AccountID == accountID {
				movements = append(movements, movement)
			}
		}
	}
	return ports.MovementPage{Movements: movements}, nil
}

// lockedCopy hands execute a copy, as the database does: what execute changes is never saved directly.
func (f *fakeRepository) lockedCopy(accountID uuid.UUID) *domain.Account {
	account, found := f.accounts[accountID]
	if !found {
		return nil
	}
	return &account
}

func newService(repository *fakeRepository) *service.TransferService {
	return service.NewTransferService(repository, func() time.Time { return testNow })
}

func seedAccount(repository *fakeRepository, currency string, balance int64, allowNegative bool, status domain.AccountStatus) domain.Account {
	account := domain.Account{
		ID:            uuid.Must(uuid.NewV7()),
		Currency:      currency,
		Balance:       balance,
		AllowNegative: allowNegative,
		Status:        status,
	}
	repository.accounts[account.ID] = account
	return account
}

func transferInput(from, to domain.Account, amount int64) ports.CreateTransferInput {
	return ports.CreateTransferInput{
		FromAccountID: from.ID,
		ToAccountID:   to.ID,
		Amount:        amount,
		Currency:      "EUR",
		Metadata:      domain.TransferMetadata{Description: "coffee", ExternalRef: "checkout:ord_123"},
	}
}

func TestCreateMovesTheAmountBetweenAccounts(t *testing.T) {
	repository := newFakeRepository()
	alice := seedAccount(repository, "EUR", 1000, false, domain.AccountStatusActive)
	bob := seedAccount(repository, "EUR", 0, false, domain.AccountStatusActive)

	transfer, alreadyCreated, err := newService(repository).Create(context.Background(), "request-1", transferInput(alice, bob, 300))
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if alreadyCreated {
		t.Error("a new transfer was reported as already created")
	}
	if transfer.ID.Version() != 7 {
		t.Errorf("id version = %d, want 7", transfer.ID.Version())
	}
	if transfer.Amount != 300 || transfer.Currency != "EUR" || transfer.Metadata.ExternalRef != "checkout:ord_123" {
		t.Errorf("transfer = %+v, want 300 EUR with its metadata", transfer)
	}
	if !transfer.CreatedAt.Equal(testNow.Truncate(time.Microsecond)) {
		t.Errorf("created_at = %v, want %v", transfer.CreatedAt, testNow)
	}

	if len(transfer.Movements) != 2 {
		t.Fatalf("got %d movements, want 2", len(transfer.Movements))
	}
	from, to := transfer.Movements[0], transfer.Movements[1]
	if from.AccountID != alice.ID || from.Amount != -300 || to.AccountID != bob.ID || to.Amount != 300 {
		t.Errorf("movements = %+v, want -300 on alice and +300 on bob", transfer.Movements)
	}

	if balance := repository.accounts[alice.ID].Balance; balance != 700 {
		t.Errorf("alice balance = %d, want 700", balance)
	}
	if balance := repository.accounts[bob.ID].Balance; balance != 300 {
		t.Errorf("bob balance = %d, want 300", balance)
	}
}

func TestCreateLetsANegativeAccountGoBelowZero(t *testing.T) {
	repository := newFakeRepository()
	external := seedAccount(repository, "EUR", 0, true, domain.AccountStatusActive)
	alice := seedAccount(repository, "EUR", 0, false, domain.AccountStatusActive)

	_, _, err := newService(repository).Create(context.Background(), "top-up-1", transferInput(external, alice, 500))
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if balance := repository.accounts[external.ID].Balance; balance != -500 {
		t.Errorf("external balance = %d, want -500", balance)
	}
}

func TestCreateUpperCasesTheCurrency(t *testing.T) {
	repository := newFakeRepository()
	alice := seedAccount(repository, "EUR", 1000, false, domain.AccountStatusActive)
	bob := seedAccount(repository, "EUR", 0, false, domain.AccountStatusActive)
	input := transferInput(alice, bob, 100)
	input.Currency = " eur "

	transfer, _, err := newService(repository).Create(context.Background(), "request-1", input)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if transfer.Currency != "EUR" {
		t.Errorf("currency = %q, want EUR", transfer.Currency)
	}
}

func TestCreateReplayWithTheSameKeyReturnsTheFirstTransfer(t *testing.T) {
	repository := newFakeRepository()
	alice := seedAccount(repository, "EUR", 1000, false, domain.AccountStatusActive)
	bob := seedAccount(repository, "EUR", 0, false, domain.AccountStatusActive)
	transferService := newService(repository)

	first, _, err := transferService.Create(context.Background(), "request-1", transferInput(alice, bob, 300))
	if err != nil {
		t.Fatalf("first create: %v", err)
	}

	replay, alreadyCreated, err := transferService.Create(context.Background(), "request-1", transferInput(alice, bob, 999))
	if err != nil {
		t.Fatalf("replay: %v", err)
	}

	if !alreadyCreated {
		t.Error("the replay was reported as a new transfer")
	}
	if replay.ID != first.ID || replay.Amount != 300 {
		t.Errorf("replay = %+v, want the first transfer %+v", replay, first)
	}
	if balance := repository.accounts[alice.ID].Balance; balance != 700 {
		t.Errorf("alice balance = %d, want 700: the money moved twice", balance)
	}
	if len(repository.transfers) != 1 {
		t.Errorf("stored %d transfers, want 1", len(repository.transfers))
	}
}

func TestCreateRejections(t *testing.T) {
	tests := map[string]struct {
		fromCurrency  string
		fromBalance   int64
		toStatus      domain.AccountStatus
		missingTo     bool
		wantRejection domain.Rejection
	}{
		"insufficient funds": {
			fromCurrency: "EUR", fromBalance: 99, toStatus: domain.AccountStatusActive,
			wantRejection: domain.RejectionInsufficientFunds,
		},
		"closed destination": {
			fromCurrency: "EUR", fromBalance: 1000, toStatus: domain.AccountStatusClosed,
			wantRejection: domain.RejectionAccountClosed,
		},
		"currency mismatch": {
			fromCurrency: "GBP", fromBalance: 1000, toStatus: domain.AccountStatusActive,
			wantRejection: domain.RejectionCurrencyMismatch,
		},
		"missing destination": {
			fromCurrency: "EUR", fromBalance: 1000, missingTo: true,
			wantRejection: domain.RejectionAccountNotFound,
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			repository := newFakeRepository()
			from := seedAccount(repository, test.fromCurrency, test.fromBalance, false, domain.AccountStatusActive)
			to := seedAccount(repository, "EUR", 0, false, test.toStatus)
			if test.missingTo {
				delete(repository.accounts, to.ID)
			}

			_, _, err := newService(repository).Create(context.Background(), "request-1", transferInput(from, to, 100))

			if !errors.Is(err, test.wantRejection) {
				t.Fatalf("error = %v, want %v", err, test.wantRejection)
			}
			if repository.accounts[from.ID] != from {
				t.Error("a rejected transfer changed the source account")
			}
			if len(repository.transfers) != 0 {
				t.Error("a rejected transfer was stored")
			}
			if outcome := repository.idempotencyKeys["request-1"]; outcome.rejection != test.wantRejection {
				t.Errorf("stored rejection = %q, want %q", outcome.rejection, test.wantRejection)
			}
		})
	}
}

func TestCreateReplayOfARejectionDoesNotCheckAgain(t *testing.T) {
	repository := newFakeRepository()
	alice := seedAccount(repository, "EUR", 50, false, domain.AccountStatusActive)
	bob := seedAccount(repository, "EUR", 0, false, domain.AccountStatusActive)
	transferService := newService(repository)

	_, _, err := transferService.Create(context.Background(), "request-1", transferInput(alice, bob, 100))
	if !errors.Is(err, domain.RejectionInsufficientFunds) {
		t.Fatalf("first create: error = %v, want insufficient funds", err)
	}

	alice.Balance = 1000
	repository.accounts[alice.ID] = alice

	_, alreadyCreated, err := transferService.Create(context.Background(), "request-1", transferInput(alice, bob, 100))

	if !errors.Is(err, domain.RejectionInsufficientFunds) || alreadyCreated {
		t.Fatalf("replay: error = %v (already created %v), want the stored rejection", err, alreadyCreated)
	}
	if balance := repository.accounts[alice.ID].Balance; balance != 1000 {
		t.Errorf("alice balance = %d, want 1000: the replay moved money", balance)
	}
}

func TestCreateRefusesInvalidInputWithoutClaimingTheKey(t *testing.T) {
	repository := newFakeRepository()
	alice := seedAccount(repository, "EUR", 1000, false, domain.AccountStatusActive)
	bob := seedAccount(repository, "EUR", 0, false, domain.AccountStatusActive)

	tests := map[string]func(input *ports.CreateTransferInput){
		"missing source":       func(input *ports.CreateTransferInput) { input.FromAccountID = uuid.Nil },
		"same account":         func(input *ports.CreateTransferInput) { input.ToAccountID = input.FromAccountID },
		"zero amount":          func(input *ports.CreateTransferInput) { input.Amount = 0 },
		"negative amount":      func(input *ports.CreateTransferInput) { input.Amount = -100 },
		"invalid currency":     func(input *ports.CreateTransferInput) { input.Currency = "E1R" },
		"description too long": func(input *ports.CreateTransferInput) { input.Metadata.Description = string(make([]rune, 256)) },
		"external ref too long": func(input *ports.CreateTransferInput) {
			input.Metadata.ExternalRef = string(make([]rune, 256))
		},
	}

	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			input := transferInput(alice, bob, 100)
			change(&input)

			_, _, err := newService(repository).Create(context.Background(), "request-1", input)

			if !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("error = %v, want ErrInvalidInput", err)
			}
			if repository.createCalls != 0 {
				t.Error("an invalid request reached the repository")
			}
		})
	}

	_, _, err := newService(repository).Create(context.Background(), "request-1", transferInput(alice, bob, 100))
	if err != nil {
		t.Fatalf("the fixed request with the same key: %v", err)
	}
}

func TestGetReturnsNotFound(t *testing.T) {
	_, err := newService(newFakeRepository()).Get(context.Background(), uuid.Must(uuid.NewV7()))

	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("error = %v, want ErrNotFound", err)
	}
}
