package httpapi

import (
	"net/http"
)

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, HealthResponse{
		Status:  "ok",
		Service: s.serviceName,
		Version: s.serviceVersion,
	})
}

func (s *Server) createTransfer(w http.ResponseWriter, r *http.Request) error {
	idempotencyKey, err := parseIdempotencyKey(r.Header.Get(idempotencyKeyHeader))
	if err != nil {
		return err
	}

	var request CreateTransferRequest
	if err := decodeJSON(w, r, &request); err != nil {
		return err
	}

	transfer, alreadyCreated, err := s.transferService.Create(r.Context(), idempotencyKey, request.toInput())
	if err != nil {
		return err
	}

	status := http.StatusCreated
	if alreadyCreated {
		status = http.StatusOK
	}
	w.Header().Set("Location", "/transfers/"+transfer.ID.String())
	writeJSON(w, status, toTransferResponse(transfer))
	return nil
}

func (s *Server) getTransfer(w http.ResponseWriter, r *http.Request) error {
	transferID, err := parseID(r, "transfer")
	if err != nil {
		return err
	}

	transfer, err := s.transferService.Get(r.Context(), transferID)
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, toTransferResponse(transfer))
	return nil
}

func (s *Server) listMovements(w http.ResponseWriter, r *http.Request) error {
	accountID, err := parseID(r, "account")
	if err != nil {
		return err
	}

	page, err := parsePageRequest(r)
	if err != nil {
		return err
	}

	movementPage, err := s.transferService.ListMovements(r.Context(), accountID, page)
	if err != nil {
		return err
	}

	writeJSON(w, http.StatusOK, toMovementPageResponse(movementPage))
	return nil
}
