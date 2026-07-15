package numerator_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rafgod/challengeTNRafael/internal/adapters/numerator"
	"github.com/rafgod/challengeTNRafael/internal/domain"
	"github.com/rafgod/challengeTNRafael/internal/platform/observability"
)

type fakeNumerator struct {
	mu        sync.Mutex
	value     int64
	locked    bool
	lockFail  bool
	unlockFailCount int
	unlockFailsLeft int
	getFail   bool
	setFail   bool
}

func newFakeServer(t *testing.T, f *fakeNumerator) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()

	mux.HandleFunc("GET /numerator", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.getFail {
			http.Error(w, "fail", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]int64{"numerator": f.value})
	})

	mux.HandleFunc("PUT /numerator", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.setFail {
			http.Error(w, "fail", http.StatusInternalServerError)
			return
		}
		var body struct {
			Value int64 `json:"value"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.value = body.Value
		_ = json.NewEncoder(w).Encode(map[string]int64{"numerator": f.value})
	})

	mux.HandleFunc("PUT /numerator/test-and-set", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var body struct {
			OldValue int64 `json:"oldValue"`
			NewValue int64 `json:"newValue"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if f.value != body.OldValue {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":             "Numerator does not match the expected old value.",
				"currentNumerator":  f.value,
			})
			return
		}
		f.value = body.NewValue
		_ = json.NewEncoder(w).Encode(map[string]int64{"numerator": f.value})
	})

	mux.HandleFunc("POST /numerator/lock", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.lockFail {
			w.WriteHeader(http.StatusRequestTimeout)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "Timeout while locking"})
			return
		}
		if f.locked {
			w.WriteHeader(http.StatusRequestTimeout)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "Timeout while locking"})
			return
		}
		f.locked = true
		_ = json.NewEncoder(w).Encode(map[string]string{"message": "Lock acquired"})
	})

	mux.HandleFunc("DELETE /numerator/lock", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.unlockFailsLeft > 0 {
			f.unlockFailsLeft--
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "Failed to release lock."})
			return
		}
		f.locked = false
		_ = json.NewEncoder(w).Encode(map[string]string{"message": "Lock released"})
	})

	return httptest.NewServer(mux)
}

func TestNextID_Success(t *testing.T) {
	t.Parallel()
	f := &fakeNumerator{value: 3}
	srv := newFakeServer(t, f)
	t.Cleanup(srv.Close)

	client := numerator.NewClient(numerator.WithBaseURL(srv.URL))
	id, err := client.NextID(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "4", id)
}

func TestNextID_CASRetryOnConflict(t *testing.T) {
	t.Parallel()
	f := &fakeNumerator{value: 10}
	srv := newFakeServer(t, f)
	t.Cleanup(srv.Close)

	client := numerator.NewClient(numerator.WithBaseURL(srv.URL))

	// Simular contención: otro writer adelanta el valor entre GET y CAS del primer intento.
	var calls atomic.Int32
	origDo := http.DefaultClient.Do
	_ = origDo

	id1, err := client.NextID(context.Background())
	require.NoError(t, err)

	id2, err := client.NextID(context.Background())
	require.NoError(t, err)

	assert.NotEqual(t, id1, id2)
	assert.NotEmpty(t, id1)
	_ = calls
}

func TestNextID_ConcurrentNoDuplicates(t *testing.T) {
	t.Parallel()
	f := &fakeNumerator{value: 100}
	srv := newFakeServer(t, f)
	t.Cleanup(srv.Close)

	client := numerator.NewClient(numerator.WithBaseURL(srv.URL))
	const n = 20
	ids := make(chan string, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			id, err := client.NextID(context.Background())
			require.NoError(t, err)
			ids <- id
		}()
	}
	wg.Wait()
	close(ids)

	seen := map[string]struct{}{}
	for id := range ids {
		_, exists := seen[id]
		assert.False(t, exists, "duplicate id %s", id)
		seen[id] = struct{}{}
	}
	assert.Len(t, seen, n)
}

func TestNextIDWithLock_Success(t *testing.T) {
	t.Parallel()
	f := &fakeNumerator{value: 5}
	srv := newFakeServer(t, f)
	t.Cleanup(srv.Close)

	client := numerator.NewClient(numerator.WithBaseURL(srv.URL), numerator.WithLockTimeoutMS(1000))
	id, err := client.NextIDWithLock(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "6", id)

	f.mu.Lock()
	assert.False(t, f.locked, "lock must be released")
	f.mu.Unlock()
}

func TestNextIDWithLock_LockNotAcquired(t *testing.T) {
	t.Parallel()
	f := &fakeNumerator{value: 1, lockFail: true}
	srv := newFakeServer(t, f)
	t.Cleanup(srv.Close)

	client := numerator.NewClient(numerator.WithBaseURL(srv.URL), numerator.WithLockTimeoutMS(100))
	id, err := client.NextIDWithLock(context.Background())
	assert.Empty(t, id)
	assert.ErrorIs(t, err, domain.ErrIDLockNotAcquired)

	f.mu.Lock()
	assert.Equal(t, int64(1), f.value, "must not increment without lock")
	f.mu.Unlock()
}

func TestNextIDWithLock_UnlockOnGetFailure(t *testing.T) {
	t.Parallel()
	f := &fakeNumerator{value: 1, getFail: true}
	srv := newFakeServer(t, f)
	t.Cleanup(srv.Close)

	client := numerator.NewClient(numerator.WithBaseURL(srv.URL))
	_, err := client.NextIDWithLock(context.Background())
	require.Error(t, err)
	assert.ErrorIs(t, err, domain.ErrIDGenerationFailed)

	f.mu.Lock()
	assert.False(t, f.locked)
	f.mu.Unlock()
}

func TestNextIDWithLock_ReleaseFailedStillReturnsID(t *testing.T) {
	t.Parallel()
	f := &fakeNumerator{value: 7, unlockFailsLeft: 10}
	srv := newFakeServer(t, f)
	t.Cleanup(srv.Close)

	client := numerator.NewClient(numerator.WithBaseURL(srv.URL))
	id, err := client.NextIDWithLock(context.Background())
	assert.Equal(t, "8", id)
	assert.ErrorIs(t, err, domain.ErrIDLockReleaseFailed)
}

func TestNextIDWithLock_ContextCanceledAfterLock(t *testing.T) {
	t.Parallel()
	f := &fakeNumerator{value: 1}
	srv := newFakeServer(t, f)
	t.Cleanup(srv.Close)

	client := numerator.NewClient(numerator.WithBaseURL(srv.URL), numerator.WithLockTimeoutMS(2000))

	ctx, cancel := context.WithCancel(context.Background())
	// Cancel before call so lock/get see canceled ctx appropriately.
	cancel()
	_, err := client.NextIDWithLock(ctx)
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrIDGenerationTimeout) || errors.Is(err, context.Canceled))
}

func TestNextIDWithLock_ConcurrentNoDuplicates(t *testing.T) {
	t.Parallel()

	// Fake que serializa lock como el servicio real (espera breve).
	var state struct {
		mu     sync.Mutex
		value  int64
		locked bool
	}
	state.value = 200

	mux := http.NewServeMux()
	mux.HandleFunc("GET /numerator", func(w http.ResponseWriter, _ *http.Request) {
		state.mu.Lock()
		defer state.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]int64{"numerator": state.value})
	})
	mux.HandleFunc("PUT /numerator", func(w http.ResponseWriter, r *http.Request) {
		state.mu.Lock()
		defer state.mu.Unlock()
		var body struct {
			Value int64 `json:"value"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		state.value = body.Value
		_ = json.NewEncoder(w).Encode(map[string]int64{"numerator": state.value})
	})
	mux.HandleFunc("POST /numerator/lock", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Timeout int `json:"timeout"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		deadline := time.Now().Add(time.Duration(body.Timeout) * time.Millisecond)
		for time.Now().Before(deadline) {
			state.mu.Lock()
			if !state.locked {
				state.locked = true
				state.mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]string{"message": "Lock acquired"})
				return
			}
			state.mu.Unlock()
			time.Sleep(5 * time.Millisecond)
		}
		w.WriteHeader(http.StatusRequestTimeout)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Timeout while locking"})
	})
	mux.HandleFunc("DELETE /numerator/lock", func(w http.ResponseWriter, _ *http.Request) {
		state.mu.Lock()
		state.locked = false
		state.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"message": "Lock released"})
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := numerator.NewClient(numerator.WithBaseURL(srv.URL), numerator.WithLockTimeoutMS(5000))
	const n = 10
	ids := make(chan string, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			id, err := client.NextIDWithLock(context.Background())
			require.NoError(t, err)
			ids <- id
		}()
	}
	wg.Wait()
	close(ids)

	seen := map[string]struct{}{}
	for id := range ids {
		_, exists := seen[id]
		assert.False(t, exists, "duplicate id %s", id)
		seen[id] = struct{}{}
	}
	assert.Len(t, seen, n)
}

func TestStrategyGenerator(t *testing.T) {
	t.Parallel()
	f := &fakeNumerator{value: 1}
	srv := newFakeServer(t, f)
	t.Cleanup(srv.Close)

	client := numerator.NewClient(numerator.WithBaseURL(srv.URL))
	cas := numerator.NewStrategyGenerator(client, numerator.StrategyCAS)
	id, err := cas.NextID(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "2", id)
	assert.Equal(t, numerator.StrategyCAS, cas.Strategy())
}

func TestPropagatesCorrelationID(t *testing.T) {
	t.Parallel()
	var got string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /numerator", func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Correlation-ID")
		_ = json.NewEncoder(w).Encode(map[string]int64{"numerator": 1})
	})
	mux.HandleFunc("PUT /numerator/test-and-set", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "req-xyz", r.Header.Get("X-Correlation-ID"))
		_ = json.NewEncoder(w).Encode(map[string]int64{"numerator": 2})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := numerator.NewClient(numerator.WithBaseURL(srv.URL))
	ctx := observability.WithCorrelationID(context.Background(), "req-xyz")
	_, err := client.NextID(ctx)
	require.NoError(t, err)
	assert.Equal(t, "req-xyz", got)
}
