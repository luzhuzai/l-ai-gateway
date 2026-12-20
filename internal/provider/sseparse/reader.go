// Package sseparse reads bounded SSE frames without interpreting their payload.
package sseparse

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"sync"
	"unicode/utf8"
)

const (
	MaxEventBytes = 256 << 10 // includes field names, comments and delimiters
	workingBytes  = 64 << 10
)

var (
	ErrTooLarge = errors.New("SSE frame too large")
	ErrInvalid  = errors.New("invalid SSE encoding")
	ErrCapacity = errors.New("SSE expansion capacity exhausted")
	// Reserve up to 64 MiB for large frames through consumer release. Never wait for
	// another reader while holding a network response open.
	expansions = make(chan struct{}, (64<<20)/MaxEventBytes)
)

type Event struct {
	Name  string
	Data  []byte
	lease *sync.Once
}

// Release ends the caller's use of the frame. Copies share a single lease.
// Call it even on a decoding error. Do not retain Data after release.
func (e Event) Release() {
	if e.lease != nil {
		e.lease.Do(func() { <-expansions })
	}
}

type Reader struct {
	in      *bufio.Reader
	started bool
}

func New(r io.Reader) *Reader { return &Reader{in: bufio.NewReader(r)} }

// Next dispatches only blank-line-terminated events. In particular, a
// truncated final data line is never promoted to a completion sentinel.
func (r *Reader) Next() (Event, error) {
	for {
		raw, err := r.frame()
		if err != nil {
			return Event{}, err
		}
		frame := raw.Data
		if !utf8.Valid(frame) {
			raw.Release()
			return Event{}, ErrInvalid
		}
		// Strip one UTF-8 signature only at absolute stream offset zero.
		// The complete frame includes bytes from any number of network reads.
		if !r.started {
			r.started = true
			frame = bytes.TrimPrefix(frame, []byte("\ufeff"))
		}
		e, ok := parse(frame)
		if ok {
			e.lease = raw.lease
			return e, nil
		}
		raw.Release()
	}
}

func (r *Reader) frame() (raw Event, err error) {
	// Transfer the slot to the caller only for a complete frame.
	defer func() {
		if err != nil {
			raw.Release()
		}
	}()
	var buf []byte
	lineStart := 0
	for {
		frag, err := r.in.ReadSlice('\n')
		size := len(buf) + len(frag)
		// The whole-frame bound also applies to unterminated single lines.
		if size > MaxEventBytes {
			return raw, ErrTooLarge
		}
		if err != nil && err != bufio.ErrBufferFull {
			if err == io.EOF && size != 0 {
				err = io.ErrUnexpectedEOF
			}
			return raw, err
		}
		if size > cap(buf) {
			// A full first fragment needs at least one more read. For an
			// already terminated line reserve just its blank delimiter.
			n := min(workingBytes, max(size, cap(buf)*2))
			if len(buf) == 0 && err == bufio.ErrBufferFull {
				n = min(workingBytes, size*2)
			} else if len(buf) == 0 {
				n = min(workingBytes, size+2)
			}
			if size > workingBytes {
				select {
				case expansions <- struct{}{}:
					raw.lease = new(sync.Once)
				default:
					return raw, ErrCapacity
				}
				n = MaxEventBytes
			}
			b := make([]byte, len(buf), n)
			copy(b, buf)
			buf = b
		}
		buf = append(buf, frag...)
		if err == bufio.ErrBufferFull {
			continue
		}
		line := buf[lineStart:]
		if len(line) == 1 || len(line) == 2 && line[0] == '\r' {
			raw.Data = buf[:lineStart]
			return raw, nil
		}
		lineStart = len(buf)
	}
}

// Compact data fields in place. id and retry do not authorize a reconnect.
func parse(frame []byte) (Event, bool) {
	var e Event
	data := frame[:0]
	hasData := false
	for len(frame) > 0 {
		var line []byte
		line, frame, _ = bytes.Cut(frame, []byte("\n"))
		line = bytes.TrimSuffix(line, []byte("\r"))
		field, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		switch string(field) {
		case "event":
			e.Name = string(value)
		case "data":
			if hasData {
				data = append(data, '\n')
			}
			data = append(data, value...)
			hasData = true
		}
	}
	e.Data = data
	return e, hasData || e.Name != ""
}
