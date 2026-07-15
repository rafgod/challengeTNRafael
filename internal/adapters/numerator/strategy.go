package numerator

import (
	"context"
	"os"
	"strings"

	"github.com/rafgod/challengeTNRafael/internal/application/ports/outbound"
)

const (
	StrategyCAS  = "cas"
	StrategyLock = "lock"
)

// StrategyFromEnv lee NUMERATOR_STRATEGY (cas|lock). Default: cas.
func StrategyFromEnv() string {
	s := strings.ToLower(strings.TrimSpace(os.Getenv("NUMERATOR_STRATEGY")))
	if s == StrategyLock {
		return StrategyLock
	}
	return StrategyCAS
}

// StrategyGenerator elige CAS o Lock según configuración; expone un solo NextID al use case.
type StrategyGenerator struct {
	inner    outbound.IDGenerator
	strategy string
}

func NewStrategyGenerator(inner outbound.IDGenerator, strategy string) *StrategyGenerator {
	if strategy != StrategyLock {
		strategy = StrategyCAS
	}
	return &StrategyGenerator{inner: inner, strategy: strategy}
}

func (s *StrategyGenerator) NextID(ctx context.Context) (string, error) {
	if s.strategy == StrategyLock {
		return s.inner.NextIDWithLock(ctx)
	}
	return s.inner.NextID(ctx)
}

func (s *StrategyGenerator) NextIDWithLock(ctx context.Context) (string, error) {
	return s.inner.NextIDWithLock(ctx)
}

func (s *StrategyGenerator) Strategy() string {
	return s.strategy
}
