package routes

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/styxworks/charon/backend/internal/dbmaint"
)

// The start-up template check waits behind the maintenance gate like the uptime goroutines, and WaitBackground
// still covers it.
func TestStartNotificationTemplateCheck_WaitsForTheGate(t *testing.T) {
	var runs atomic.Int32
	check := func(context.Context) { runs.Add(1) }

	gate := dbmaint.NewGate()
	gate.MarkPlanned()
	background := new(sync.WaitGroup)
	startNotificationTemplateCheck(context.Background(), gate, background, check)

	time.Sleep(40 * time.Millisecond)
	assert.Zero(t, runs.Load(), "the check does not run while maintenance is planned")

	gate.Release()
	waited := make(chan struct{})
	go func() { background.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(time.Second):
		t.Fatal("the check was not tracked by the background wait group")
	}
	assert.Equal(t, int32(1), runs.Load(), "the check runs once the gate is released")
}

func TestStartNotificationTemplateCheck_NeverRunsWhenTheContextEndsFirst(t *testing.T) {
	var runs atomic.Int32
	gate := dbmaint.NewGate()
	gate.MarkPlanned()
	ctx, cancel := context.WithCancel(context.Background())
	background := new(sync.WaitGroup)

	startNotificationTemplateCheck(ctx, gate, background, func(context.Context) { runs.Add(1) })
	cancel()

	waited := make(chan struct{})
	go func() { background.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(time.Second):
		t.Fatal("shutdown did not finish while the check was deferred")
	}
	assert.Zero(t, runs.Load())
}
