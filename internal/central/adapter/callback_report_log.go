// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"log/slog"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// One request can carry any number of reports, and each has its log line. The
// burst holds the reports of a firmware delivery, one per device.
const (
	reportLogBurst = 200
	reportLogEvery = time.Second
)

// reportLog bounds how many lines of one kind the callbacks write. The next
// line of that kind says how many were left out. The zero value is ready.
type reportLog struct {
	mu    sync.Mutex
	kinds map[string]*reportKind
}

type reportKind struct {
	limit   *rate.Limiter
	leftOut int
}

// admit reports whether a line of kind may be written, and how many before it
// were not. kind is a name from the code, so the map stays small.
func (l *reportLog) admit(kind string) (ok bool, leftOut int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := l.kinds[kind]
	if k == nil {
		if l.kinds == nil {
			l.kinds = map[string]*reportKind{}
		}
		k = &reportKind{limit: rate.NewLimiter(rate.Every(reportLogEvery), reportLogBurst)}
		l.kinds[kind] = k
	}
	if !k.limit.Allow() {
		k.leftOut++
		return false, 0
	}
	leftOut, k.leftOut = k.leftOut, 0
	return true, leftOut
}

// logReport logs what the CCU reported, within the limits of [reportLog].
func (h *CallbackHandlers) logReport(level slog.Level, msg string, args ...any) {
	ok, leftOut := h.reports.admit(msg)
	if !ok {
		return
	}
	if leftOut > 0 {
		args = append(args, slog.Int("left_out", leftOut))
	}
	if level >= slog.LevelWarn {
		h.logger.Warn(msg, args...)
		return
	}
	h.logger.Info(msg, args...)
}
