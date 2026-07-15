package jsonserver

import (
	"context"
	"errors"

	"github.com/rafgod/challengeTNRafael/internal/domain"
)

type TransactionRepository struct {
	client *Client
}

func NewTransactionRepository(client *Client) *TransactionRepository {
	return &TransactionRepository{client: client}
}

func (r *TransactionRepository) Save(ctx context.Context, tx *domain.Transaction) error {
	return r.client.SaveTransaction(ctx, tx)
}

func (r *TransactionRepository) Delete(ctx context.Context, id string) error {
	return r.client.DeleteTransaction(ctx, id)
}

func (r *TransactionRepository) FindByID(ctx context.Context, id string) (*domain.Transaction, error) {
	tx, err := r.client.FindTransactionByID(ctx, id)
	if err != nil {
		if errors.Is(err, errNotFound) {
			return nil, domain.ErrTransactionNotFound
		}
		return nil, err
	}
	return tx, nil
}

func (r *TransactionRepository) FindAll(ctx context.Context) ([]*domain.Transaction, error) {
	return r.client.FindAllTransactions(ctx)
}

type ReceivableRepository struct {
	client *Client
}

func NewReceivableRepository(client *Client) *ReceivableRepository {
	return &ReceivableRepository{client: client}
}

func (r *ReceivableRepository) Save(ctx context.Context, rec *domain.Receivable) error {
	return r.client.SaveReceivable(ctx, rec)
}

func (r *ReceivableRepository) FindByID(ctx context.Context, id string) (*domain.Receivable, error) {
	rec, err := r.client.FindReceivableByID(ctx, id)
	if err != nil {
		if errors.Is(err, errNotFound) {
			return nil, domain.ErrReceivableNotFound
		}
		return nil, err
	}
	return rec, nil
}

func (r *ReceivableRepository) FindAll(ctx context.Context) ([]*domain.Receivable, error) {
	return r.client.FindAllReceivables(ctx)
}
