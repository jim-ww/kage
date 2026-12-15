package ui

import (
	"sync"

	tea "charm.land/bubbletea/v2"
)

// sendQueues is a sendQueue per chat, so a slow one holds back no other.
type sendQueues struct {
	mu    sync.Mutex
	chats map[sendChat]*sendQueue
}

type sendChat struct {
	accountIdx int
	address    string
}

// chat is address's queue on accountIdx.
func (s *sendQueues) chat(accountIdx int, address string) *sendQueue {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := sendChat{accountIdx, address}
	q, ok := s.chats[key]
	if !ok {
		if s.chats == nil {
			s.chats = map[sendChat]*sendQueue{}
		}
		q = &sendQueue{}
		s.chats[key] = q
	}
	return q
}

// sendQueue runs jobs one at a time, in the order they were pushed: the
// daemon serves each call on its own goroutine, so only waiting for one send
// before starting the next keeps messages in the order they were typed, and
// an edit, reaction or retraction after what it changes.
type sendQueue struct {
	mu sync.Mutex
	// jobs holds the job running, first, and those waiting.
	jobs []func()
}

// push queues job without blocking; the caller's order is the run order.
func (q *sendQueue) push(job func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.jobs = append(q.jobs, job)
	if len(q.jobs) == 1 {
		go q.drain()
	}
}

func (q *sendQueue) drain() {
	q.mu.Lock()
	for len(q.jobs) > 0 {
		job := q.jobs[0]
		q.mu.Unlock()
		job()
		q.mu.Lock()
		q.jobs = q.jobs[1:]
	}
	q.mu.Unlock()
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
