package usecase

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/rafgod/challengeTNRafael/internal/application/ports/inbound"
	"github.com/rafgod/challengeTNRafael/internal/application/ports/outbound"
	"github.com/rafgod/challengeTNRafael/internal/domain"
)

type Clock func() time.Time

type TransactionService struct {
	ids          outbound.IDGenerator
	transactions outbound.TransactionRepository
	receivables  outbound.ReceivableRepository
	now          Clock
	writeMu      sync.Mutex // serializa persistencia tx+rx para evitar lost-updates en json-server
}

func NewTransactionService(
	ids outbound.IDGenerator,
	transactions outbound.TransactionRepository,
	receivables outbound.ReceivableRepository,
) *TransactionService {
	return &TransactionService{
		ids:          ids,
		transactions: transactions,
		receivables:  receivables,
		now:          time.Now,
	}
}

func (s *TransactionService) WithClock(clock Clock) *TransactionService {
	s.now = clock
	return s
}

func (s *TransactionService) Create(ctx context.Context, cmd inbound.CreateTransactionCommand) (*inbound.CreateTransactionResult, error) {
	if err := domain.ValidateTransactionInput(
		cmd.Value,
		cmd.Method,
		cmd.CardNumber,
		cmd.CardHolderName,
		cmd.CardExpirationDate,
		cmd.CardCvv,
	); err != nil {
		return nil, err
	}

	idTx, err := s.ids.NextID(ctx)
	if err != nil {
		return nil, err
	}

	tx, err := domain.NewTransaction(
		idTx,
		cmd.Value,
		cmd.Description,
		cmd.Method,
		cmd.CardNumber,
		cmd.CardHolderName,
		cmd.CardExpirationDate,
		cmd.CardCvv,
	)
	if err != nil {
		return nil, err
	}

	// Serializa escrituras tx+rx (+ compensación) para evitar lost-updates en json-server.
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	if err := s.transactions.Save(ctx, tx); err != nil {
		return nil, fmt.Errorf("%w: save transaction: %v", domain.ErrOrchestrationFailed, err)
	}

	idRx, err := s.ids.NextID(ctx)
	if err != nil {
		_ = s.transactions.Delete(ctx, tx.ID())
		return nil, err
	}

	receivable, err := domain.BuildReceivable(idRx, tx, s.now())
	if err != nil {
		_ = s.transactions.Delete(ctx, tx.ID())
		return nil, err
	}

	if err := s.receivables.Save(ctx, receivable); err != nil {
		_ = s.transactions.Delete(ctx, tx.ID())
		return nil, fmt.Errorf("%w: save receivable: %v", domain.ErrOrchestrationFailed, err)
	}

	return &inbound.CreateTransactionResult{
		Transaction: tx,
		Receivable:  receivable,
	}, nil
}

func (s *TransactionService) GetByID(ctx context.Context, id string) (*domain.Transaction, error) {
	tx, err := s.transactions.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrTransactionNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", domain.ErrPersistenceUnavailable, err)
	}
	return tx, nil
}

func (s *TransactionService) List(ctx context.Context) ([]*domain.Transaction, error) {
	list, err := s.transactions.FindAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrPersistenceUnavailable, err)
	}
	return list, nil
}

func (s *TransactionService) GetReceivableByID(ctx context.Context, id string) (*domain.Receivable, error) {
	rec, err := s.receivables.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrReceivableNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", domain.ErrPersistenceUnavailable, err)
	}
	return rec, nil
}

func (s *TransactionService) ListReceivables(ctx context.Context) ([]*domain.Receivable, error) {
	list, err := s.receivables.FindAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrPersistenceUnavailable, err)
	}
	return list, nil
}
