package httpapi

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/JoelTeoGom/ledger/account-service/internal/domain"
)

type accountOperation func(ctx context.Context, accountID uuid.UUID) (domain.Account, error)

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, HealthResponse{
		Status:  "ok",
		Service: s.serviceName,
		Version: s.serviceVersion,
	})
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request) error {
	idempotencyKey, err := parseIdempotencyKey(r.Header.Get(idempotencyKeyHeader))
	if err != nil {
		return err
	}

	var request CreateAccountRequest
	if err := decodeJSON(w, r, &request); err != nil {
		return err
	}

	account, alreadyCreated, err := s.accountService.Create(r.Context(), idempotencyKey, request.toInput())
	if err != nil {
		return err
	}

	status := http.StatusCreated
	if alreadyCreated {
		status = http.StatusOK
	}
	w.Header().Set("Location", "/accounts/"+account.ID.String())
	writeJSON(w, status, toAccountResponse(account))
	return nil
}

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) error {
	page, err := parsePageRequest(r)
	if err != nil {
		return err
	}

	accountPage, err := s.accountService.List(r.Context(), page)
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, toAccountPageResponse(accountPage))
	return nil
}

func (s *Server) getAccount(w http.ResponseWriter, r *http.Request) error {
	return s.applyToAccount(w, r, s.accountService.Get)
}

func (s *Server) updateAccount(w http.ResponseWriter, r *http.Request) error {
	accountID, err := parseAccountID(r)
	if err != nil {
		return err
	}

	var request UpdateAccountRequest
	if err := decodeJSON(w, r, &request); err != nil {
		return err
	}

	account, err := s.accountService.Update(r.Context(), accountID, request.toInput())
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, toAccountResponse(account))
	return nil
}

func (s *Server) closeAccount(w http.ResponseWriter, r *http.Request) error {
	return s.applyToAccount(w, r, s.accountService.Close)
}

func (s *Server) applyToAccount(w http.ResponseWriter, r *http.Request, operation accountOperation) error {
	accountID, err := parseAccountID(r)
	if err != nil {
		return err
	}

	account, err := operation(r.Context(), accountID)
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, toAccountResponse(account))
	return nil
}
