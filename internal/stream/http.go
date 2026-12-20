package stream

import (
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func (s *Sink) headers() {
	h := s.writer.Header()
	for _, line := range h.Values("Connection") {
		for name := range strings.SplitSeq(line, ",") {
			h.Del(strings.TrimSpace(name))
		}
	}
	for _, name := range []string{
		"Connection", "Keep-Alive", "Proxy-Connection", "Proxy-Authenticate", "Proxy-Authorization",
		"TE", "Trailer", "Transfer-Encoding", "Upgrade", "Content-Encoding", "Content-Length",
	} {
		h.Del(name)
	}
	h.Set("X-Request-Id", s.id)
	h.Set("Cache-Control", "no-store, no-transform")
	if s.stream {
		h.Set("Content-Type", "text/event-stream")
		h.Set("X-Accel-Buffering", "no")
	} else {
		h.Set("Content-Type", "application/json")
		h.Set("Content-Length", strconv.Itoa(len(s.buf.data)))
	}
}

// Mirror ResponseController capability discovery without actually
// flushing: a probe would implicitly commit 200. Bound malformed unwrap chains.
func supportsIO(w http.ResponseWriter) bool {
	var flush, deadline bool
	for range 64 {
		if _, ok := w.(interface{ SetWriteDeadline(time.Time) error }); ok {
			deadline = true
		}
		switch w.(type) {
		case interface{ FlushError() error }, http.Flusher:
			flush = true
		}
		if flush && deadline {
			return true
		}
		v, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return false
		}
		w = v.Unwrap()
	}
	return false
}

func (s *Sink) checkWrite(deadline time.Time) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if !s.clock.Now().Before(deadline) {
		return os.ErrDeadlineExceeded
	}
	return nil
}

// A single deadline bounds the entire frame including header and flush.
// Clear it between events: an idle H2 stream must not expire while waiting
// for the next upstream token. Unsupported deadlines fail before commitment.
func (s *Sink) write(terminal bool) (err error) {
	defer func() {
		if err != nil {
			s.stop(true)
		}
	}()
	if err = s.ctx.Err(); err != nil {
		return err
	}
	if !s.Committed() && !supportsIO(s.writer) {
		return http.ErrNotSupported
	}
	deadline := s.clock.Now().Add(s.timeout)
	if d, ok := s.ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err = s.controller.SetWriteDeadline(deadline); err != nil {
		return err
	}
	s.ioMu.Lock()
	s.writing = true
	s.ioMu.Unlock()
	defer func() {
		s.ioMu.Lock()
		s.writing = false
		s.ioMu.Unlock()
		if err == nil {
			err = s.checkWrite(deadline)
		}
		if err == nil && !terminal {
			err = s.controller.SetWriteDeadline(time.Time{})
		}
	}()
	if err = s.checkWrite(deadline); err != nil {
		return err
	}
	if !s.Committed() {
		s.headers()
		s.committed.Store(true)
		s.writer.WriteHeader(http.StatusOK)
		if err = s.checkWrite(deadline); err != nil {
			return err
		}
	}
	n, err := s.writer.Write(s.buf.data)
	if err != nil {
		return err
	}
	if n != len(s.buf.data) {
		return io.ErrShortWrite
	}
	// A buffered Write may report success even past its deadline.
	if err = s.checkWrite(deadline); err != nil {
		return err
	}
	return s.controller.Flush()
}
