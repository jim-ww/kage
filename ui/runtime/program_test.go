package runtime

import (
	"os/exec"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// recorder is an App noting the messages it's given.
type recorder struct{ got []Msg }

func (r *recorder) Init() Cmd { return nil }
func (r *recorder) Update(msg Msg) Cmd {
	r.got = append(r.got, msg)
	return nil
}
func (r *recorder) Frame() Frame { return Frame{} }

// drain hands p's queued messages to it until n reached the app or the
// time's up.
func drain(t *testing.T, p *Program, r *recorder, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(r.got) < n && time.Now().Before(deadline) {
		if msg, ok := p.queue.pop(true); ok {
			p.handle(msg)
			continue
		}
		time.Sleep(time.Millisecond)
	}
	if len(r.got) < n {
		t.Fatalf("got %v, want %d messages", r.got, n)
	}
}

func msgCmd(v int, delay time.Duration) Cmd {
	return func() Msg {
		time.Sleep(delay)
		return v
	}
}

func TestSequenceKeepsOrder(t *testing.T) {
	for name, seq := range map[string]Cmd{
		"ours":        Sequence(msgCmd(1, 20*time.Millisecond), msgCmd(2, 0), msgCmd(3, 5*time.Millisecond)),
		"bubbletea's": tea.Sequence(msgCmd(1, 20*time.Millisecond), msgCmd(2, 0), msgCmd(3, 5*time.Millisecond)),
	} {
		r := &recorder{}
		p := NewProgram(r)
		p.run(seq)
		drain(t, p, r, 3)
		if !slices.Equal(r.got, []Msg{1, 2, 3}) {
			t.Errorf("%s: got %v, want 1 2 3 in order", name, r.got)
		}
	}
}

func TestBatchDeliversEverything(t *testing.T) {
	r := &recorder{}
	p := NewProgram(r)
	p.run(Batch(msgCmd(1, 10*time.Millisecond), msgCmd(2, 0), Batch(msgCmd(3, 0), msgCmd(4, 0)), nil))
	drain(t, p, r, 4)
	got := slices.Clone(r.got)
	slices.SortFunc(got, func(a, b Msg) int { return a.(int) - b.(int) })
	if !slices.Equal(got, []Msg{1, 2, 3, 4}) {
		t.Errorf("got %v, want 1-4", r.got)
	}
}

func TestQuitAndExecAreTheRuntimes(t *testing.T) {
	r := &recorder{}
	p := NewProgram(r)
	if _, quit := p.handle(Quit()); !quit {
		t.Error("Quit didn't quit")
	}
	if msg := Exec(exec.Command("true"), nil)(); msg == nil {
		t.Fatal("Exec's command returned nothing")
	} else if _, ok := msg.(execMsg); !ok {
		t.Errorf("Exec's command returned %T", msg)
	}
	if len(r.got) != 0 {
		t.Errorf("the app saw the runtime's messages: %v", r.got)
	}
}

func TestQueueNeverBlocks(t *testing.T) {
	q := newQueue()
	for i := range 10000 {
		q.push(i)
	}
	for i := range 10000 {
		if msg, ok := q.pop(true); !ok || msg != i {
			t.Fatalf("pop %d = %v, %t", i, msg, ok)
		}
	}
	if _, ok := q.pop(true); ok {
		t.Fatal("pop from an empty queue")
	}
}
