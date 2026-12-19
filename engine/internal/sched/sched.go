// Package sched wraps robfig/cron with keyed entries that can be replaced
// atomically when jobs or settings change.
package sched

import (
	"fmt"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
)

var parser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// Validate checks a 5-field cron expression.
func Validate(spec string) error {
	if _, err := parser.Parse(spec); err != nil {
		return fmt.Errorf("jadwal cron %q tidak valid", spec)
	}
	return nil
}

// Next returns the next activation of spec after t in loc.
func Next(spec string, t time.Time, loc *time.Location) (time.Time, bool) {
	s, err := parser.Parse(spec)
	if err != nil {
		return time.Time{}, false
	}
	n := s.Next(t.In(loc))
	return n, !n.IsZero()
}

// Entry is one scheduled function.
type Entry struct {
	Key  string
	Spec string
	Fn   func()
}

// Scheduler owns a cron instance.
type Scheduler struct {
	mu   sync.Mutex
	c    *cron.Cron
	loc  *time.Location
	keys map[string]cron.EntryID
}

// New returns a stopped scheduler.
func New() *Scheduler { return &Scheduler{loc: time.UTC} }

// Load replaces all entries and the time zone, then starts the scheduler.
func (s *Scheduler) Load(loc *time.Location, entries []Entry) []error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.c != nil {
		s.c.Stop()
	}
	s.loc = loc
	s.c = cron.New(cron.WithLocation(loc), cron.WithParser(parser))
	s.keys = map[string]cron.EntryID{}
	var errs []error
	for _, e := range entries {
		id, err := s.c.AddFunc(e.Spec, e.Fn)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", e.Key, err))
			continue
		}
		s.keys[e.Key] = id
	}
	s.c.Start()
	return errs
}

// NextRun returns the next activation of the entry with key.
func (s *Scheduler) NextRun(key string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.c == nil {
		return time.Time{}, false
	}
	id, ok := s.keys[key]
	if !ok {
		return time.Time{}, false
	}
	e := s.c.Entry(id)
	if e.Next.IsZero() {
		return e.Schedule.Next(time.Now().In(s.loc)), true
	}
	return e.Next, true
}

// Stop halts the scheduler.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.c != nil {
		<-s.c.Stop().Done()
	}
}
