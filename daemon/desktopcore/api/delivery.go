package api

import (
	"context"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
)

// delivery follows one request through every transport it is tried on, so that its caller knows whether the hub
// can have got it.
type delivery struct {
	silent atomic.Int32 // transports that were given it and haven't said they look for a connection
	sent   atomic.Bool  // one of them had a connection to write it to
}

type deliveryKey struct{}

func (d *delivery) follow(ctx context.Context) context.Context {
	return context.WithValue(ctx, deliveryKey{}, d)
}

func (d *delivery) neverSent() bool { return d.silent.Load() == 0 && !d.sent.Load() }

// handOver is the context to give a transport with a request whose delivery is followed.
func handOver(ctx context.Context) context.Context {
	d, ok := ctx.Value(deliveryKey{}).(*delivery)
	if !ok {
		return ctx
	}
	d.silent.Add(1)
	var looks sync.Once
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn: func(string) { looks.Do(func() { d.silent.Add(-1) }) },
		GotConn: func(httptrace.GotConnInfo) { d.sent.Store(true) },
	})
}
