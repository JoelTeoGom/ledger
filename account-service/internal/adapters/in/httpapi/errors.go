package httpapi

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/JoelTeoGom/ledger/account-service/internal/domain"
)

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	status, message := http.StatusInternalServerError, "internal server error"

	var bodyTooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &bodyTooLarge):
		status, message = http.StatusRequestEntityTooLarge, "request body is too large"
	case errors.Is(err, domain.ErrInvalidInput):
		status, message = http.StatusBadRequest, err.Error()
	case errors.Is(err, domain.ErrNotFound):
		status, message = http.StatusNotFound, err.Error()
	case errors.Is(err, domain.ErrAccountClosed),
		errors.Is(err, domain.ErrNonZeroBalance),
		errors.Is(err, domain.ErrNegativeBalance):
		status, message = http.StatusConflict, err.Error()
	default:
		slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	}

	writeJSON(w, status, ErrorResponse{Error: message})
}
