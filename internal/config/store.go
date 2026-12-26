package config

import (
	"errors"
	"sync"
	"sync/atomic"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

type publication struct {
	current, previous Snapshot
}

// Store serializes writers only. Requests pin a single published snapshot.
// Reusing a version for new content would make audit and replay ambiguous.
type Store struct {
	clock       ports.Clock
	environment string
	live        atomic.Pointer[publication]
	mu          sync.Mutex
	versions    map[string]bool
	prices      map[string]domain.PriceBook
}

func NewStore(environment string, clock ports.Clock) (*Store, error) {
	if environment != "test-only" || clock == nil {
		return nil, errors.New("policy: controlled environment required")
	}
	s := &Store{environment: environment, clock: clock, versions: make(map[string]bool), prices: make(map[string]domain.PriceBook)}
	s.live.Store(&publication{})
	return s, nil
}

func (s *Store) Current() Snapshot  { return s.live.Load().current }
func (s *Store) Previous() Snapshot { return s.live.Load().previous }

func (s *Store) Publish(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := parse(data, s.environment, s.clock.Now())
	if err != nil {
		return err
	}
	version := next.Domain().Policy().Version
	if s.versions[version] {
		return errors.New("policy: configuration version already published")
	}
	for id, p := range next.prices {
		if old, ok := s.prices[id]; ok && old != p {
			return errors.New("policy: redefined price version")
		}
	}
	for id, p := range next.prices {
		s.prices[id] = p
	}
	s.versions[version] = true
	s.live.Store(&publication{current: next, previous: s.Current()})
	return nil
}
