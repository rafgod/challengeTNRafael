package outbound

import (
	"context"

	"github.com/rafgod/challengeTNRafael/internal/domain"
)

type TransactionRepository interface {
	Save(ctx context.Context, tx *domain.Transaction) error
	Delete(ctx context.Context, id string) error
	FindByID(ctx context.Context, id string) (*domain.Transaction, error)
	FindAll(ctx context.Context) ([]*domain.Transaction, error)
}

type ReceivableRepository interface {
	Save(ctx context.Context, r *domain.Receivable) error
	FindByID(ctx context.Context, id string) (*domain.Receivable, error)
	FindAll(ctx context.Context) ([]*domain.Receivable, error)
}
