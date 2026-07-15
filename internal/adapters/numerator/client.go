package numerator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/rafgod/challengeTNRafael/internal/domain"
	"github.com/rafgod/challengeTNRafael/internal/platform/observability"
)

const (
	defaultBaseURL     = "http://localhost:3000"
	defaultLockTimeout = 10_000
	maxCASRetries      = 64
	maxUnlockRetries   = 3
	correlationHeader  = "X-Correlation-ID"

	methodNextID         = "Numerator.NextID"
	methodNextIDWithLock = "Numerator.NextIDWithLock"
)

// Client habla con el Numerator Service (CAS + Lock).
type Client struct {
	baseURL     string
	httpClient  *http.Client
	lockTimeout int
	logger      *observability.Logger
	metrics     *observability.Metrics
}

type Option func(*Client)

func WithBaseURL(url string) Option {
	return func(c *Client) {
		if url != "" {
			c.baseURL = url
		}
	}
}

func WithHTTPClient(h *http.Client) Option {
	return func(c *Client) {
		if h != nil {
			c.httpClient = h
		}
	}
}

func WithLockTimeoutMS(ms int) Option {
	return func(c *Client) {
		if ms > 0 {
			c.lockTimeout = ms
		}
	}
}

func WithLogger(l *observability.Logger) Option {
	return func(c *Client) {
		if l != nil {
			c.logger = l
		}
	}
}

func WithMetrics(m *observability.Metrics) Option {
	return func(c *Client) {
		if m != nil {
			c.metrics = m
		}
	}
}

func NewClient(opts ...Option) *Client {
	c := &Client{
		baseURL:     defaultBaseURL,
		httpClient:  &http.Client{Timeout: 15 * time.Second},
		lockTimeout: defaultLockTimeout,
		logger:      observability.NewLogger("orchestration-api", envOrDev()),
		metrics:     observability.NewMetrics("orchestration-api"),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func envOrDev() string {
	return "dev"
}

// NextID — estrategia CAS (test-and-set) con reintentos.
func (c *Client) NextID(ctx context.Context) (id string, err error) {
	start := time.Now()
	defer func() {
		c.finish(ctx, methodNextID, start, id, err)
	}()

	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("%w: %v", domain.ErrIDGenerationTimeout, err)
	}

	current, err := c.getNumerator(ctx)
	if err != nil {
		return "", mapTransportErr(err)
	}

	for attempt := 0; attempt < maxCASRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", fmt.Errorf("%w: %v", domain.ErrIDGenerationTimeout, err)
		}

		newValue := current + 1
		assigned, casErr := c.testAndSet(ctx, current, newValue)
		if casErr == nil {
			return strconv.FormatInt(assigned, 10), nil
		}

		var conflict *casConflictError
		if errors.As(casErr, &conflict) {
			if conflict.current == 0 || conflict.current <= current {
				refreshed, getErr := c.getNumerator(ctx)
				if getErr != nil {
					return "", mapTransportErr(getErr)
				}
				current = refreshed
			} else {
				current = conflict.current
			}
			time.Sleep(time.Duration(attempt+1) * time.Millisecond)
			continue
		}
		return "", mapTransportErr(casErr)
	}

	return "", domain.ErrIDGenerationFailed
}

// NextIDWithLock — exclusividad remota (lock → get → put → unlock).
func (c *Client) NextIDWithLock(ctx context.Context) (id string, err error) {
	start := time.Now()
	defer func() {
		c.finish(ctx, methodNextIDWithLock, start, id, err)
	}()

	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("%w: %v", domain.ErrIDGenerationTimeout, err)
	}

	if err := c.lock(ctx); err != nil {
		return "", err
	}

	defer func() {
		unlockErr := c.unlockWithRetry(context.WithoutCancel(ctx))
		if unlockErr == nil {
			return
		}
		if id != "" {
			err = fmt.Errorf("%w: %v", domain.ErrIDLockReleaseFailed, unlockErr)
			return
		}
		if err == nil {
			err = fmt.Errorf("%w: %v", domain.ErrIDLockReleaseFailed, unlockErr)
		}
	}()

	current, getErr := c.getNumerator(ctx)
	if getErr != nil {
		return "", mapTransportErr(getErr)
	}

	newValue := current + 1
	if setErr := c.setNumerator(ctx, newValue); setErr != nil {
		return "", mapTransportErr(setErr)
	}

	id = strconv.FormatInt(newValue, 10)
	return id, nil
}

func (c *Client) finish(ctx context.Context, method string, start time.Time, id string, err error) {
	duration := int(time.Since(start).Milliseconds())
	c.metrics.ObserveLatency(method, duration)
	if err != nil {
		c.metrics.IncError(method)
		status := "fail"
		c.logger.ErrorFinish(ctx, method, duration, status, err, err.Error())
		return
	}
	c.logger.InfoFinish(ctx, method, duration, "success")
	_ = id
}

type numeratorBody struct {
	Numerator int64 `json:"numerator"`
}

type casConflictError struct {
	current int64
}

func (e *casConflictError) Error() string {
	return fmt.Sprintf("cas conflict, current=%d", e.current)
}

type testAndSetRequest struct {
	OldValue int64 `json:"oldValue"`
	NewValue int64 `json:"newValue"`
}

type setRequest struct {
	Value int64 `json:"value"`
}

type lockRequest struct {
	Timeout int `json:"timeout"`
}

type errorBody struct {
	Error             string `json:"error"`
	CurrentNumerator  int64  `json:"currentNumerator"`
}

func (c *Client) getNumerator(ctx context.Context) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/numerator", nil)
	if err != nil {
		return 0, err
	}
	c.propagateCorrelation(ctx, req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("get numerator: status %d", resp.StatusCode)
	}

	var body numeratorBody
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return 0, err
	}
	return body.Numerator, nil
}

func (c *Client) testAndSet(ctx context.Context, oldValue, newValue int64) (int64, error) {
	payload, _ := json.Marshal(testAndSetRequest{OldValue: oldValue, NewValue: newValue})
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.baseURL+"/numerator/test-and-set", bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	c.propagateCorrelation(ctx, req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusOK {
		var body numeratorBody
		if err := json.Unmarshal(raw, &body); err != nil {
			return 0, err
		}
		return body.Numerator, nil
	}

	if resp.StatusCode == http.StatusBadRequest {
		var eb errorBody
		_ = json.Unmarshal(raw, &eb)
		return 0, &casConflictError{current: eb.CurrentNumerator}
	}

	return 0, fmt.Errorf("test-and-set: status %d: %s", resp.StatusCode, string(raw))
}

func (c *Client) setNumerator(ctx context.Context, value int64) error {
	payload, _ := json.Marshal(setRequest{Value: value})
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.baseURL+"/numerator", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c.propagateCorrelation(ctx, req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("set numerator: status %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

func (c *Client) lock(ctx context.Context) error {
	payload, _ := json.Marshal(lockRequest{Timeout: c.lockTimeout})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/numerator/lock", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c.propagateCorrelation(ctx, req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return mapTransportErr(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		return nil
	}
	// API real responde 408; README menciona 400 — aceptar ambos.
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusRequestTimeout {
		return domain.ErrIDLockNotAcquired
	}
	b, _ := io.ReadAll(resp.Body)
	return fmt.Errorf("%w: lock status %d: %s", domain.ErrIDGenerationFailed, resp.StatusCode, string(b))
}

func (c *Client) unlockWithRetry(ctx context.Context) error {
	var lastErr error
	for i := 0; i < maxUnlockRetries; i++ {
		lastErr = c.unlock(ctx)
		if lastErr == nil {
			return nil
		}
		time.Sleep(time.Duration(i+1) * 10 * time.Millisecond)
	}
	return lastErr
}

func (c *Client) unlock(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.baseURL+"/numerator/lock", nil)
	if err != nil {
		return err
	}
	c.propagateCorrelation(ctx, req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("unlock status %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

func (c *Client) propagateCorrelation(ctx context.Context, req *http.Request) {
	if id := observability.CorrelationID(ctx); id != "" {
		req.Header.Set(correlationHeader, id)
	}
}

func mapTransportErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %v", domain.ErrIDGenerationTimeout, err)
	}
	return fmt.Errorf("%w: %v", domain.ErrIDGenerationFailed, err)
}
