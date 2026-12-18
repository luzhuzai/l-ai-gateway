package porttest

import (
	"io"
	"slices"
	"sync"

	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

// IDs serves a finite sequence. An unexpected extra allocation fails the test
// caller instead of silently reusing an identifier.
func IDs(values ...string) ports.NewID {
	ids := slices.Clone(values)
	var mu sync.Mutex
	return func() (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if len(ids) == 0 {
			return "", io.EOF
		}
		id := ids[0]
		ids = ids[1:]
		return id, nil
	}
}
