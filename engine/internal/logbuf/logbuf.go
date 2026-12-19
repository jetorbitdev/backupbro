// Package logbuf provides size-capped in-memory log buffers.
package logbuf

import (
	"bytes"
	"strings"
	"sync"
)

// Ring keeps the last maxLines lines written to it.
type Ring struct {
	mu       sync.Mutex
	lines    []string
	next     int
	full     bool
	partial  []byte
	maxLines int
}

// NewRing returns a ring buffer holding up to maxLines lines.
func NewRing(maxLines int) *Ring {
	return &Ring{lines: make([]string, maxLines), maxLines: maxLines}
}

func (r *Ring) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data := p
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			if len(r.partial) < 8192 {
				r.partial = append(r.partial, data...)
			}
			break
		}
		line := string(append(r.partial, data[:i]...))
		r.partial = r.partial[:0]
		r.lines[r.next] = line
		r.next = (r.next + 1) % r.maxLines
		if r.next == 0 {
			r.full = true
		}
		data = data[i+1:]
	}
	return len(p), nil
}

// Tail returns the last n lines joined by newlines.
func (r *Ring) Tail(n int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var all []string
	if r.full {
		all = append(append(all, r.lines[r.next:]...), r.lines[:r.next]...)
	} else {
		all = append(all, r.lines[:r.next]...)
	}
	if n > 0 && n < len(all) {
		all = all[len(all)-n:]
	}
	return strings.Join(all, "\n")
}

// Capped is a goroutine-safe buffer that keeps the head and the tail of the
// output once it exceeds max bytes, so both the start and the final error of a
// long run stay visible.
type Capped struct {
	mu      sync.Mutex
	max     int
	head    []byte
	tail    []byte
	dropped int
}

// NewCapped returns a buffer capped at roughly max bytes.
func NewCapped(max int) *Capped { return &Capped{max: max} }

func (c *Capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	half := c.max / 2
	data := p
	if room := half - len(c.head); room > 0 {
		n := min(room, len(data))
		c.head = append(c.head, data[:n]...)
		data = data[n:]
	}
	if len(data) == 0 {
		return len(p), nil
	}
	c.tail = append(c.tail, data...)
	if over := len(c.tail) - half; over > 0 {
		c.dropped += over
		c.tail = append(c.tail[:0], c.tail[over:]...)
	}
	return len(p), nil
}

// String returns the captured text with a marker where bytes were dropped.
func (c *Capped) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dropped == 0 {
		return string(c.head) + string(c.tail)
	}
	return string(c.head) + "\n…(log dipotong)…\n" + string(c.tail)
}
