package app

import (
	"net/http"

	"github.com/luzhuzai/l-ai-gateway/internal/ports"
)

// G13 may bind a second entrance to this same handler.
func newH3(handler http.Handler, deps Dependencies) (ports.Entrance, error) { return nil, nil }
