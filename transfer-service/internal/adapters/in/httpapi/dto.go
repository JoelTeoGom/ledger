package httpapi

import (
	"time"

	"github.com/google/uuid"
)

type TransferMetadataDTO struct {
	Description string `json:"description,omitempty"`
	ExternalRef string `json:"external_ref,omitempty"`
}

type CreateTransferRequest struct {
	FromAccountID uuid.UUID           `json:"from_account_id"`
	ToAccountID   uuid.UUID           `json:"to_account_id"`
	Amount        int64               `json:"amount"`
	Currency      string              `json:"currency"`
	Metadata      TransferMetadataDTO `json:"metadata"`
}

type MovementResponse struct {
	TransferID string    `json:"transfer_id"`
	AccountID  string    `json:"account_id"`
	Amount     int64     `json:"amount"`
	CreatedAt  time.Time `json:"created_at"`
}

type TransferResponse struct {
	ID            string              `json:"id"`
	FromAccountID string              `json:"from_account_id"`
	ToAccountID   string              `json:"to_account_id"`
	Amount        int64               `json:"amount"`
	Currency      string              `json:"currency"`
	Metadata      TransferMetadataDTO `json:"metadata"`
	Movements     []MovementResponse  `json:"movements"`
	CreatedAt     time.Time           `json:"created_at"`
}

type MovementPageResponse struct {
	Movements  []MovementResponse `json:"movements"`
	NextCursor string             `json:"next_cursor,omitempty"`
}

type HealthResponse struct {
	Status  string `json:"status"`
	Service string `json:"service"`
	Version string `json:"version"`
}

// Code is set on rejections, so callers can branch on it instead of on the message.
type ErrorResponse struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
}
