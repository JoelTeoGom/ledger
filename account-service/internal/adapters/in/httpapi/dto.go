package httpapi

import "time"

// CreateAccountRequest has no balance: unknown fields are rejected, so a client cannot set one.
type CreateAccountRequest struct {
	Name          string `json:"name"`
	Currency      string `json:"currency"`
	AllowNegative bool   `json:"allow_negative"`
}

type UpdateAccountRequest struct {
	Name          *string `json:"name"`
	AllowNegative *bool   `json:"allow_negative"`
}

type AccountResponse struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Currency      string    `json:"currency"`
	Balance       int64     `json:"balance"`
	AllowNegative bool      `json:"allow_negative"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type AccountPageResponse struct {
	Accounts   []AccountResponse `json:"accounts"`
	NextCursor string            `json:"next_cursor,omitempty"`
}

type HealthResponse struct {
	Status  string `json:"status"`
	Service string `json:"service"`
	Version string `json:"version"`
}

type ErrorResponse struct {
	Error string `json:"error"`
}
