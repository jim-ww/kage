package ui

import (
	"sync"

	tea "charm.land/bubbletea/v2"
)

// sendQueue runs jobs one at a time, in the order they were pushed: the
// daemon serves each call on its own goroutine, so only waiting for one send
// before starting the next keeps messages in the order they were typed.
type sendQueue struct {
	mu   sync.Mutex
	jobs []func()
	busy bool
}

// push queues job without blocking; the caller's order is the run order.
func (q *sendQueue) push(job func()) {
	q.mu.Lock()
	q.jobs = append(q.jobs, job)
	if q.busy {
		q.mu.Unlock()
		return
	}
	q.busy = true
	q.mu.Unlock()
	go q.drain()
}

func (q *sendQueue) drain() {
	for {
		q.mu.Lock()
		if len(q.jobs) == 0 {
			q.busy = false
			q.mu.Unlock()
			return
		}
		job := q.jobs[0]
		q.jobs = q.jobs[1:]
		q.mu.Unlock()
		job()
	}
}

// after returns a channel closed once every job pushed so far has run.
func (q *sendQueue) after() <-chan struct{} {
	done := make(chan struct{})
	q.push(func() { close(done) })
	return done
}

// run queues send now, in Update, and returns the command that waits for
// its result: commands themselves start in no particular order.
func (q *sendQueue) run(send func() tea.Msg) tea.Cmd {
	result := make(chan tea.Msg, 1)
	q.push(func() { result <- send() })
	return func() tea.Msg { return <-result }
}
