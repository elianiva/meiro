package main

import (
	"context"
	"sync/atomic"
	"time"
)

type task struct {
	_      noCopy
	gen    uint64
	cancel context.CancelFunc
}

var generation atomic.Uint64

func (t *task) stop() {
	t.gen = generation.Add(1)
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
}

func (t *task) busy() bool { return t.cancel != nil }

const noTimeout time.Duration = 0

func startTask[T any](a *app, t *task, timeout time.Duration, work func(ctx context.Context) (T, error), apply func(T, error)) {
	t.stop()
	var ctx context.Context
	var cancel context.CancelFunc
	if timeout == noTimeout {
		ctx, cancel = context.WithCancel(context.Background())
	} else {
		ctx, cancel = context.WithTimeout(context.Background(), timeout)
	}
	t.cancel = cancel
	gen := t.gen
	a.run(func() {
		result, err := work(ctx)
		a.update(func() {
			if t.gen != gen {
				return
			}
			cancel()
			t.cancel = nil
			apply(result, err)
		})
	})
}

func spawn[T any](a *app, work func() T, apply func(T)) {
	a.run(func() {
		result := work()
		a.update(func() { apply(result) })
	})
}

func spawnTimeout[T any](a *app, timeout time.Duration, work func(ctx context.Context) T, apply func(T)) {
	spawn(a, func() T {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		return work(ctx)
	}, apply)
}

type noCopy struct{}

func (*noCopy) Lock()   {}
func (*noCopy) Unlock() {}
