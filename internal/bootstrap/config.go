package bootstrap

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/luzhuzai/l-ai-gateway/internal/app"
)

// Load accepts a private operator file. Never echo decoder errors, paths or
// connection strings to the command's log.
func Load(path string) (app.Config, error) {
	var c app.Config
	invalid := errors.New("invalid gateway configuration")
	f, err := os.Open(path)
	if err != nil {
		return c, invalid
	}
	defer f.Close()
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return c, invalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF {
		return app.Config{}, invalid
	}
	return c, nil
}
