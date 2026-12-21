package recovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
)

// Event includes only stable accounting fields. Never forward arbitrary
// provider text, deduplication keys or the complete outbox payload.
type Event struct {
	ID              domain.EventID   `json:"event_id"`
	Request         domain.RequestID `json:"request_id"`
	Attempt         domain.AttemptID `json:"attempt_id"`
	Kind            string           `json:"kind"`
	Reserved        domain.Nanos     `json:"reserved_nanos"`
	Previous        domain.Nanos     `json:"previous_nanos"`
	Charged         *domain.Nanos    `json:"charged_nanos,omitempty"`
	Revision        *int64           `json:"revision,omitempty"`
	OverReservation bool             `json:"over_reservation"`
}

type Review struct {
	Reason string `json:"reason"`
	Bill   Bill   `json:"bill"`
}

// Directory is an existing, trusted, persistent directory shared by every
// worker for this ledger. It buffers records only during a database outage.
type Directory string

func (d Directory) Publish(ctx context.Context, e Event) error {
	if e.ID == "" || identity.UUID(string(e.ID)) != string(e.ID) {
		return domain.ErrInvalidEvidence
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return d.put(ctx, "event-"+string(e.ID)+".json", data)
}

func reviewName(data []byte) string { return fmt.Sprintf("review-%x.json", sha256.Sum256(data)) }

func (d Directory) Enqueue(ctx context.Context, r Review) error {
	if !r.Bill.Valid() || r.Reason == "" {
		return domain.ErrInvalidEvidence
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return d.put(ctx, reviewName(data), data)
}

func read(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, domain.ErrInvalidEvidence
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxRecord+1))
}

// Link only a fully synced inode. Concurrent consumers can never replace
// the winner. After a crash, replay verifies the bytes and syncs the
// directory even when the original process died immediately after Link.
func (d Directory) put(ctx context.Context, name string, data []byte) error {
	if d == "" || len(data) > maxRecord {
		return domain.InvalidRequest
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := os.Open(string(d))
	if err != nil {
		return err
	}
	defer dir.Close()
	f, err := os.CreateTemp(string(d), ".incoming-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	path := filepath.Join(string(d), name)
	if err = os.Link(f.Name(), path); errors.Is(err, os.ErrExist) {
		existing, err := read(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(existing, data) {
			return domain.ErrInvalidEvidence
		}
	} else if err != nil {
		return err
	}
	return dir.Sync()
}

// Reviews lists only the local backlog during a database outage.
func (d Directory) Reviews(ctx context.Context, visit func(Review) error) error {
	return d.walk(ctx, 0, nil, visit)
}

// Drain removes only records confirmed by the database. A restart or a
// concurrent sweep can repeat either callback before removal.
func (d Directory) Drain(ctx context.Context, limit int, event func(string, []byte) error, review func(Review) error) error {
	if limit < 1 || event == nil || review == nil {
		return domain.InvalidRequest
	}
	return d.walk(ctx, limit, event, review)
}

func (d Directory) walk(ctx context.Context, limit int, event func(string, []byte) error, review func(Review) error) error {
	dir, err := os.Open(string(d))
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		files, err := dir.ReadDir(64)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range files {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := entry.Name()
			isReview := strings.HasPrefix(name, "review-")
			if !strings.HasSuffix(name, ".json") || (!isReview && (event == nil || !strings.HasPrefix(name, "event-"))) {
				continue
			}
			path := filepath.Join(string(d), name)
			data, err := read(path)
			if errors.Is(err, os.ErrNotExist) {
				continue // already acknowledged by another worker
			}
			if err != nil {
				return err
			}
			if len(data) > maxRecord {
				return domain.ErrInvalidEvidence
			}
			if isReview {
				var r Review
				if name != reviewName(data) || json.Unmarshal(data, &r) != nil || !r.Bill.Valid() || r.Reason == "" {
					return domain.ErrInvalidEvidence
				}
				encoded, err := json.Marshal(r)
				if err != nil || !bytes.Equal(data, encoded) {
					return domain.ErrInvalidEvidence
				}
				if err := review(r); err != nil {
					return err
				}
			} else {
				id := strings.TrimSuffix(strings.TrimPrefix(name, "event-"), ".json")
				if id == "" || identity.UUID(id) != id {
					return domain.ErrInvalidEvidence
				}
				if err := event(id, data); err != nil {
					return err
				}
			}
			if event == nil {
				continue // read-only listing
			}
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if err := dir.Sync(); err != nil {
				return err
			}
			limit--
			if limit == 0 {
				return nil
			}
		}
	}
}
