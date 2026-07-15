package observability

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"sync"
	"time"
)

type ctxKey int

const correlationKey ctxKey = 1

func WithCorrelationID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, correlationKey, id)
}

func CorrelationID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(correlationKey).(string); ok {
		return v
	}
	return ""
}

type Logger struct {
	out     io.Writer
	service string
	env     string
	mu      sync.Mutex
}

func NewLogger(service, env string) *Logger {
	if env == "" {
		env = "dev"
	}
	if service == "" {
		service = "orchestration-api"
	}
	return &Logger{out: os.Stdout, service: service, env: env}
}

type logFields struct {
	Timestamp     string `json:"timestamp"`
	Level         string `json:"level"`
	Service       string `json:"service"`
	Environment   string `json:"environment"`
	Method        string `json:"method"`
	CorrelationID string `json:"correlation_id"`
	DurationMS    *int   `json:"duration_ms,omitempty"`
	Status        string `json:"status,omitempty"`
	ErrorMessage  string `json:"error_message,omitempty"`
	ErrorStack    string `json:"error_stack,omitempty"`
	ErrorType     string `json:"error_type,omitempty"`
}

func (l *Logger) InfoFinish(ctx context.Context, method string, durationMS int, status string) {
	d := durationMS
	l.write(logFields{
		Timestamp:     time.Now().UTC().Format(time.RFC3339),
		Level:         "INFO",
		Service:       l.service,
		Environment:   l.env,
		Method:        method,
		CorrelationID: CorrelationID(ctx),
		DurationMS:    &d,
		Status:        status,
	})
}

func (l *Logger) ErrorFinish(ctx context.Context, method string, durationMS int, status string, err error, stack string) {
	d := durationMS
	fields := logFields{
		Timestamp:     time.Now().UTC().Format(time.RFC3339),
		Level:         "ERROR",
		Service:       l.service,
		Environment:   l.env,
		Method:        method,
		CorrelationID: CorrelationID(ctx),
		DurationMS:    &d,
		Status:        status,
		ErrorStack:    stack,
	}
	if err != nil {
		fields.ErrorMessage = err.Error()
		fields.ErrorType = errorType(err)
	}
	l.write(fields)
}

func (l *Logger) write(f logFields) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_ = json.NewEncoder(l.out).Encode(f)
}

func errorType(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// Metrics — histogram de latencias y counter de errores (in-memory).
type Metrics struct {
	mu         sync.Mutex
	latencies  map[string][]float64
	errorCount map[string]int
	service    string
}

func NewMetrics(service string) *Metrics {
	if service == "" {
		service = "orchestration-api"
	}
	return &Metrics{
		latencies:  make(map[string][]float64),
		errorCount: make(map[string]int),
		service:    service,
	}
}

func (m *Metrics) ObserveLatency(method string, durationMS int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := m.service + "|" + method
	m.latencies[key] = append(m.latencies[key], float64(durationMS))
}

func (m *Metrics) IncError(method string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := m.service + "|" + method
	m.errorCount[key]++
}

func (m *Metrics) ErrorCount(method string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.errorCount[m.service+"|"+method]
}

func (m *Metrics) LatencySamples(method string) []float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	src := m.latencies[m.service+"|"+method]
	out := make([]float64, len(src))
	copy(out, src)
	return out
}
