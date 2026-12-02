//go:build e2e

// Needs a running service with the seeds loaded. E2E_BASE_URL points to it.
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
	seededAliceWallet       = "01938000-0000-7000-8000-000000000002"
	seededClosedWallet      = "01938000-0000-7000-8000-000000000005"
)

type accountResponse struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Currency      string    `json:"currency"`
	Balance       int64     `json:"balance"`
	AllowNegative bool      `json:"allow_negative"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type pageResponse struct {
	Accounts   []accountResponse `json:"accounts"`
	NextCursor string            `json:"next_cursor"`
}

type response struct {
	status  int
	headers http.Header
	body    []byte
}

type client struct {
	t *testing.T
}

func baseURL() string {
	if value := os.Getenv("E2E_BASE_URL"); value != "" {
		return value
	}
	return "http://127.0.0.1:8080"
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

	request, err := http.NewRequest(method, baseURL()+target, reader)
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

func accountPayload() map[string]any {
	return map[string]any{"name": "wallet:e2e", "currency": "eur"}
}

func (c client) createAccount(payload map[string]any) accountResponse {
	c.t.Helper()
	return decode[accountResponse](c.t, c.send(http.StatusCreated, http.MethodPost, "/accounts", payload, nil))
}

func accountPath(accountID string) string {
	return "/accounts/" + accountID
}

func TestHealth(t *testing.T) {
	client{t: t}.send(http.StatusOK, http.MethodGet, "/health", nil, nil)
}

func TestCreateAccountStartsWithZeroBalance(t *testing.T) {
	api := client{t: t}

	result := api.send(http.StatusCreated, http.MethodPost, "/accounts", map[string]any{
		"name":           "  system:fees  ",
		"currency":       "eur",
		"allow_negative": true,
	}, nil)

	account := decode[accountResponse](t, result)
	if _, err := uuid.Parse(account.ID); err != nil {
		t.Errorf("id %q: %v", account.ID, err)
	}
	if account.Name != "system:fees" || account.Currency != "EUR" || !account.AllowNegative {
		t.Errorf("got %+v", account)
	}
	if account.Balance != 0 || account.Status != "active" {
		t.Errorf("balance %d, status %q", account.Balance, account.Status)
	}
	if location := result.headers.Get("Location"); location != accountPath(account.ID) {
		t.Errorf("location: %q", location)
	}
}

func TestCreateRejectsInvalidRequests(t *testing.T) {
	api := client{t: t}

	tests := map[string]any{
		"empty name":          map[string]any{"name": " ", "currency": "EUR"},
		"long name":           map[string]any{"name": strings.Repeat("a", 256), "currency": "EUR"},
		"missing currency":    map[string]any{"name": "wallet"},
		"currency too long":   map[string]any{"name": "wallet", "currency": "EURO"},
		"currency not letter": map[string]any{"name": "wallet", "currency": "E1R"},
		"balance is not set":  map[string]any{"name": "wallet", "currency": "EUR", "balance": 500},
		"unknown field":       map[string]any{"name": "wallet", "currency": "EUR", "owner": "alice"},
		"malformed json":      `{"name":`,
		"trailing data":       `{"name":"wallet","currency":"EUR"} {}`,
	}

	for name, payload := range tests {
		t.Run(name, func(t *testing.T) {
			client{t: t}.send(http.StatusBadRequest, http.MethodPost, "/accounts", payload, nil)
		})
	}
	api.send(http.StatusRequestEntityTooLarge, http.MethodPost, "/accounts", `{"name":"`+strings.Repeat("a", 1<<20)+`"}`, nil)
}

func TestIdempotencyKeyReplaysTheCreation(t *testing.T) {
	api := client{t: t}
	key := map[string]string{"Idempotency-Key": uuid.NewString()}

	first := decode[accountResponse](t, api.send(http.StatusCreated, http.MethodPost, "/accounts", accountPayload(), key))

	replay := decode[accountResponse](t, api.send(http.StatusOK, http.MethodPost, "/accounts", accountPayload(), key))
	if replay != first {
		t.Errorf("replay = %+v, want %+v", replay, first)
	}

	otherBody := decode[accountResponse](t, api.send(http.StatusOK, http.MethodPost, "/accounts", map[string]any{"name": "other", "currency": "USD"}, key))
	if otherBody != first {
		t.Errorf("a used key with another body = %+v, want the first account %+v", otherBody, first)
	}

	other := api.send(http.StatusCreated, http.MethodPost, "/accounts", accountPayload(), map[string]string{"Idempotency-Key": uuid.NewString()})
	if decode[accountResponse](t, other).ID == first.ID {
		t.Error("another key returned the same account")
	}

	api.send(http.StatusBadRequest, http.MethodPost, "/accounts", accountPayload(), map[string]string{"Idempotency-Key": "clé"})
	api.send(http.StatusBadRequest, http.MethodPost, "/accounts", accountPayload(), map[string]string{"Idempotency-Key": strings.Repeat("a", 256)})
}

func TestConcurrentCreatesWithTheSameKeyStoreOneAccount(t *testing.T) {
	api := client{t: t}
	key := map[string]string{"Idempotency-Key": uuid.NewString()}

	results := make([]response, concurrentRequests)
	failures := make([]error, concurrentRequests)
	var group sync.WaitGroup
	for i := range concurrentRequests {
		group.Go(func() {
			results[i], failures[i] = api.attempt(http.MethodPost, "/accounts", accountPayload(), key)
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
		ids[decode[accountResponse](t, result).ID] = true
	}

	if created != 1 || len(ids) != 1 {
		t.Errorf("created %d, distinct ids %d", created, len(ids))
	}
}

func TestGetAccount(t *testing.T) {
	api := client{t: t}
	account := api.createAccount(accountPayload())

	got := decode[accountResponse](t, api.send(http.StatusOK, http.MethodGet, accountPath(account.ID), nil, nil))

	if got != account {
		t.Errorf("got %+v\nwant %+v", got, account)
	}
	api.send(http.StatusNotFound, http.MethodGet, accountPath(uuid.NewString()), nil, nil)
	api.send(http.StatusBadRequest, http.MethodGet, accountPath("not-a-uuid"), nil, nil)
}

func TestListPaginatesInCreationOrder(t *testing.T) {
	api := client{t: t}
	start := api.createAccount(accountPayload())
	var created []string
	for range 5 {
		created = append(created, api.createAccount(accountPayload()).ID)
	}

	var seen []string
	cursor := start.ID
	for len(seen) < len(created) {
		page := decode[pageResponse](t, api.send(http.StatusOK, http.MethodGet, "/accounts?limit=2&cursor="+cursor, nil, nil))
		if len(page.Accounts) == 0 {
			break
		}
		for _, account := range page.Accounts {
			seen = append(seen, account.ID)
		}
		cursor = page.Accounts[len(page.Accounts)-1].ID
	}

	if strings.Join(seen[:len(created)], ",") != strings.Join(created, ",") {
		t.Errorf("seen %v\nwant %v", seen, created)
	}
}

func TestListRejectsInvalidParameters(t *testing.T) {
	api := client{t: t}

	for _, query := range []string{"limit=0", "limit=101", "limit=x", "cursor=not-a-uuid"} {
		api.send(http.StatusBadRequest, http.MethodGet, "/accounts?"+query, nil, nil)
	}
}

func TestPatchChangesOnlyTheGivenFields(t *testing.T) {
	api := client{t: t}
	account := api.createAccount(accountPayload())

	renamed := decode[accountResponse](t, api.send(http.StatusOK, http.MethodPatch, accountPath(account.ID), map[string]any{"name": "savings"}, nil))
	if renamed.Name != "savings" || renamed.AllowNegative != account.AllowNegative || renamed.Currency != account.Currency {
		t.Errorf("rename: %+v", renamed)
	}
	if !renamed.UpdatedAt.After(account.UpdatedAt) {
		t.Errorf("updated_at did not move: %v", renamed.UpdatedAt)
	}

	allowed := decode[accountResponse](t, api.send(http.StatusOK, http.MethodPatch, accountPath(account.ID), map[string]any{"allow_negative": true}, nil))
	if allowed.Name != "savings" || !allowed.AllowNegative {
		t.Errorf("allow negative: %+v", allowed)
	}

	api.send(http.StatusBadRequest, http.MethodPatch, accountPath(account.ID), map[string]any{"name": ""}, nil)
	api.send(http.StatusBadRequest, http.MethodPatch, accountPath(account.ID), map[string]any{"currency": "USD"}, nil)
	api.send(http.StatusBadRequest, http.MethodPatch, accountPath(account.ID), map[string]any{"balance": 100}, nil)
	api.send(http.StatusNotFound, http.MethodPatch, accountPath(uuid.NewString()), map[string]any{"name": "x"}, nil)
}

func TestCloseAccount(t *testing.T) {
	api := client{t: t}
	account := api.createAccount(accountPayload())

	closed := decode[accountResponse](t, api.send(http.StatusOK, http.MethodPost, accountPath(account.ID)+"/close", nil, nil))
	if closed.Status != "closed" {
		t.Fatalf("status %q", closed.Status)
	}

	again := decode[accountResponse](t, api.send(http.StatusOK, http.MethodPost, accountPath(account.ID)+"/close", nil, nil))
	if again != closed {
		t.Errorf("closing twice changed the account: %+v", again)
	}

	api.send(http.StatusConflict, http.MethodPatch, accountPath(account.ID), map[string]any{"name": "reopened"}, nil)
	api.send(http.StatusNotFound, http.MethodPost, accountPath(uuid.NewString())+"/close", nil, nil)
}

func TestSeededBalancesGuardTheRules(t *testing.T) {
	api := client{t: t}

	api.send(http.StatusConflict, http.MethodPost, accountPath(seededAliceWallet)+"/close", nil, nil)
	api.send(http.StatusConflict, http.MethodPatch, accountPath(seededSystemExternalEUR), map[string]any{"allow_negative": false}, nil)

	external := decode[accountResponse](t, api.send(http.StatusOK, http.MethodGet, accountPath(seededSystemExternalEUR), nil, nil))
	if external.Balance >= 0 || !external.AllowNegative {
		t.Errorf("system:external changed: %+v", external)
	}
	closed := decode[accountResponse](t, api.send(http.StatusOK, http.MethodGet, accountPath(seededClosedWallet), nil, nil))
	if closed.Status != "closed" {
		t.Errorf("closed wallet: %+v", closed)
	}
}

func TestAccountsCannotBeDeleted(t *testing.T) {
	api := client{t: t}
	account := api.createAccount(accountPayload())

	api.send(http.StatusMethodNotAllowed, http.MethodDelete, accountPath(account.ID), nil, nil)
}
