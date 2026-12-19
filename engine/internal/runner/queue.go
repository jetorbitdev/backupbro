package runner

import (
	"context"
	"log/slog"
	"sync"
)

// Queue executes work items one at a time in FIFO order. Items are keyed so a
// job cannot be queued twice.
type Queue struct {
	mu      sync.Mutex
	items   []qitem
	running string
	wake    chan struct{}
	idle    *sync.Cond
}

type qitem struct {
	key string
	fn  func(context.Context)
}

// NewQueue returns an empty queue; call Run to start processing.
func NewQueue() *Queue {
	q := &Queue{wake: make(chan struct{}, 1)}
	q.idle = sync.NewCond(&q.mu)
	return q
}

// Enqueue adds fn under key. It returns false if key is already queued or running.
func (q *Queue) Enqueue(key string, fn func(context.Context)) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.running == key {
		return false
	}
	for _, it := range q.items {
		if it.key == key {
			return false
		}
	}
	q.items = append(q.items, qitem{key, fn})
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return true
}

// Has reports whether key is queued or running.
func (q *Queue) Has(key string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.running == key {
		return true
	}
	for _, it := range q.items {
		if it.key == key {
			return true
		}
	}
	return false
}

// Busy reports whether anything is running or waiting.
func (q *Queue) Busy() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.running != "" || len(q.items) > 0
}

// WaitIdle blocks until the queue is empty and nothing runs.
func (q *Queue) WaitIdle() {
	q.mu.Lock()
	for q.running != "" || len(q.items) > 0 {
		q.idle.Wait()
	}
	q.mu.Unlock()
}

// Run processes items until ctx is cancelled.
func (q *Queue) Run(ctx context.Context) {
	for {
		q.mu.Lock()
		if len(q.items) == 0 {
			q.idle.Broadcast()
			q.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-q.wake:
				continue
			}
		}
		it := q.items[0]
		q.items = q.items[1:]
		q.running = it.key
		q.mu.Unlock()

		func() {
			defer func() {
				if r := recover(); r != nil {
					slog.Error("panic di antrean", "key", it.key, "panic", r)
				}
			}()
			it.fn(ctx)
		}()

		q.mu.Lock()
		q.running = ""
		q.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
	}
}
