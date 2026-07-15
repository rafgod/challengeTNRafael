package inbound

import (
	"context"

	"github.com/rafgod/challengeTNRafael/internal/domain"
)

type CreateTransactionCommand struct {
	Value              string
	Description        string
	Method             string
	CardNumber         string
	CardHolderName     string
	CardExpirationDate string
	CardCvv            string
}

type CreateTransactionResult struct {
	Transaction *domain.Transaction
	Receivable  *domain.Receivable
}

type TransactionUseCase interface {
	Create(ctx context.Context, cmd CreateTransactionCommand) (*CreateTransactionResult, error)
	GetByID(ctx context.Context, id string) (*domain.Transaction, error)
	List(ctx context.Context) ([]*domain.Transaction, error)
	GetReceivableByID(ctx context.Context, id string) (*domain.Receivable, error)
	ListReceivables(ctx context.Context) ([]*domain.Receivable, error)
}
