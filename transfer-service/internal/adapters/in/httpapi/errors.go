package httpapi

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/JoelTeoGom/ledger/transfer-service/internal/domain"
)

var errMissingIdempotencyKey = errors.New("Idempotency-Key header is required")

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	response := ErrorResponse{Error: "internal server error"}
	status := http.StatusInternalServerError

	var bodyTooLarge *http.MaxBytesError
	var rejection domain.Rejection
	switch {
	case errors.As(err, &bodyTooLarge):
		status, response.Error = http.StatusRequestEntityTooLarge, "request body is too large"
	case errors.As(err, &rejection):
		status, response.Error, response.Code = http.StatusUnprocessableEntity, rejection.Error(), string(rejection)
	case errors.Is(err, domain.ErrInvalidInput), errors.Is(err, errMissingIdempotencyKey):
		status, response.Error = http.StatusBadRequest, err.Error()
	case errors.Is(err, domain.ErrNotFound):
		status, response.Error = http.StatusNotFound, err.Error()
	default:
		slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	}

	writeJSON(w, status, response)
}
