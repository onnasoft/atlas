// Package jobs runs slow tasks in the background and keeps their last result, so a web request does not
// have to wait for a language model to finish.
package jobs

import (
	"context"
	"sync"
	"time"
)

// Timeout bounds one job, including the calls it makes to the model and the storage.
const Timeout = 15 * time.Minute

// State is the state of a named job.
type State struct {
	Running  bool
	Message  string // result of the last run, or the error
	Failed   bool
	Started  time.Time
	Finished time.Time
	// Unseen is true until the page that started the job has been told it finished.
	Unseen bool
}

// Runner runs at most one job per name at a time.
type Runner struct {
	mu     sync.Mutex
	states map[string]*State
}

// New creates a runner with no jobs.
func New() *Runner {
	return &Runner{states: map[string]*State{}}
}

// Start runs fn in the background. It returns false, and does nothing, if the job is already running.
func (r *Runner) Start(name string, fn func(ctx context.Context) (string, error)) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if st := r.states[name]; st != nil && st.Running {
		return false
	}
	r.states[name] = &State{Running: true, Started: time.Now()}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), Timeout)
		defer cancel()
		msg, err := fn(ctx)

		r.mu.Lock()
		defer r.mu.Unlock()
		st := r.states[name]
		st.Running = false
		st.Finished = time.Now()
		st.Unseen = true
		if err != nil {
			st.Failed = true
			st.Message = err.Error()
			return
		}
		st.Failed = false
		st.Message = msg
	}()
	return true
}

// Status returns a copy of the state of a job. A job that never ran has a zero State.
func (r *Runner) Status(name string) State {
	r.mu.Lock()
	defer r.mu.Unlock()
	if st := r.states[name]; st != nil {
		return *st
	}
	return State{}
}

// Acknowledge marks the result of a finished job as seen and reports whether it had not been seen yet.
func (r *Runner) Acknowledge(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.states[name]
	if st == nil || st.Running || !st.Unseen {
		return false
	}
	st.Unseen = false
	return true
}
