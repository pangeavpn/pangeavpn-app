// Package bridge is the native app's stand-in for Electron IPC between the
// main process and the renderer. The main-process port registers a handler
// for each channel, as ipcMain.handle did. The UI presenter invokes
// channels and listens for pushes, as preload.ts's ipcRenderer.invoke and
// ipcRenderer.on did. Channel names and payload shapes are unchanged, so
// the mock bridge, the real main process and every shell speak the
// renderer's protocol.
//
// Payloads cross as JSON, which is how structured clone treated the plain
// objects these channels carry: undefined members vanish, and
// functions and class instances never crossed.
package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
)

// Handler answers one invoke. args are the arguments the caller passed,
// each still JSON. A nil result is sent as undefined (JSON null). An error
// rejects the caller's promise.
type Handler func(ctx context.Context, args []json.RawMessage) (any, error)

// RemoteError is a rejected invoke, worded as Electron's renderer saw it:
// "Error invoking remote method 'ch': Error: msg". Name is the thrown
// error's class name where it was not plain Error ("TypeError: msg").
type RemoteError struct {
	Channel string
	Message string
	Name    string
}

func (e *RemoteError) Error() string {
	name := e.Name
	if name == "" {
		name = "Error"
	}
	return fmt.Sprintf("Error invoking remote method '%s': %s: %s", e.Channel, name, e.Message)
}

// Bus carries invokes to handlers and pushes to listeners. The zero value
// is not usable; call NewBus.
type Bus struct {
	mu        sync.RWMutex
	handlers  map[string]Handler
	listeners map[string][]*listener
	taps      []func(channel string, payload json.RawMessage)
}

type listener struct{ fn func(json.RawMessage) }

// NewBus returns an empty bus.
func NewBus() *Bus {
	return &Bus{handlers: map[string]Handler{}, listeners: map[string][]*listener{}}
}

// Handle registers the handler for channel. Like ipcMain.handle, a second
// handler for the same channel is an error.
func (b *Bus) Handle(channel string, h Handler) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, dup := b.handlers[channel]; dup {
		return fmt.Errorf("Attempted to register a second handler for '%s'", channel)
	}
	b.handlers[channel] = h
	return nil
}

// MustHandle is Handle for registration code that cannot recover from a duplicate.
func (b *Bus) MustHandle(channel string, h Handler) {
	if err := b.Handle(channel, h); err != nil {
		panic(err)
	}
}

// RemoveHandler drops channel's handler, as ipcMain.removeHandler.
func (b *Bus) RemoveHandler(channel string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.handlers, channel)
}

// Invoke calls channel's handler with args, each marshalled to JSON first,
// and returns the result as JSON. A missing handler or a handler error
// comes back as a *RemoteError.
func (b *Bus) Invoke(ctx context.Context, channel string, args ...any) (json.RawMessage, error) {
	raw := make([]json.RawMessage, len(args))
	for i, a := range args {
		data, err := json.Marshal(a)
		if err != nil {
			return nil, fmt.Errorf("bridge: %s argument %d: %w", channel, i, err)
		}
		raw[i] = data
	}
	return b.InvokeRaw(ctx, channel, raw)
}

// InvokeRaw is Invoke with arguments that are already JSON.
func (b *Bus) InvokeRaw(ctx context.Context, channel string, args []json.RawMessage) (json.RawMessage, error) {
	b.mu.RLock()
	h := b.handlers[channel]
	b.mu.RUnlock()
	if h == nil {
		return nil, &RemoteError{Channel: channel, Message: fmt.Sprintf("No handler registered for '%s'", channel)}
	}
	result, err := h(ctx, args)
	if err != nil {
		if re, ok := err.(*RemoteError); ok {
			return nil, re
		}
		return nil, &RemoteError{Channel: channel, Message: err.Error()}
	}
	if raw, ok := result.(json.RawMessage); ok {
		if raw == nil {
			return json.RawMessage("null"), nil
		}
		return raw, nil
	}
	data, err := json.Marshal(result)
	if err != nil {
		return nil, &RemoteError{Channel: channel, Message: "An object could not be cloned."}
	}
	return data, nil
}

// InvokeInto is Invoke that decodes the result into out.
func (b *Bus) InvokeInto(ctx context.Context, out any, channel string, args ...any) error {
	raw, err := b.Invoke(ctx, channel, args...)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// Send pushes payload to every listener on channel, as webContents.send.
// Listeners run synchronously in subscription order.
func (b *Bus) Send(channel string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("bridge: %s payload: %w", channel, err)
	}
	b.mu.RLock()
	ls := slices.Clone(b.listeners[channel])
	taps := slices.Clone(b.taps)
	b.mu.RUnlock()
	for _, l := range ls {
		l.fn(data)
	}
	for _, tap := range taps {
		tap(channel, data)
	}
	return nil
}

// Tap sees every push on every channel, after the channel's own listeners.
// The core uses it to forward pushes to a front end's event queue.
func (b *Bus) Tap(fn func(channel string, payload json.RawMessage)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.taps = append(b.taps, fn)
}

// On subscribes fn to channel's pushes and returns the unsubscribe, as the
// preload's onX helpers did. Subscribing the same function twice gives two
// subscriptions, each removed by its own unsubscribe.
func (b *Bus) On(channel string, fn func(payload json.RawMessage)) (unsubscribe func()) {
	l := &listener{fn: fn}
	b.mu.Lock()
	b.listeners[channel] = append(b.listeners[channel], l)
	b.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			ls := b.listeners[channel]
			for i, x := range ls {
				if x == l {
					b.listeners[channel] = append(ls[:i:i], ls[i+1:]...)
					break
				}
			}
		})
	}
}

// Handled reports whether channel has a handler.
func (b *Bus) Handled(channel string) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.handlers[channel] != nil
}
