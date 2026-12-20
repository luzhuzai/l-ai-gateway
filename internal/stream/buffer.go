package stream

import (
	"errors"
	"sync/atomic"
)

var (
	ErrBudget   = errors.New("stream: output byte budget exhausted")
	ErrTooLarge = errors.New("stream: encoded output exceeds limit")
)

// Budget is shared by every sink on the instance, across all transports.
// Charge backing capacity (including both arrays during a resize), not len.
type Budget struct {
	limit   int64
	charged atomic.Int64
	used    atomic.Int64
}

func NewBudget(bytes int64) *Budget { return &Budget{limit: bytes} }

// Used reports the capacity of live backing arrays.
func (b *Budget) Used() int64 { return b.used.Load() }

// Charged also includes the unallocated terminal credit of idle committed
// streams. Only this counter governs admission.
func (b *Budget) Charged() int64 { return b.charged.Load() }

func (b *Budget) take(n int) bool {
	if n == 0 {
		return true
	}
	for {
		used := b.charged.Load()
		if int64(n) > b.limit-used {
			return false
		}
		if b.charged.CompareAndSwap(used, used+int64(n)) {
			return true
		}
	}
}

type buffer struct {
	budget *Budget
	limit  int
	data   []byte
	credit int // idle SSE only, never held alongside an array
}

func (b *buffer) release() { b.drop(0) }

// Transfer part of the outgoing frame's charge to the idle stream without
// opening an admission window for a competing stream.
func (b *buffer) drop(keep int) {
	n := cap(b.data)
	b.data = nil
	if n > 0 {
		b.budget.used.Add(-int64(n))
	}
	if give := n + b.credit - keep; give != 0 {
		b.budget.charged.Add(-int64(give))
	}
	b.credit = keep
}

// The caller measures the exact encoded size before requesting capacity.
// SSE starts each frame with no array. JSON grows geometrically, charging
// both arrays until the copy completes.
func (b *buffer) grow(size int) error {
	if size > b.limit-len(b.data) {
		return ErrTooLarge
	}
	need := len(b.data) + size
	if need <= cap(b.data) {
		return nil
	}
	n := max(need, b.credit, min(2*cap(b.data), b.limit))
	if !b.budget.take(n - b.credit) {
		return ErrBudget
	}
	b.credit = 0
	b.budget.used.Add(int64(n))
	next := make([]byte, len(b.data), n)
	copy(next, b.data)
	b.release()
	b.data = next
	return nil
}
