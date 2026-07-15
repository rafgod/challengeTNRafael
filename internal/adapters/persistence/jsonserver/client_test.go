package jsonserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rafgod/challengeTNRafael/internal/adapters/persistence/jsonserver"
	"github.com/rafgod/challengeTNRafael/internal/domain"
)

func TestSaveReceivablePersistsAndIsReadable(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	receivables := map[string]map[string]any{}
	transactions := map[string]map[string]any{}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /transactions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		id := body["id"].(string)
		mu.Lock()
		transactions[id] = body
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(body)
	})
	mux.HandleFunc("GET /transactions/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		body, ok := transactions[r.PathValue("id")]
		mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	})
	mux.HandleFunc("POST /receivables", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		id := body["id"].(string)
		mu.Lock()
		receivables[id] = body
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(body)
	})
	mux.HandleFunc("GET /receivables/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		body, ok := receivables[r.PathValue("id")]
		mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	})
	mux.HandleFunc("GET /receivables", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		list := make([]map[string]any, 0, len(receivables))
		for _, v := range receivables {
			list = append(list, v)
		}
		_ = json.NewEncoder(w).Encode(list)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := jsonserver.NewClient(srv.URL, srv.Client())
	tx := domain.RestoreTransaction("1", "100.00", "x", "debit_card", "1111", "A", "04/28", "123")
	require.NoError(t, client.SaveTransaction(context.Background(), tx))

	rx := domain.RestoreReceivable("2", "1", "paid", "2026-07-15T12:00:00Z", "100.00", "2.00", "98.00")
	require.NoError(t, client.SaveReceivable(context.Background(), rx))

	got, err := client.FindReceivableByID(context.Background(), "2")
	require.NoError(t, err)
	assert.Equal(t, "2", got.ID())
	assert.Equal(t, "1", got.TransactionID())

	list, err := client.FindAllReceivables(context.Background())
	require.NoError(t, err)
	assert.Len(t, list, 1)
}

func TestSaveReceivableFailsIfNotReadableAfterPost(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("POST /receivables", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(body)
	})
	mux.HandleFunc("GET /receivables/{id}", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := jsonserver.NewClient(srv.URL, srv.Client())
	rx := domain.RestoreReceivable("9", "1", "paid", "2026-07-15T12:00:00Z", "100.00", "2.00", "98.00")
	err := client.SaveReceivable(context.Background(), rx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not persisted")
}
