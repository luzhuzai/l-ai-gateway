package recovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/recovery"
)

// A permission, schema, constraint or evidence failure must never silently
// switch persistence. Caller cancellation is not a database outage either.
func unavailable(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return false
	}
	if e, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch e.Code {
		case "08000", "08001", "08003", "08006", "57P01", "57P02", "57P03", "53300":
			return true
		}
		return false
	}
	_, network := errors.AsType[*net.OpError](err)
	return network || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.DeadlineExceeded)
}

type queueDB interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// The worker only has SELECT and INSERT. Use a fresh snapshot after a
// concurrent insert and acknowledge a duplicate only if the payload agrees.
func insert(ctx context.Context, db queueDB, add, verify string, key any, payload []byte) error {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	tag, err := db.Exec(ctx, add, key, payload)
	if err != nil || tag.RowsAffected() == 1 {
		return err
	}
	var same bool
	if err := db.QueryRow(ctx, verify, key, payload).Scan(&same); err != nil {
		return err
	}
	if !same {
		return domain.ErrInvalidEvidence
	}
	return nil
}

func saveReview(ctx context.Context, db queueDB, r recovery.Review) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	key := sha256.Sum256(data)
	return insert(ctx, db,
		"INSERT INTO recovery_reviews(review_id,payload) VALUES($1,$2) ON CONFLICT (review_id) DO NOTHING",
		"SELECT payload=$2::jsonb FROM recovery_reviews WHERE review_id=$1", key[:], data)
}

func saveEvent(ctx context.Context, db queueDB, e recovery.Event) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return insert(ctx, db,
		"INSERT INTO recovery_events(event_id,payload) VALUES($1,$2) ON CONFLICT (event_id) DO NOTHING",
		"SELECT payload=$2::jsonb FROM recovery_events WHERE event_id=$1", e.ID, data)
}

func (w *Worker) enqueue(ctx context.Context, r recovery.Review, dir recovery.Directory) error {
	err := saveReview(ctx, w.pool, r)
	if dir == "" || !unavailable(ctx, err) {
		return err
	}
	if spill := dir.Enqueue(ctx, r); spill != nil {
		return errors.Join(err, spill)
	}
	slog.Warn("database unavailable, review buffered for replay")
	return nil
}

// Reviews is read-only. Do not mix a partial DB stream with a local listing.
func (w *Worker) Reviews(ctx context.Context, dir recovery.Directory, visit func(recovery.Review) error) error {
	read, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	rows, err := w.pool.Query(read, "SELECT payload FROM recovery_reviews ORDER BY queued_at,review_id")
	started := false
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var r recovery.Review
			if err := rows.Scan(&r); err != nil {
				return err
			}
			started = true
			if err := visit(r); err != nil {
				return err
			}
		}
		err = rows.Err()
	}
	if started || dir == "" || !unavailable(ctx, err) {
		return err
	}
	slog.Warn("database unavailable, showing buffered reviews only")
	return dir.Reviews(ctx, visit)
}

// Replay accepts old file-backed events as well as new outage records.
// Rebuild events from retained ledger facts, never from file contents.
// Reviews can enter the queue but have no authority to update a balance.
func (w *Worker) Replay(ctx context.Context, dir recovery.Directory, limit int) error {
	if limit < 1 || limit > MaxBatch {
		return domain.InvalidRequest
	}
	if dir == "" {
		return nil
	}
	return dir.Drain(ctx, limit, func(id string, raw []byte) error {
		read, cancel := context.WithTimeout(ctx, queryTimeout)
		defer cancel()
		e, err := eventByID(read, w.pool, id, true)
		if err != nil {
			return err
		}
		expected, err := json.Marshal(e)
		if err != nil || !bytes.Equal(raw, expected) {
			return domain.ErrInvalidEvidence
		}
		return saveEvent(ctx, w.pool, e)
	}, func(r recovery.Review) error {
		return saveReview(ctx, w.pool, r)
	})
}
