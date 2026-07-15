package httpadapter_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	httpadapter "github.com/rafgod/challengeTNRafael/internal/adapters/http"
	"github.com/rafgod/challengeTNRafael/internal/application/ports/inbound"
	"github.com/rafgod/challengeTNRafael/internal/application/usecase"
	"github.com/rafgod/challengeTNRafael/internal/di"
	"github.com/rafgod/challengeTNRafael/internal/domain"
)

func TestHealth(t *testing.T) {
	t.Parallel()

	container := di.New()
	server := httptest.NewServer(container.Handler.Routes())
	t.Cleanup(server.Close)

	resp, err := http.Get(server.URL + "/health")
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var body map[string]string
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "ok", body["status"])
}

type memIDGen struct {
	mu sync.Mutex
	n  int64
}

func (g *memIDGen) NextID(context.Context) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.n++
	return strconv.FormatInt(g.n, 10), nil
}

func (g *memIDGen) NextIDWithLock(ctx context.Context) (string, error) {
	return g.NextID(ctx)
}

type memTxRepo struct {
	mu       sync.Mutex
	data     map[string]*domain.Transaction
	failAll  bool
	failByID bool
}

func newMemTxRepo() *memTxRepo {
	return &memTxRepo{data: map[string]*domain.Transaction{}}
}

func (r *memTxRepo) Save(_ context.Context, tx *domain.Transaction) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data[tx.ID()] = tx
	return nil
}

func (r *memTxRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.data, id)
	return nil
}

func (r *memTxRepo) FindByID(_ context.Context, id string) (*domain.Transaction, error) {
	if r.failByID {
		return nil, assert.AnError
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	tx, ok := r.data[id]
	if !ok {
		return nil, domain.ErrTransactionNotFound
	}
	return tx, nil
}

func (r *memTxRepo) FindAll(context.Context) ([]*domain.Transaction, error) {
	if r.failAll {
		return nil, assert.AnError
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*domain.Transaction, 0, len(r.data))
	for _, tx := range r.data {
		out = append(out, tx)
	}
	return out, nil
}

type memRxRepo struct {
	mu       sync.Mutex
	data     map[string]*domain.Receivable
	failSave bool
}

func newMemRxRepo() *memRxRepo {
	return &memRxRepo{data: map[string]*domain.Receivable{}}
}

func (r *memRxRepo) Save(_ context.Context, rec *domain.Receivable) error {
	if r.failSave {
		return assert.AnError
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data[rec.ID()] = rec
	return nil
}

func (r *memRxRepo) FindByID(_ context.Context, id string) (*domain.Receivable, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.data[id]
	if !ok {
		return nil, domain.ErrReceivableNotFound
	}
	return rec, nil
}

func (r *memRxRepo) FindAll(context.Context) ([]*domain.Receivable, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*domain.Receivable, 0, len(r.data))
	for _, rec := range r.data {
		out = append(out, rec)
	}
	return out, nil
}

func newTxHandler(t *testing.T, txRepo *memTxRepo, rxRepo *memRxRepo) http.Handler {
	t.Helper()
	svc := usecase.NewTransactionService(&memIDGen{}, txRepo, rxRepo).WithClock(func() time.Time {
		return time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	})
	h := httpadapter.NewHandler(svc, nil, nil)
	return h.Routes()
}

func TestCreateTransactionAPI(t *testing.T) {
	t.Parallel()

	t.Run("debit_card fee 2% paid", func(t *testing.T) {
		txRepo := newMemTxRepo()
		rxRepo := newMemRxRepo()
		server := httptest.NewServer(newTxHandler(t, txRepo, rxRepo))
		t.Cleanup(server.Close)

		payload := `{"value":"100.00","description":"Remera","method":"debit_card","cardNumber":"4111111111111111","cardHolderName":"Store","cardExpirationDate":"04/28","cardCvv":"222"}`
		resp, err := http.Post(server.URL+"/transactions", "application/json", bytes.NewBufferString(payload))
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusCreated, resp.StatusCode)

		var body map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		tx := body["transaction"].(map[string]any)
		rx := body["receivable"].(map[string]any)
		assert.Equal(t, "1111", tx["cardNumber"])
		assert.Equal(t, "paid", rx["status"])
		assert.Equal(t, "2.00", rx["discount"])
		assert.Equal(t, "98.00", rx["total"])
		assert.Len(t, txRepo.data, 1)
		assert.Len(t, rxRepo.data, 1)
	})

	t.Run("credit_card fee 4% any value", func(t *testing.T) {
		txRepo := newMemTxRepo()
		rxRepo := newMemRxRepo()
		server := httptest.NewServer(newTxHandler(t, txRepo, rxRepo))
		t.Cleanup(server.Close)

		payload := `{"value":"250.00","description":"Remera","method":"credit_card","cardNumber":"4111111111119999","cardHolderName":"Store","cardExpirationDate":"04/28","cardCvv":"222"}`
		resp, err := http.Post(server.URL+"/transactions", "application/json", bytes.NewBufferString(payload))
		require.NoError(t, err)
		defer resp.Body.Close()
		require.Equal(t, http.StatusCreated, resp.StatusCode)

		var body map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		rx := body["receivable"].(map[string]any)
		assert.Equal(t, "waiting_funds", rx["status"])
		assert.Equal(t, "10.00", rx["discount"])
		assert.Equal(t, "240.00", rx["total"])
	})

	t.Run("invalid method 400 no side effects", func(t *testing.T) {
		txRepo := newMemTxRepo()
		rxRepo := newMemRxRepo()
		server := httptest.NewServer(newTxHandler(t, txRepo, rxRepo))
		t.Cleanup(server.Close)

		payload := `{"value":"0","description":"x","method":"cash","cardNumber":"4111","cardHolderName":"Store","cardExpirationDate":"04/28","cardCvv":"222"}`
		resp, err := http.Post(server.URL+"/transactions", "application/json", bytes.NewBufferString(payload))
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		assert.Empty(t, txRepo.data)
		assert.Empty(t, rxRepo.data)
	})

	t.Run("compensate when receivable fails", func(t *testing.T) {
		txRepo := newMemTxRepo()
		rxRepo := newMemRxRepo()
		rxRepo.failSave = true
		server := httptest.NewServer(newTxHandler(t, txRepo, rxRepo))
		t.Cleanup(server.Close)

		payload := `{"value":"100.00","description":"Remera","method":"debit_card","cardNumber":"4111111111111111","cardHolderName":"Store","cardExpirationDate":"04/28","cardCvv":"222"}`
		resp, err := http.Post(server.URL+"/transactions", "application/json", bytes.NewBufferString(payload))
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
		assert.Empty(t, txRepo.data)
		assert.Empty(t, rxRepo.data)
	})
}

func TestQueryTransactionsAPI(t *testing.T) {
	t.Parallel()

	t.Run("list and get transaction", func(t *testing.T) {
		txRepo := newMemTxRepo()
		rxRepo := newMemRxRepo()
		server := httptest.NewServer(newTxHandler(t, txRepo, rxRepo))
		t.Cleanup(server.Close)

		payload := `{"value":"100.00","description":"Remera","method":"debit_card","cardNumber":"4111111111111111","cardHolderName":"Store","cardExpirationDate":"04/28","cardCvv":"222"}`
		createResp, err := http.Post(server.URL+"/transactions", "application/json", bytes.NewBufferString(payload))
		require.NoError(t, err)
		defer createResp.Body.Close()
		require.Equal(t, http.StatusCreated, createResp.StatusCode)

		var created map[string]any
		require.NoError(t, json.NewDecoder(createResp.Body).Decode(&created))
		txID := created["transaction"].(map[string]any)["id"].(string)
		rxID := created["receivable"].(map[string]any)["id"].(string)

		listResp, err := http.Get(server.URL + "/transactions")
		require.NoError(t, err)
		defer listResp.Body.Close()
		assert.Equal(t, http.StatusOK, listResp.StatusCode)
		var list []map[string]any
		require.NoError(t, json.NewDecoder(listResp.Body).Decode(&list))
		require.Len(t, list, 1)
		assert.Equal(t, "Remera", list[0]["description"])
		assert.Equal(t, "1111", list[0]["cardNumber"])

		getResp, err := http.Get(server.URL + "/transactions/" + txID)
		require.NoError(t, err)
		defer getResp.Body.Close()
		assert.Equal(t, http.StatusOK, getResp.StatusCode)

		rxListResp, err := http.Get(server.URL + "/receivables")
		require.NoError(t, err)
		defer rxListResp.Body.Close()
		assert.Equal(t, http.StatusOK, rxListResp.StatusCode)

		rxGetResp, err := http.Get(server.URL + "/receivables/" + rxID)
		require.NoError(t, err)
		defer rxGetResp.Body.Close()
		assert.Equal(t, http.StatusOK, rxGetResp.StatusCode)
	})

	t.Run("404 when missing", func(t *testing.T) {
		server := httptest.NewServer(newTxHandler(t, newMemTxRepo(), newMemRxRepo()))
		t.Cleanup(server.Close)

		resp, err := http.Get(server.URL + "/transactions/missing")
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)

		var body map[string]string
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		assert.Equal(t, "transaction not found", body["error"])
	})

	t.Run("502 when persistence unavailable", func(t *testing.T) {
		txRepo := newMemTxRepo()
		txRepo.failAll = true
		server := httptest.NewServer(newTxHandler(t, txRepo, newMemRxRepo()))
		t.Cleanup(server.Close)

		resp, err := http.Get(server.URL + "/transactions")
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusBadGateway, resp.StatusCode)

		var body map[string]string
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
		assert.Equal(t, "persistence unavailable", body["error"])
	})
}

// silence unused import if NewHandler needs TransactionUseCase interface check
var _ inbound.TransactionUseCase = (*usecase.TransactionService)(nil)
