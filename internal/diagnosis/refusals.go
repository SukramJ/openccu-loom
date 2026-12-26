// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"cmp"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmapi"
)

// refusalLogSize bounds the refusals the log keeps. A peer that retries or
// a scan of the callback port refuses once per connection, so the log
// keeps the newest ones and a report says when the window reaches past
// them.
const refusalLogSize = 256

// refusal is one connection the allowed callback sources refused.
type refusal struct {
	listener string
	peer     netip.Addr
	at       time.Time
}

// RefusalLog keeps the newest connections the callback receiver's allowed
// sources refused, daemon-wide: the listeners are shared by every central
// and close a refused connection before a byte names its central. It is
// evidence beside the diagnoses, never a signal of one: the allow-list is
// built from the CCU hosts themselves, so a refused peer is a CCU sending
// from another address, another host on the network, or a scan, and the
// log cannot tell which. It is safe for concurrent use; [RefusalLog.Record]
// takes one short lock and never blocks the accepting listener longer.
type RefusalLog struct {
	mu   sync.Mutex
	ring [refusalLogSize]refusal
	next int
	full bool
}

// NewRefusalLog returns an empty log.
func NewRefusalLog() *RefusalLog { return &RefusalLog{} }

// Record files one refused connection on listener (`xmlrpc` or `binrpc`)
// from peer at time at. A nil log records nothing.
func (l *RefusalLog) Record(listener string, peer netip.Addr, at time.Time) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.ring[l.next] = refusal{listener: listener, peer: peer.Unmap(), at: at}
	l.next = (l.next + 1) % refusalLogSize
	if l.next == 0 {
		l.full = true
	}
	l.mu.Unlock()
}

// refusalsIn aggregates the refusals in [start, end] per listener and peer,
// newest peer first. truncated reports that the log no longer reaches back
// to start, so the counts are lower bounds.
func (l *RefusalLog) refusalsIn(start, end time.Time) (byListener map[string][]hmapi.ReportRefusedPeer, total int, truncated bool) {
	if l == nil {
		return nil, 0, false
	}
	l.mu.Lock()
	entries := make([]refusal, 0, refusalLogSize)
	if l.full {
		entries = append(entries, l.ring[l.next:]...)
	}
	entries = append(entries, l.ring[:l.next]...)
	l.mu.Unlock()

	if l.full && len(entries) > 0 && entries[0].at.After(start) {
		truncated = true
	}
	type key struct {
		listener string
		peer     netip.Addr
	}
	agg := map[key]*hmapi.ReportRefusedPeer{}
	for _, e := range entries {
		if e.at.Before(start) || e.at.After(end) {
			continue
		}
		total++
		k := key{e.listener, e.peer}
		p := agg[k]
		if p == nil {
			p = &hmapi.ReportRefusedPeer{}
			if e.peer.IsValid() {
				p.Peer = e.peer.String()
			}
			agg[k] = p
		}
		p.Count++
		if e.at.After(p.Last) {
			p.Last = e.at
		}
	}
	if total == 0 {
		return nil, 0, truncated
	}
	byListener = map[string][]hmapi.ReportRefusedPeer{}
	for k, p := range agg {
		byListener[k.listener] = append(byListener[k.listener], *p)
	}
	for _, ps := range byListener {
		slices.SortFunc(ps, func(a, b hmapi.ReportRefusedPeer) int {
			return cmp.Or(b.Last.Compare(a.Last), cmp.Compare(a.Peer, b.Peer))
		})
	}
	return byListener, total, truncated
}
