package loop

import (
	"fmt"
	"runtime/debug"
)

// Promise is a JS promise: settled once, with a value or an error, and its
// continuations run as microtasks.
type Promise struct {
	l       *Loop
	settled bool
	value   any
	err     error
	waiters []func()
}

// NewPromise returns a pending promise.
func (l *Loop) NewPromise() *Promise { return &Promise{l: l} }

// Resolved is Promise.resolve(v).
func (l *Loop) Resolved(v any) *Promise {
	p := l.NewPromise()
	p.Resolve(v)
	return p
}

// Rejected is Promise.reject(err).
func (l *Loop) Rejected(err error) *Promise {
	p := l.NewPromise()
	p.Reject(err)
	return p
}

// Resolve settles p with v (first settle wins). Loop thread only.
func (p *Promise) Resolve(v any) { p.settle(v, nil) }

// Reject settles p with err (first settle wins). Loop thread only.
func (p *Promise) Reject(err error) { p.settle(nil, err) }

func (p *Promise) settle(v any, err error) {
	if p.settled {
		return
	}
	p.settled, p.value, p.err = true, v, err
	for _, w := range p.waiters {
		p.l.Microtask(w)
	}
	p.waiters = nil
}

// Settled reports whether p has a value or an error.
func (p *Promise) Settled() bool { return p.settled }

// Then calls fn with the outcome as a microtask once p settles.
func (p *Promise) Then(fn func(v any, err error)) {
	cb := func() { fn(p.value, p.err) }
	if p.settled {
		p.l.Microtask(cb)
		return
	}
	p.waiters = append(p.waiters, cb)
}

// Sleep is new Promise((r) => setTimeout(r, ms)).
func (l *Loop) Sleep(delayMs float64) *Promise {
	p := l.NewPromise()
	l.SetTimeout(func() { p.Resolve(nil) }, delayMs)
	return p
}

// All is Promise.all: the values in order, or the first rejection.
func (l *Loop) All(ps ...*Promise) *Promise {
	out := l.NewPromise()
	values := make([]any, len(ps))
	left := len(ps)
	if left == 0 {
		out.Resolve(values)
		return out
	}
	for i, p := range ps {
		p.Then(func(v any, err error) {
			if err != nil {
				out.Reject(err)
				return
			}
			values[i] = v
			left--
			if left == 0 {
				out.Resolve(values)
			}
		})
	}
	return out
}

// ── Tasks ──────────────────────────────────────────────────────

type task struct {
	wake  chan struct{}
	yield chan struct{} // back to whoever resumed this task
}

// resume hands the baton to t and waits until t yields it back.
func (l *Loop) resume(t *task) {
	prev := l.current
	l.current = t
	t.wake <- struct{}{}
	<-t.yield
	l.current = prev
}

// Async runs fn as an async function: synchronously until its first Await,
// then the caller continues. The promise settles with fn's result, or
// rejects with the error fn panicked with as a Throw.
func (l *Loop) Async(fn func() any) *Promise {
	p := l.NewPromise()
	t := &task{wake: make(chan struct{}), yield: make(chan struct{})}
	go func() {
		<-t.wake
		var (
			v   any
			err error
		)
		func() {
			defer func() {
				if r := recover(); r != nil {
					if th, ok := r.(thrown); ok {
						err = th.err
						return
					}
					stack := debug.Stack()
					if l.OnPanic != nil {
						l.OnPanic(r, stack)
					} else {
						fmt.Printf("ui task: panic: %v\n%s\n", r, stack)
					}
					err = fmt.Errorf("panic: %v", r)
				}
			}()
			v = fn()
		}()
		if err != nil {
			p.Reject(err)
		} else {
			p.Resolve(v)
		}
		t.yield <- struct{}{}
	}()
	l.resume(t)
	return p
}

// Go is `void asyncFn()`: Async with the result dropped.
func (l *Loop) Go(fn func()) {
	l.Async(func() any { fn(); return nil })
}

// Await parks the running task until p settles and returns its outcome.
// Like JS await, it always yields, even for a settled promise. It must be
// called from inside Async.
func (l *Loop) Await(p *Promise) (any, error) {
	t := l.current
	if t == nil {
		panic("loop: Await outside an async task")
	}
	p.Then(func(any, error) { l.resume(t) })
	t.yield <- struct{}{}
	<-t.wake
	return p.value, p.err
}

type thrown struct{ err error }

// Throw rejects the running task's promise with err, as `throw err` in an
// async function. Use it only where the TypeScript threw.
func Throw(err error) { panic(thrown{err}) }

// InTask reports whether code is running inside an async task.
func (l *Loop) InTask() bool { return l.current != nil }
