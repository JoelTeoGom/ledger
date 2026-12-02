package httpapi

import (
	"github.com/JoelTeoGom/ledger/transfer-service/internal/domain"
	"github.com/JoelTeoGom/ledger/transfer-service/internal/ports"
)

func (r CreateTransferRequest) toInput() ports.CreateTransferInput {
	return ports.CreateTransferInput{
		FromAccountID: r.FromAccountID,
		ToAccountID:   r.ToAccountID,
		Amount:        r.Amount,
		Currency:      r.Currency,
		Metadata: domain.TransferMetadata{
			Description: r.Metadata.Description,
			ExternalRef: r.Metadata.ExternalRef,
		},
	}
}

func toTransferResponse(transfer domain.Transfer) TransferResponse {
	return TransferResponse{
		ID:            transfer.ID.String(),
		FromAccountID: transfer.FromAccountID.String(),
		ToAccountID:   transfer.ToAccountID.String(),
		Amount:        transfer.Amount,
		Currency:      transfer.Currency,
		Metadata: TransferMetadataDTO{
			Description: transfer.Metadata.Description,
			ExternalRef: transfer.Metadata.ExternalRef,
		},
		Movements: toMovementResponses(transfer.Movements),
		CreatedAt: transfer.CreatedAt,
	}
}

func toMovementPageResponse(page ports.MovementPage) MovementPageResponse {
	return MovementPageResponse{Movements: toMovementResponses(page.Movements), NextCursor: page.NextCursor}
}

func toMovementResponses(movements []domain.Movement) []MovementResponse {
	responses := make([]MovementResponse, 0, len(movements))
	for _, movement := range movements {
		responses = append(responses, MovementResponse{
			TransferID: movement.TransferID.String(),
			AccountID:  movement.AccountID.String(),
			Amount:     movement.Amount,
			CreatedAt:  movement.CreatedAt,
		})
	}
	return responses
}
