//go:build e2e

// Needs both services running with the seeds loaded. Each test creates its own accounts through
// the account-service and funds them from the seeded system:external account, so runs repeat.
// E2E_TRANSFER_URL and E2E_ACCOUNT_URL point to them.
package e2e_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

const (
	concurrentRequests = 20

	seededSystemExternalEUR = "01938000-0000-7000-8000-000000000001"
)

type movementResponse struct {
	TransferID string    `json:"transfer_id"`
	AccountID  string    `json:"account_id"`
	Amount     int64     `json:"amount"`
	CreatedAt  time.Time `json:"created_at"`
}

type transferResponse struct {
	ID            string             `json:"id"`
	FromAccountID string             `json:"from_account_id"`
	ToAccountID   string             `json:"to_account_id"`
	Amount        int64              `json:"amount"`
	Currency      string             `json:"currency"`
	Movements     []movementResponse `json:"movements"`
	CreatedAt     time.Time          `json:"created_at"`
}

type movementPageResponse struct {
	Movements  []movementResponse `json:"movements"`
	NextCursor string             `json:"next_cursor"`
}

type accountResponse struct {
	ID      string `json:"id"`
	Balance int64  `json:"balance"`
}

type errorResponse struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

type response struct {
	status  int
	headers http.Header
	body    []byte
}

type client struct {
	t       *testing.T
	baseURL string
}

func transfersAPI(t *testing.T) client {
	return client{t: t, baseURL: envOrDefault("E2E_TRANSFER_URL", "http://127.0.0.1:8081")}
}

func accountsAPI(t *testing.T) client {
	return client{t: t, baseURL: envOrDefault("E2E_ACCOUNT_URL", "http://127.0.0.1:8080")}
}

func envOrDefault(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func (c client) attempt(method, target string, payload any, headers map[string]string) (response, error) {
	var reader io.Reader
	switch value := payload.(type) {
	case nil:
	case string:
		reader = strings.NewReader(value)
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return response{}, err
		}
		reader = bytes.NewReader(encoded)
	}

	request, err := http.NewRequest(method, c.baseURL+target, reader)
	if err != nil {
		return response{}, err
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}

	result, err := http.DefaultClient.Do(request)
	if err != nil {
		return response{}, err
	}
	defer result.Body.Close()

	body, err := io.ReadAll(result.Body)
	if err != nil {
		return response{}, err
	}
	return response{status: result.StatusCode, headers: result.Header, body: body}, nil
}

func (c client) send(wantStatus int, method, target string, payload any, headers map[string]string) response {
	c.t.Helper()
	result, err := c.attempt(method, target, payload, headers)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, target, err)
	}
	if result.status != wantStatus {
		c.t.Fatalf("%s %s: status %d, want %d: %s", method, target, result.status, wantStatus, result.body)
	}
	return result
}

func decode[T any](t *testing.T, result response) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(result.body, &value); err != nil {
		t.Fatalf("decode %s: %v", result.body, err)
	}
	return value
}

func withKey(idempotencyKey string) map[string]string {
	return map[string]string{"Idempotency-Key": idempotencyKey}
}

func transferPayload(fromAccountID, toAccountID string, amount int64) map[string]any {
	return map[string]any{
		"from_account_id": fromAccountID,
		"to_account_id":   toAccountID,
		"amount":          amount,
		"currency":        "EUR",
		"metadata":        map[string]any{"description": "e2e", "external_ref": "e2e:" + uuid.NewString()},
	}
}

// newAccount creates an account and tops it up from system:external when balance is positive.
func newAccount(t *testing.T, currency string, balance int64) string {
	t.Helper()
	account := decode[accountResponse](t, accountsAPI(t).send(http.StatusCreated, http.MethodPost, "/accounts",
		map[string]any{"name": "wallet:e2e", "currency": currency}, nil))

	if balance > 0 {
		transfersAPI(t).send(http.StatusCreated, http.MethodPost, "/transfers",
			transferPayload(seededSystemExternalEUR, account.ID, balance), withKey(uuid.NewString()))
	}
	return account.ID
}

func balanceOf(t *testing.T, accountID string) int64 {
	t.Helper()
	return decode[accountResponse](t, accountsAPI(t).send(http.StatusOK, http.MethodGet, "/accounts/"+accountID, nil, nil)).Balance
}

func TestHealth(t *testing.T) {
	transfersAPI(t).send(http.StatusOK, http.MethodGet, "/health", nil, nil)
}

func TestTransferMovesTheAmount(t *testing.T) {
	api := transfersAPI(t)
	alice := newAccount(t, "EUR", 1000)
	bob := newAccount(t, "EUR", 0)

	result := api.send(http.StatusCreated, http.MethodPost, "/transfers", transferPayload(alice, bob, 300), withKey(uuid.NewString()))
	transfer := decode[transferResponse](t, result)

	if location := result.headers.Get("Location"); location != "/transfers/"+transfer.ID {
		t.Errorf("Location = %q, want /transfers/%s", location, transfer.ID)
	}
	if len(transfer.Movements) != 2 || transfer.Movements[0].Amount != -300 || transfer.Movements[1].Amount != 300 {
		t.Errorf("movements = %+v, want -300 and +300", transfer.Movements)
	}
	if balance := balanceOf(t, alice); balance != 700 {
		t.Errorf("alice balance = %d, want 700", balance)
	}
	if balance := balanceOf(t, bob); balance != 300 {
		t.Errorf("bob balance = %d, want 300", balance)
	}

	stored := decode[transferResponse](t, api.send(http.StatusOK, http.MethodGet, "/transfers/"+transfer.ID, nil, nil))
	if stored.ID != transfer.ID || stored.Amount != 300 || len(stored.Movements) != 2 || !stored.CreatedAt.Equal(transfer.CreatedAt) {
		t.Errorf("stored = %+v, want %+v", stored, transfer)
	}
}

func TestReplayReturnsTheFirstTransfer(t *testing.T) {
	api := transfersAPI(t)
	alice := newAccount(t, "EUR", 1000)
	bob := newAccount(t, "EUR", 0)
	key := withKey(uuid.NewString())

	first := decode[transferResponse](t, api.send(http.StatusCreated, http.MethodPost, "/transfers", transferPayload(alice, bob, 300), key))
	replay := decode[transferResponse](t, api.send(http.StatusOK, http.MethodPost, "/transfers", transferPayload(alice, bob, 999), key))

	if replay.ID != first.ID || replay.Amount != 300 {
		t.Errorf("replay = %+v, want the first transfer %+v", replay, first)
	}
	if balance := balanceOf(t, alice); balance != 700 {
		t.Errorf("alice balance = %d, want 700: the money moved twice", balance)
	}
}

func TestRejectionsAreUnprocessable(t *testing.T) {
	api := transfersAPI(t)
	alice := newAccount(t, "EUR", 100)
	bob := newAccount(t, "EUR", 0)
	pounds := newAccount(t, "GBP", 0)
	closed := newAccount(t, "EUR", 0)
	accountsAPI(t).send(http.StatusOK, http.MethodPost, "/accounts/"+closed+"/close", nil, nil)

	tests := map[string]struct {
		payload  map[string]any
		wantCode string
	}{
		"insufficient funds":  {transferPayload(alice, bob, 101), "insufficient_funds"},
		"closed destination":  {transferPayload(alice, closed, 1), "account_closed"},
		"currency mismatch":   {transferPayload(alice, pounds, 1), "currency_mismatch"},
		"missing destination": {transferPayload(alice, uuid.NewString(), 1), "account_not_found"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			result := api.send(http.StatusUnprocessableEntity, http.MethodPost, "/transfers", test.payload, withKey(uuid.NewString()))

			if code := decode[errorResponse](t, result).Code; code != test.wantCode {
				t.Errorf("code = %q, want %q", code, test.wantCode)
			}
		})
	}

	if balance := balanceOf(t, alice); balance != 100 {
		t.Errorf("alice balance = %d, want 100", balance)
	}
}

func TestReplayOfARejectionDoesNotCheckAgain(t *testing.T) {
	api := transfersAPI(t)
	alice := newAccount(t, "EUR", 50)
	bob := newAccount(t, "EUR", 0)
	key := withKey(uuid.NewString())

	api.send(http.StatusUnprocessableEntity, http.MethodPost, "/transfers", transferPayload(alice, bob, 100), key)
	api.send(http.StatusCreated, http.MethodPost, "/transfers", transferPayload(seededSystemExternalEUR, alice, 1000), withKey(uuid.NewString()))

	result := api.send(http.StatusUnprocessableEntity, http.MethodPost, "/transfers", transferPayload(alice, bob, 100), key)

	if code := decode[errorResponse](t, result).Code; code != "insufficient_funds" {
		t.Errorf("code = %q, want the stored insufficient_funds", code)
	}
	if balance := balanceOf(t, bob); balance != 0 {
		t.Errorf("bob balance = %d, want 0", balance)
	}
}

func TestInvalidRequestsDoNotUseTheKey(t *testing.T) {
	api := transfersAPI(t)
	alice := newAccount(t, "EUR", 100)
	bob := newAccount(t, "EUR", 0)
	key := withKey(uuid.NewString())

	api.send(http.StatusBadRequest, http.MethodPost, "/transfers", transferPayload(alice, bob, 1), nil)

	sameAccount := transferPayload(alice, alice, 1)
	zeroAmount := transferPayload(alice, bob, 0)
	badCurrency := transferPayload(alice, bob, 1)
	badCurrency["currency"] = "E1R"
	withBalance := transferPayload(alice, bob, 1)
	withBalance["balance"] = 1

	for name, payload := range map[string]any{
		"same account":  sameAccount,
		"zero amount":   zeroAmount,
		"bad currency":  badCurrency,
		"unknown field": withBalance,
		"not json":      "{",
	} {
		t.Run(name, func(t *testing.T) {
			api.send(http.StatusBadRequest, http.MethodPost, "/transfers", payload, key)
		})
	}

	api.send(http.StatusCreated, http.MethodPost, "/transfers", transferPayload(alice, bob, 1), key)
}

func TestConcurrentTransfersWithTheSameKeyMoveMoneyOnce(t *testing.T) {
	api := transfersAPI(t)
	alice := newAccount(t, "EUR", 1000)
	bob := newAccount(t, "EUR", 0)
	key := withKey(uuid.NewString())

	results := make([]response, concurrentRequests)
	failures := make([]error, concurrentRequests)
	var group sync.WaitGroup
	for i := range concurrentRequests {
		group.Go(func() {
			results[i], failures[i] = api.attempt(http.MethodPost, "/transfers", transferPayload(alice, bob, 10), key)
		})
	}
	group.Wait()

	created := 0
	ids := map[string]bool{}
	for i, result := range results {
		if failures[i] != nil {
			t.Fatal(failures[i])
		}
		if result.status == http.StatusCreated {
			created++
		} else if result.status != http.StatusOK {
			t.Fatalf("status %d: %s", result.status, result.body)
		}
		ids[decode[transferResponse](t, result).ID] = true
	}

	if created != 1 || len(ids) != 1 {
		t.Errorf("created %d, distinct ids %d", created, len(ids))
	}
	if balance := balanceOf(t, bob); balance != 10 {
		t.Errorf("bob balance = %d, want 10", balance)
	}
}

func TestConcurrentTransfersNeverOverdraw(t *testing.T) {
	api := transfersAPI(t)
	alice := newAccount(t, "EUR", 100)
	bob := newAccount(t, "EUR", 0)

	statuses := make([]int, concurrentRequests)
	var group sync.WaitGroup
	for i := range concurrentRequests {
		group.Go(func() {
			result, err := api.attempt(http.MethodPost, "/transfers", transferPayload(alice, bob, 10), withKey(uuid.NewString()))
			if err == nil {
				statuses[i] = result.status
			}
		})
	}
	group.Wait()

	accepted, rejected := 0, 0
	for _, status := range statuses {
		switch status {
		case http.StatusCreated:
			accepted++
		case http.StatusUnprocessableEntity:
			rejected++
		default:
			t.Errorf("unexpected status %d", status)
		}
	}

	if accepted != 10 || rejected != 10 {
		t.Errorf("accepted %d, rejected %d, want 10 and 10", accepted, rejected)
	}
	if balance := balanceOf(t, alice); balance != 0 {
		t.Errorf("alice balance = %d, want 0", balance)
	}
}

func TestCrossedTransfersDoNotDeadlock(t *testing.T) {
	api := transfersAPI(t)
	alice := newAccount(t, "EUR", 1000)
	bob := newAccount(t, "EUR", 1000)

	statuses := make([]int, 2*concurrentRequests)
	var group sync.WaitGroup
	for i := range concurrentRequests {
		group.Go(func() {
			result, err := api.attempt(http.MethodPost, "/transfers", transferPayload(alice, bob, 1), withKey(uuid.NewString()))
			if err == nil {
				statuses[2*i] = result.status
			}
		})
		group.Go(func() {
			result, err := api.attempt(http.MethodPost, "/transfers", transferPayload(bob, alice, 1), withKey(uuid.NewString()))
			if err == nil {
				statuses[2*i+1] = result.status
			}
		})
	}
	group.Wait()

	for _, status := range statuses {
		if status != http.StatusCreated {
			t.Fatalf("status %d, want every transfer created", status)
		}
	}
	if aliceBalance, bobBalance := balanceOf(t, alice), balanceOf(t, bob); aliceBalance != 1000 || bobBalance != 1000 {
		t.Errorf("balances = %d, %d, want 1000 and 1000", aliceBalance, bobBalance)
	}
}

func TestMovementsPaginateNewestFirst(t *testing.T) {
	api := transfersAPI(t)
	alice := newAccount(t, "EUR", 1000)
	bob := newAccount(t, "EUR", 0)
	for range 4 {
		api.send(http.StatusCreated, http.MethodPost, "/transfers", transferPayload(alice, bob, 10), withKey(uuid.NewString()))
	}

	var movements []movementResponse
	target := "/accounts/" + alice + "/movements?limit=2"
	for pages := 0; ; pages++ {
		if pages > 3 {
			t.Fatal("pagination did not end")
		}
		page := decode[movementPageResponse](t, api.send(http.StatusOK, http.MethodGet, target, nil, nil))
		movements = append(movements, page.Movements...)
		if page.NextCursor == "" {
			break
		}
		target = "/accounts/" + alice + "/movements?limit=2&cursor=" + page.NextCursor
	}

	// The top-up plus four transfers out.
	if len(movements) != 5 {
		t.Fatalf("got %d movements, want 5", len(movements))
	}
	for i := 1; i < len(movements); i++ {
		if movements[i-1].TransferID <= movements[i].TransferID {
			t.Errorf("movements are not newest first at %d", i)
		}
	}
	if oldest := movements[len(movements)-1]; oldest.Amount != 1000 {
		t.Errorf("oldest movement = %+v, want the top-up of 1000", oldest)
	}
}

func TestReadErrors(t *testing.T) {
	api := transfersAPI(t)

	api.send(http.StatusNotFound, http.MethodGet, "/transfers/"+uuid.NewString(), nil, nil)
	api.send(http.StatusBadRequest, http.MethodGet, "/transfers/not-a-uuid", nil, nil)
	api.send(http.StatusBadRequest, http.MethodGet, "/accounts/"+uuid.NewString()+"/movements?limit=101", nil, nil)
	api.send(http.StatusBadRequest, http.MethodGet, "/accounts/"+uuid.NewString()+"/movements?cursor=nope", nil, nil)
}
