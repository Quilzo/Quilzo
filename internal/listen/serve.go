// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package listen

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

// Serve runs a server under these limits until the process is asked to stop,
// then lets what is in flight finish.
//
// Interrupt and SIGTERM, because those are what a terminal and a service
// manager send. A second signal is not caught, so an operator who has waited
// long enough can still stop waiting.
func (l Limits) Serve(srv *http.Server) error {
	l.Apply(srv)
	stopping := make(chan struct{})
	srv.BaseContext = func(net.Listener) context.Context {
		return context.WithValue(context.Background(), stoppingKey{}, (<-chan struct{})(stopping))
	}
	srv.RegisterOnShutdown(sync.OnceFunc(func() { close(stopping) }))

	ln, err := l.Listener, error(nil)
	if ln == nil {
		if ln, err = net.Listen("tcp", srv.Addr); err != nil {
			return err
		}
	}
	if l.MaxConns > 0 {
		ln = Cap(ln, l.MaxConns)
	}
	if l.PerSource > 0 {
		// Outside the cap, so a connection refused here gives back the
		// slot the cap took for it at once.
		ln = PerSource(ln, l.PerSource, l.Shared)
	}

	ctx, stop := signal.NotifyContext(context.Background(),
		syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errs := make(chan error, 1)
	go func() {
		err := srv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errs <- err
	}()

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
	case <-l.Stop:
	}
	// Stop listening for the signal before draining, so a second one
	// reaches the default handler and kills the process. An operator
	// pressing Ctrl-C twice means it.
	stop()
	if err := drain(srv, l.Drain); err != nil {
		return err
	}
	return <-errs
}

// drain lets what is in flight finish, and stops waiting if it will not.
func drain(srv *http.Server, within time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		// The drain ran out. Close what is left rather than returning with
		// connections still open: the caller is about to exit, and a
		// half-closed socket outlives it and keeps the port.
		_ = srv.Close()
		return err
	}
	return nil
}
