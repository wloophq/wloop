package source

import (
	"sync"
	"time"
)

// Failures is how a plugin's reports fare, which its Health tells: the last
// error, and since when none landed. Its zero value has none.
type Failures struct {
	mu     sync.Mutex
	reason string
	since  time.Time
}

// Note keeps the outcome of a report that ended at at; nil is one that landed.
func (f *Failures) Note(at time.Time, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		f.reason, f.since = "", time.Time{}
		return
	}
	f.reason = err.Error()
	if f.since.IsZero() {
		f.since = at
	}
}

// Last is the last error and since when the reports fail; zero after one that landed.
func (f *Failures) Last() (reason string, since time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reason, f.since
}
