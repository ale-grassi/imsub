// Package clock provides the shared domain clock used across core, usecase,
// jobs, Redis persistence, and Telegram handlers so local flow simulations can
// advance time deterministically without injecting clocks through every constructor.
package clock

import (
	"sync/atomic"
	"time"
)

var override atomic.Pointer[func() time.Time]

// Now returns the current UTC time from the active clock, defaulting to time.Now().UTC().
func Now() time.Time {
	if fn := override.Load(); fn != nil && *fn != nil {
		return (*fn)().UTC()
	}
	return time.Now().UTC()
}

// Override replaces the domain clock with fn until the returned restore function is called.
// Intended for cmd/imsub-sandbox and sequential scenario tests.
func Override(fn func() time.Time) (restore func()) {
	var next *func() time.Time
	if fn != nil {
		f := fn
		next = &f
	}
	prev := override.Swap(next)
	return func() {
		override.Store(prev)
	}
}
