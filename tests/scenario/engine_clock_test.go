// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package scenario

import (
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
)

// engineTickTimeout bounds the hand-over of an injected tick to the
// subscription engine's run loop. The loop only starts the reports of a
// tick, so a tick it does not take within this has a stopped engine.
const engineTickTimeout = 5 * time.Second

// scenarioEngineClock is the subscription engine's time source
// (subscription.Config.Clock): the system clock, except that the engine's
// one ticker also delivers the moments the scenario injects through
// [scenarioEngineClock.tickAt]. go-fabric's manager offers no tick entry of
// its own; the engine's own loop is the only path to a tick, so a scenario
// drives the production loop instead of a test surface. Without
// manualOnly the ticker also fires on the wall clock at the engine's
// interval, as the production ticker does; with it only injected ticks
// arrive (engine_manual_only).
type scenarioEngineClock struct {
	clock.System
	manualOnly bool
	ticks      chan time.Time
}

func newScenarioEngineClock(manualOnly bool) *scenarioEngineClock {
	return &scenarioEngineClock{manualOnly: manualOnly, ticks: make(chan time.Time)}
}

// NewTicker implements clock.Clock for the engine's report sweeper.
func (c *scenarioEngineClock) NewTicker(d time.Duration) clock.Ticker {
	tk := &scenarioEngineTicker{out: c.ticks, done: make(chan struct{})}
	if !c.manualOnly {
		tk.wall = time.NewTicker(d)
		go tk.forward()
	}
	return tk
}

// tickAt hands the engine a tick at now and returns once its run loop took
// it, so the reports the tick is due for have started. The send is
// unbuffered and waits: unlike a ticker's dropping send, an injected tick
// is never lost to a busy loop.
func (c *scenarioEngineClock) tickAt(tb testing.TB, now time.Time) {
	tb.Helper()
	timer := time.NewTimer(engineTickTimeout)
	defer timer.Stop()
	select {
	case c.ticks <- now:
	case <-timer.C:
		tb.Fatalf("scenario: the subscription engine took no tick within %v — is it started?", engineTickTimeout)
	}
}

// scenarioEngineTicker is the engine's ticker: the injected ticks, and the
// wall-clock ones when it has a wall ticker.
type scenarioEngineTicker struct {
	out      chan time.Time
	wall     *time.Ticker
	done     chan struct{}
	stopOnce sync.Once
}

// forward passes the wall ticker's ticks on until Stop.
func (t *scenarioEngineTicker) forward() {
	for {
		select {
		case <-t.done:
			return
		case now := <-t.wall.C:
			select {
			case t.out <- now:
			case <-t.done:
				return
			}
		}
	}
}

func (t *scenarioEngineTicker) C() <-chan time.Time { return t.out }

func (t *scenarioEngineTicker) Stop() {
	t.stopOnce.Do(func() {
		close(t.done)
		if t.wall != nil {
			t.wall.Stop()
		}
	})
}

func (t *scenarioEngineTicker) Reset(d time.Duration) {
	if t.wall != nil {
		t.wall.Reset(d)
	}
}
