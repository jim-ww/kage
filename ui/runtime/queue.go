package runtime

import "sync"

// queue is the program's messages: unbounded, so posting never blocks
// (a daemon push can't wedge the IPC reader), taken in the order posted.
type queue struct {
	mu    sync.Mutex
	msgs  []Msg
	ready chan struct{}
}

func newQueue() *queue { return &queue{ready: make(chan struct{}, 1)} }

func (q *queue) push(msg Msg) {
	q.mu.Lock()
	q.msgs = append(q.msgs, msg)
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// pop takes the next message. With noWait it returns at once, ok false
// when there's none; else it waits for one.
func (q *queue) pop(noWait bool) (Msg, bool) {
	for {
		q.mu.Lock()
		if len(q.msgs) > 0 {
			msg := q.msgs[0]
			q.msgs[0] = nil
			q.msgs = q.msgs[1:]
			q.mu.Unlock()
			return msg, true
		}
		q.mu.Unlock()
		if noWait {
			return nil, false
		}
		<-q.ready
	}
}
