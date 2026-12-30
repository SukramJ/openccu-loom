// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmlog

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// DefaultLiveLogCapacity is the number of most-recent records the
// [LiveLog] ring retains for backfill and download. ~5 000 records is a
// few MB of JSON — enough to seed a freshly opened log viewer with
// recent context without holding a whole session in memory.
const DefaultLiveLogCapacity = 5000

// maxLiveLogBytes bounds what the retained records hold together. A record
// can repeat text the daemon was sent, so their number alone bounds nothing.
const maxLiveLogBytes = 16 << 20

// maxLiveLogText is how much of one text the ring and its subscribers get.
// Stack traces fit.
const maxLiveLogText = 64 << 10

// defaultLiveSubscriberBuffer is the per-subscriber channel depth. A
// subscriber that falls this far behind has records dropped (it resumes
// via Seq) rather than blocking the logging path.
const defaultLiveSubscriberBuffer = 256

// LogRecord is one structured log line in the [LiveLog] ring. Seq is a
// process-monotonic cursor the log viewer uses to resume a stream
// without gaps or duplicates (it maps onto the SSE Last-Event-ID).
type LogRecord struct {
	Seq    uint64         `json:"seq"`
	Time   time.Time      `json:"time"`
	Level  string         `json:"level"`
	Logger string         `json:"logger,omitempty"`
	Msg    string         `json:"msg"`
	Attrs  map[string]any `json:"attrs,omitempty"`

	// lvl is the numeric level kept for server-side min-level
	// filtering. It is unexported and never serialises.
	lvl slog.Level
	// size is about how many bytes of text the record holds.
	size int
}

// liveSubscriber is one attached live-stream consumer.
type liveSubscriber struct {
	ch       chan LogRecord
	minLevel slog.Level
}

// LiveLog is an always-on ring buffer of the most recent structured log
// records plus a fan-out to live-stream subscribers. A [TeeHandler]
// feeds it every record; the diagnostics log endpoints read the ring
// (backfill / download) and subscribe to it (SSE tail).
//
// All exported methods are safe for concurrent use.
type LiveLog struct {
	mu    sync.RWMutex
	ring  []LogRecord
	cap   int
	next  int    // next write index into ring
	count int    // retained records, the newest of them before next
	bytes int    // their size together
	seq   uint64 // last assigned sequence number

	subs   map[uint64]*liveSubscriber
	nextID uint64
}

// NewLiveLog allocates a ring with the supplied capacity. A capacity
// <= 0 uses [DefaultLiveLogCapacity].
func NewLiveLog(capacity int) *LiveLog {
	if capacity <= 0 {
		capacity = DefaultLiveLogCapacity
	}
	return &LiveLog{
		ring: make([]LogRecord, capacity),
		cap:  capacity,
		subs: make(map[uint64]*liveSubscriber),
	}
}

// record ingests one slog.Record: it assigns a sequence number, stores
// the record in the ring (evicting the oldest when it is full or holds
// more than [maxLiveLogBytes]) and fans it out
// to every subscriber whose min-level admits it. Delivery is
// send-or-drop so one stalled consumer can never block logging. bound
// carries the handler-bound attributes (e.g. central / interface) that
// do not appear on the raw slog.Record.
func (l *LiveLog) record(r slog.Record, bound []slog.Attr) {
	if l == nil {
		return
	}
	rec := buildLogRecord(r, bound)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	rec.Seq = l.seq
	for l.count > 0 && (l.count == l.cap || l.bytes+rec.size > maxLiveLogBytes) {
		oldest := l.oldestLocked()
		l.bytes -= l.ring[oldest].size
		l.ring[oldest] = LogRecord{}
		l.count--
	}
	l.ring[l.next] = rec
	l.next = (l.next + 1) % l.cap
	l.count++
	l.bytes += rec.size
	for _, s := range l.subs {
		if rec.lvl < s.minLevel {
			continue
		}
		// Non-blocking send under the lock is safe: the default arm
		// never blocks, so Subscribe / Unsubscribe (same lock) stay
		// responsive even under a flood.
		select {
		case s.ch <- rec:
		default:
		}
	}
}

// buildLogRecord converts a slog.Record (plus the handler-bound attrs)
// into a [LogRecord]. The well-known "logger" attribute is promoted to
// its own field; everything else lands in Attrs.
func buildLogRecord(r slog.Record, bound []slog.Attr) LogRecord {
	rec := LogRecord{
		Time:  r.Time.UTC(),
		Level: strings.ToLower(r.Level.String()),
		Msg:   r.Message,
		lvl:   r.Level,
	}
	msg, n := boundText(rec.Msg)
	rec.Msg, rec.size = fmt.Sprint(msg), n
	attrs := make(map[string]any, len(bound)+r.NumAttrs())
	add := func(a slog.Attr) {
		if a.Key == "logger" && a.Value.Kind() == slog.KindString {
			rec.Logger = a.Value.String()
			return
		}
		v, n := boundText(attrValue(a.Value))
		attrs[a.Key] = v
		rec.size += len(a.Key) + n
	}
	for _, a := range bound {
		add(a)
	}
	r.Attrs(func(a slog.Attr) bool {
		add(a)
		return true
	})
	if len(attrs) > 0 {
		rec.Attrs = attrs
	}
	return rec
}

// oldestLocked is the index of the oldest retained record.
func (l *LiveLog) oldestLocked() int { return (l.next - l.count + l.cap) % l.cap }

// boundText cuts every text in v to [maxLiveLogText] and returns the size of
// what is left. v is any because it is what [attrValue] made of an attribute.
func boundText(v any) (bounded any, size int) {
	switch v := v.(type) {
	case string:
		if len(v) > maxLiveLogText {
			v = strings.ToValidUTF8(v[:maxLiveLogText], "") + "…"
		}
		return v, len(v)
	case map[string]any:
		// A copy, because it may be the caller's own.
		out := make(map[string]any, len(v))
		for k, inner := range v {
			b, n := boundText(inner)
			out[k] = b
			size += len(k) + n
		}
		return out, size
	case nil, bool, int64, uint64, float64:
		return v, 8
	default:
		// Of any other shape: kept as it is while its text is small.
		text := fmt.Sprint(v)
		if len(text) <= maxLiveLogText {
			return v, len(text)
		}
		return boundText(text)
	}
}

// orderedLocked returns the ring contents oldest-first. The caller holds
// at least the read lock.
func (l *LiveLog) orderedLocked() []LogRecord {
	out := make([]LogRecord, 0, l.count)
	oldest := l.oldestLocked()
	if end := oldest + l.count; end <= l.cap {
		return append(out, l.ring[oldest:end]...)
	}
	out = append(out, l.ring[oldest:]...)
	return append(out, l.ring[:l.next]...)
}

// Snapshot returns the most recent records at or above minLevel,
// oldest-first. A limit <= 0 returns the whole (filtered) ring.
func (l *LiveLog) Snapshot(limit int, minLevel slog.Level) []LogRecord {
	l.mu.RLock()
	defer l.mu.RUnlock()
	all := l.orderedLocked()
	if minLevel > slog.LevelDebug {
		filtered := make([]LogRecord, 0, len(all))
		for _, rec := range all {
			if rec.lvl >= minLevel {
				filtered = append(filtered, rec)
			}
		}
		all = filtered
	}
	if limit > 0 && len(all) > limit {
		all = all[len(all)-limit:]
	}
	out := make([]LogRecord, len(all))
	copy(out, all)
	return out
}

// Since returns every retained record with Seq > seq at or above
// minLevel, oldest-first. Used to backfill a resuming stream without
// duplicating what the client already holds.
func (l *LiveLog) Since(seq uint64, minLevel slog.Level) []LogRecord {
	l.mu.RLock()
	defer l.mu.RUnlock()
	all := l.orderedLocked()
	out := make([]LogRecord, 0, len(all))
	for _, rec := range all {
		if rec.Seq <= seq || rec.lvl < minLevel {
			continue
		}
		out = append(out, rec)
	}
	return out
}

// LastSeq returns the sequence number of the most recently recorded
// line (0 when nothing has been logged yet).
func (l *LiveLog) LastSeq() uint64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.seq
}

// Subscribe registers a live consumer that receives every subsequent
// record at or above minLevel on the returned channel. The channel is
// buffered; a consumer that falls behind has records dropped (it
// resumes via Seq). The returned cancel detaches the subscriber and
// closes the channel; it is safe to call exactly once.
func (l *LiveLog) Subscribe(minLevel slog.Level) (events <-chan LogRecord, cancel func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.nextID++
	id := l.nextID
	sub := &liveSubscriber{
		ch:       make(chan LogRecord, defaultLiveSubscriberBuffer),
		minLevel: minLevel,
	}
	l.subs[id] = sub
	cancel = func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if _, ok := l.subs[id]; ok {
			delete(l.subs, id)
			close(sub.ch)
		}
	}
	return sub.ch, cancel
}

// Subscribers reports the number of attached live consumers. Intended
// for metrics / tests.
func (l *LiveLog) Subscribers() int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return len(l.subs)
}
