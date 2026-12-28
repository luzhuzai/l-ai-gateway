package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	tp "github.com/luzhuzai/l-ai-gateway/internal/toolprotocol"
)

// Private local directory, one immutable claim per tenant/project/operation.
// Keep the filename stable across policy changes, key rotation and retries.
type record struct {
	path    string
	op      Operation
	receipt string
	binding []byte
	key     [32]byte
}

func (r Runtime) bind(q domain.Request, op Operation) record {
	name := string(q.Principal.Tenant) + "." + string(q.Principal.Project) + "." + op.ID
	binding := r.mac("tools.next/operation", name, string(q.Principal.ID), string(q.Ref.Task), tp.SetPriority, op.Args.Ticket, op.Args.Priority)
	return record{path: filepath.Join(r.Dir, name), op: op, binding: binding, key: r.Key}
}

func (rec record) proof(receipt string) []byte {
	mac := hmac.New(sha256.New, rec.key[:])
	mac.Write(rec.binding)
	mac.Write([]byte(receipt))
	return mac.Sum(nil)
}

// Only a missing file is eligible for a first attempt. Short records include
// crashes, concurrent owners, cancellation and ambiguous simulator failures.
func (rec record) lookup() (string, error) {
	f, err := os.Open(rec.path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", ErrStore
	}
	defer f.Close()
	const end = sha256.Size + 36
	b, err := io.ReadAll(io.LimitReader(f, end+sha256.Size+1))
	if err != nil {
		return "", ErrStore
	}
	if len(b) < sha256.Size {
		return "", ErrUnknown
	}
	if !hmac.Equal(b[:sha256.Size], rec.binding) {
		return "", ErrConflict
	}
	if len(b) != end+sha256.Size {
		return "", ErrUnknown
	}
	receipt := string(b[sha256.Size:end])
	if !uuid(receipt) || !hmac.Equal(rec.proof(receipt), b[end:]) {
		return "", ErrUnknown
	}
	return receipt, nil
}

func (rec record) apply(ctx context.Context, simulate func(context.Context, Operation) (string, error)) (string, bool, error) {
	if rec.receipt != "" {
		return rec.receipt, true, nil
	}
	f, err := os.OpenFile(rec.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		receipt, err := rec.lookup()
		if err == nil && receipt == "" {
			err = ErrUnknown
		}
		return receipt, true, err
	}
	if err != nil {
		return "", false, ErrStore
	}
	defer f.Close()

	// Persist both claim and directory entry before allowing a side effect.
	// No error path removes or overwrites a claim.
	if _, err = f.Write(rec.binding); err != nil || f.Sync() != nil {
		return "", false, ErrStore
	}
	dir, err := os.Open(filepath.Dir(rec.path))
	if err != nil {
		return "", false, ErrStore
	}
	err = dir.Sync()
	dir.Close()
	if err != nil {
		return "", false, ErrStore
	}
	if ctx.Err() != nil {
		return "", false, ErrUnknown
	}

	receipt, err := simulate(ctx, rec.op)
	if err != nil || !uuid(receipt) {
		return "", false, ErrUnknown
	}
	if _, err = f.Write(append([]byte(receipt), rec.proof(receipt)...)); err != nil || f.Sync() != nil {
		return "", false, ErrUnknown
	}
	return receipt, false, nil
}
