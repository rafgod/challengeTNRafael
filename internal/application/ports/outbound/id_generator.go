package outbound

import "context"

// IDGenerator obtiene IDs únicos desde el Numerator Service.
// NextID usa CAS (test-and-set); NextIDWithLock usa exclusividad remota (lock/unlock).
type IDGenerator interface {
	NextID(ctx context.Context) (string, error)
	NextIDWithLock(ctx context.Context) (string, error)
}
