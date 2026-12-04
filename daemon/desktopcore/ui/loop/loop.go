// Package loop gives Go code the execution model index.ts was written
// for: one thread, a macrotask queue (events, timers, replies), a microtask
// queue (promise continuations), and async functions that run synchronously
// until their first await.
//
// An async function is a Task: a goroutine that only runs while it holds
// the loop's baton. Await hands the baton back and parks the goroutine;
// when the promise settles, a microtask hands the baton to it again. So at
// most one goroutine runs UI code at any moment, ported functions keep
// their straight-line shape, and the order of events is the order a
// browser would give them.
//
// The clock is injected. In virtual mode nothing advances on its own:
// tests call Advance to fire timers, and the run is fully deterministic.
package loop

import (
	"container/heap"
	"context"
	"fmt"
	"runtime/debug"
	"sync"
	"time"
)

// Loop is the UI thread.
type Loop struct {
	virtual bool
	epoch   time.Time
	elapsed time.Duration // virtual mode: time since epoch

	mu    sync.Mutex
	inbox []func()
	wake  chan struct{}

	micro   []func()
	timers  timerHeap
	timerID int
	seq     int
	byID    map[int]*timer

	current *task
	yield   chan struct{}

	// AfterTurn runs on the loop after each macrotask and its microtasks.
	AfterTurn func()
	// OnPanic sees a panic from UI code; nil logs it and carries on.
	OnPanic func(v any, stack []byte)
}

// New returns a loop on the system clock.
func New() *Loop { return newLoop(false, time.Now()) }

// NewVirtual returns a loop on a virtual clock starting at epoch.
func NewVirtual(epoch time.Time) *Loop { return newLoop(true, epoch) }

func newLoop(virtual bool, epoch time.Time) *Loop {
	return &Loop{
		virtual: virtual,
		epoch:   epoch,
		wake:    make(chan struct{}, 1),
		byID:    map[int]*timer{},
		yield:   make(chan struct{}),
	}
}

// Virtual reports a virtual clock.
func (l *Loop) Virtual() bool { return l.virtual }

// Now is the loop's clock.
func (l *Loop) Now() time.Time {
	if l.virtual {
		return l.epoch.Add(l.elapsed)
	}
	return time.Now()
}

// NowMs is Date.now(): Unix milliseconds.
func (l *Loop) NowMs() float64 { return float64(l.Now().UnixMilli()) }

// ── Queues ─────────────────────────────────────────────────────

// Post queues a macrotask. Safe from any goroutine.
func (l *Loop) Post(fn func()) {
	l.mu.Lock()
	l.inbox = append(l.inbox, fn)
	l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// Microtask queues fn to run after the current task, before the next
// macrotask (queueMicrotask). Loop thread only.
func (l *Loop) Microtask(fn func()) { l.micro = append(l.micro, fn) }

func (l *Loop) guard(fn func()) {
	defer func() {
		if v := recover(); v != nil {
			stack := debug.Stack()
			if l.OnPanic != nil {
				l.OnPanic(v, stack)
			} else {
				fmt.Printf("ui loop: panic: %v\n%s\n", v, stack)
			}
		}
	}()
	fn()
}

func (l *Loop) drainMicro() {
	for len(l.micro) > 0 {
		fn := l.micro[0]
		l.micro = l.micro[1:]
		l.guard(fn)
	}
}

// turn runs one macrotask and every microtask it queued.
func (l *Loop) turn(fn func()) {
	l.guard(fn)
	l.drainMicro()
	if l.AfterTurn != nil {
		l.guard(l.AfterTurn)
	}
}

func (l *Loop) takeInbox() []func() {
	l.mu.Lock()
	defer l.mu.Unlock()
	batch := l.inbox
	l.inbox = nil
	return batch
}

// RunPending runs every queued macrotask (and what they queue) without
// advancing the clock. In virtual mode with synchronous replies the queue
// is then empty and every task is parked on a timer or an outside event.
func (l *Loop) RunPending() {
	for {
		batch := l.takeInbox()
		if len(batch) == 0 {
			return
		}
		for _, fn := range batch {
			l.turn(fn)
		}
	}
}

// Advance moves a virtual clock forward by d, firing every timer that falls
// due on the way, in deadline order.
func (l *Loop) Advance(d time.Duration) {
	if !l.virtual {
		panic("loop: Advance on a real clock")
	}
	target := l.elapsed + d
	l.RunPending()
	for {
		t := l.peekTimer()
		if t == nil || t.at > target {
			break
		}
		heap.Pop(&l.timers)
		if t.at > l.elapsed {
			l.elapsed = t.at
		}
		l.fire(t)
		l.RunPending()
	}
	l.elapsed = target
	l.RunPending()
}

// Run drives a real-clock loop until ctx ends.
func (l *Loop) Run(ctx context.Context) {
	var tm *time.Timer
	for {
		l.RunPending()
		now := time.Since(l.epoch)
		for {
			t := l.peekTimer()
			if t == nil || t.at > now {
				break
			}
			heap.Pop(&l.timers)
			l.fire(t)
			l.RunPending()
			now = time.Since(l.epoch)
		}
		var timerC <-chan time.Time
		if t := l.peekTimer(); t != nil {
			if tm == nil {
				tm = time.NewTimer(t.at - now)
			} else {
				tm.Reset(t.at - now)
			}
			timerC = tm.C
		}
		select {
		case <-ctx.Done():
			return
		case <-l.wake:
		case <-timerC:
		}
	}
}

// Call runs fn on the loop and waits for it: for readers on other
// goroutines (a shell asking for a snapshot). Must not be called from the loop.
func (l *Loop) Call(fn func()) {
	done := make(chan struct{})
	l.Post(func() {
		defer close(done)
		fn()
	})
	<-done
}

// ── Timers ─────────────────────────────────────────────────────

type timer struct {
	id       int
	at       time.Duration
	seq      int
	fn       func()
	interval time.Duration
	index    int
	dead     bool
}

type timerHeap []*timer

func (h timerHeap) Len() int { return len(h) }
func (h timerHeap) Less(i, j int) bool {
	if h[i].at != h[j].at {
		return h[i].at < h[j].at
	}
	return h[i].seq < h[j].seq
}
func (h timerHeap) Swap(i, j int)  { h[i], h[j] = h[j], h[i]; h[i].index = i; h[j].index = j }
func (h *timerHeap) Push(x any)    { t := x.(*timer); t.index = len(*h); *h = append(*h, t) }
func (h *timerHeap) Pop() any      { old := *h; t := old[len(old)-1]; *h = old[:len(old)-1]; return t }
func (l *Loop) peekTimer() *timer {
	for len(l.timers) > 0 && l.timers[0].dead {
		heap.Pop(&l.timers)
	}
	if len(l.timers) == 0 {
		return nil
	}
	return l.timers[0]
}

func (l *Loop) sinceEpoch() time.Duration {
	if l.virtual {
		return l.elapsed
	}
	return time.Since(l.epoch)
}

func ms(v float64) time.Duration {
	if v < 0 {
		v = 0
	}
	return time.Duration(v * float64(time.Millisecond))
}

func (l *Loop) schedule(fn func(), delay, interval time.Duration) int {
	l.timerID++
	l.seq++
	// Browsers clamp nested and zero timeouts to at least 1ms of ordering;
	// a monotonic sequence keeps equal deadlines in scheduling order.
	t := &timer{id: l.timerID, at: l.sinceEpoch() + delay, seq: l.seq, fn: fn, interval: interval}
	l.byID[t.id] = t
	heap.Push(&l.timers, t)
	return t.id
}

func (l *Loop) fire(t *timer) {
	if t.dead {
		return
	}
	if t.interval > 0 {
		l.seq++
		t.at += t.interval
		t.seq = l.seq
		heap.Push(&l.timers, t)
	} else {
		t.dead = true
		delete(l.byID, t.id)
	}
	l.turn(t.fn)
}

// SetTimeout is setTimeout(fn, ms); it returns a handle for ClearTimeout.
func (l *Loop) SetTimeout(fn func(), delayMs float64) int {
	return l.schedule(fn, ms(delayMs), 0)
}

// SetInterval is setInterval(fn, ms).
func (l *Loop) SetInterval(fn func(), delayMs float64) int {
	d := ms(delayMs)
	if d <= 0 {
		d = time.Millisecond
	}
	return l.schedule(fn, d, d)
}

// ClearTimeout is clearTimeout / clearInterval; 0 and unknown handles are ignored.
func (l *Loop) ClearTimeout(id int) {
	if t, ok := l.byID[id]; ok {
		t.dead = true
		delete(l.byID, id)
	}
}
