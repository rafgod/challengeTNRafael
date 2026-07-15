package domain

import "errors"

var (
	ErrIDGenerationFailed  = errors.New("id generation failed")
	ErrIDGenerationTimeout = errors.New("id generation timeout")
	ErrIDLockNotAcquired   = errors.New("numerator lock not acquired")
	ErrIDLockReleaseFailed = errors.New("numerator lock release failed")
)
