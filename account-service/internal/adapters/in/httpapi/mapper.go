package httpapi

import (
	"github.com/JoelTeoGom/ledger/account-service/internal/domain"
	"github.com/JoelTeoGom/ledger/account-service/internal/ports"
)

func (r CreateAccountRequest) toInput() ports.CreateAccountInput {
	return ports.CreateAccountInput{
		Name:          r.Name,
		Currency:      r.Currency,
		AllowNegative: r.AllowNegative,
	}
}

func (r UpdateAccountRequest) toInput() ports.UpdateAccountInput {
	return ports.UpdateAccountInput{
		Name:          r.Name,
		AllowNegative: r.AllowNegative,
	}
}

func toAccountResponse(account domain.Account) AccountResponse {
	return AccountResponse{
		ID:            account.ID.String(),
		Name:          account.Name,
		Currency:      account.Currency,
		Balance:       account.Balance,
		AllowNegative: account.AllowNegative,
		Status:        string(account.Status),
		CreatedAt:     account.CreatedAt,
		UpdatedAt:     account.UpdatedAt,
	}
}

func toAccountPageResponse(page ports.AccountPage) AccountPageResponse {
	accounts := make([]AccountResponse, 0, len(page.Accounts))
	for _, account := range page.Accounts {
		accounts = append(accounts, toAccountResponse(account))
	}
	return AccountPageResponse{Accounts: accounts, NextCursor: page.NextCursor}
}
