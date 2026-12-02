package domain

import (
	"time"

	"github.com/google/uuid"
)

// Movement is one side of a transfer: negative on the source account, positive on the destination.
// The two movements of a transfer always add up to zero.
type Movement struct {
	TransferID uuid.UUID
	AccountID  uuid.UUID
	Amount     int64
	CreatedAt  time.Time
}
