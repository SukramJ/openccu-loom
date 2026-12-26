// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"thingfabric.dev/go-fabric/diagreport"

	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/internal/store/matterendpoint"
)

// maxCompositionSections bounds the CCU sections of one composition
// report: a CCU that went away flips every bridged device's Reachable, and
// a report about a large bridge would otherwise carry one section per
// device. The endpoints with an identity or name concern come first.
const maxCompositionSections = 16

// maxSectionAvailability bounds the availability changes one section
// lists, the newest kept.
const maxSectionAvailability = 12

// The concerns that make an endpoint of a composition report one the CCU
// section explains, each the record's input to one of the module's
// composition codes.
const (
	concernUniqueID  = "unique-id"       // unique-id-changed
	concernReused    = "endpoint-reused" // endpoint-reused
	concernStaleUse  = "stale-use"       // stale-endpoint-use
	concernHostName  = "host-name"       // stale-name
	concernLabel     = "label-written"   // stale-name
	concernReachable = "reachable"       // reachable-flapping
)

// deviceHistoryReader reads what a central's recorder saw of a device
// (diagnosis.Reports.DeviceHistory).
type deviceHistoryReader interface {
	DeviceHistory(central, address string) (diagnosis.DeviceHistory, bool)
}

// matterCompositionSection is the daemon's source of the CCU sections in
// the Matter bridge's composition reports. The report names endpoints
// whose identity, name or reachability changed; per such endpoint the
// section names the CCU device behind it and what the daemon saw of that
// device — its renames, its replacement, its re-pairing and its
// availability with what moved it — which is the why the module cannot
// see.
type matterCompositionSection struct {
	history deviceHistoryReader
}

// affectedEndpoint is one endpoint of a composition report the section
// explains.
type affectedEndpoint struct {
	endpoint uint16
	key      string
	// previous is the host key the endpoint named before an
	// endpoint-reused change.
	previous  string
	concerns  []string
	reachable int
}

// source is the section source registered on each node for the
// composition kind.
func (s *matterCompositionSection) source(_ context.Context, r *diagreport.Report) []diagreport.Section {
	if r == nil || r.Composition == nil {
		return nil
	}
	affected := compositionAffected(r.Composition)
	shown := min(len(affected), maxCompositionSections)
	secs := make([]diagreport.Section, 0, shown)
	for i := range affected[:shown] {
		sec, ok := s.section(r, &affected[i])
		if !ok {
			continue
		}
		if len(secs) == 0 {
			sec.Attrs = append(sec.Attrs,
				diagreport.Attr{Key: "endpoints_affected", Value: strconv.Itoa(len(affected))},
				diagreport.Attr{Key: "endpoints_shown", Value: strconv.Itoa(shown)})
		}
		secs = append(secs, sec)
	}
	return secs
}

// compositionAffected collects the endpoints of b a composition code may
// concern, with the host key each was assembled from: the identity
// changes, the uses of a removed endpoint, the host's names and written
// labels, and the Reachable changes. Identity and name concerns come
// first, then the endpoints by their Reachable changes, most first.
func compositionAffected(b *diagreport.Composition) []affectedEndpoint {
	keys := map[uint16]string{}
	for i := range b.Endpoints {
		if e := &b.Endpoints[i]; e.Key != "" {
			keys[e.Endpoint] = e.Key
		}
	}
	// An endpoint removed meanwhile is only in the changes.
	for i := len(b.Changes) - 1; i >= 0; i-- {
		c := &b.Changes[i]
		for _, list := range [][]diagreport.CompEndpoint{c.After, c.Before} {
			for j := range list {
				if e := &list[j]; e.Key != "" {
					if _, ok := keys[e.Endpoint]; !ok {
						keys[e.Endpoint] = e.Key
					}
				}
			}
		}
	}
	byEP := map[uint16]*affectedEndpoint{}
	get := func(ep uint16) *affectedEndpoint {
		a, ok := byEP[ep]
		if !ok {
			a = &affectedEndpoint{endpoint: ep, key: keys[ep]}
			byEP[ep] = a
		}
		return a
	}
	note := func(a *affectedEndpoint, concern string) {
		if !slices.Contains(a.concerns, concern) {
			a.concerns = append(a.concerns, concern)
		}
	}
	for i := range b.Changes {
		for _, id := range b.Changes[i].Identity {
			a := get(id.Endpoint)
			switch id.Kind {
			case diagreport.IdentityReused:
				note(a, concernReused)
				a.previous = id.Before
				if id.After != "" {
					a.key = id.After
				}
			case diagreport.IdentityUniqueID:
				note(a, concernUniqueID)
			}
		}
	}
	for i := range b.Uses {
		if u := &b.Uses[i]; u.Removed {
			note(get(u.Endpoint), concernStaleUse)
		}
	}
	for i := range b.Events {
		e := &b.Events[i]
		switch e.Kind {
		case diagreport.CompHostName:
			if !e.OK {
				note(get(e.Endpoint), concernHostName)
			}
		case diagreport.CompLabelWritten:
			note(get(e.Endpoint), concernLabel)
		case diagreport.CompReachable:
			a := get(e.Endpoint)
			note(a, concernReachable)
			a.reachable++
		}
	}
	out := make([]affectedEndpoint, 0, len(byEP))
	for _, a := range byEP {
		if a.key != "" {
			out = append(out, *a)
		}
	}
	rank := func(a *affectedEndpoint) int {
		if len(a.concerns) == 1 && a.concerns[0] == concernReachable {
			return 1
		}
		return 0
	}
	slices.SortFunc(out, func(x, y affectedEndpoint) int {
		return cmp.Or(cmp.Compare(rank(&x), rank(&y)), cmp.Compare(y.reachable, x.reachable), cmp.Compare(x.endpoint, y.endpoint))
	})
	return out
}

// section renders one affected endpoint; false when its key names no CCU
// device.
func (s *matterCompositionSection) section(r *diagreport.Report, a *affectedEndpoint) (diagreport.Section, bool) {
	key, ok := matterendpoint.DecodeSourceKey(a.key).(matterendpoint.SourceKey)
	if !ok {
		return diagreport.Section{}, false
	}
	attrs := []diagreport.Attr{
		{Key: "endpoint", Value: strconv.Itoa(int(a.endpoint))},
		{Key: "kind", Value: strings.Join(a.concerns, ",")},
		{Key: "central", Value: key.CentralName},
		{Key: "device", Value: key.DeviceAddress},
		{Key: "channel", Value: strconv.Itoa(key.ChannelNo)},
	}
	h, known := s.history.DeviceHistory(key.CentralName, key.DeviceAddress)
	attrs = append(attrs, deviceAttrs("", &h, known)...)
	if a.previous != "" {
		if prev, ok := matterendpoint.DecodeSourceKey(a.previous).(matterendpoint.SourceKey); ok {
			attrs = append(attrs,
				diagreport.Attr{Key: "previous.central", Value: prev.CentralName},
				diagreport.Attr{Key: "previous.device", Value: prev.DeviceAddress},
				diagreport.Attr{Key: "previous.channel", Value: strconv.Itoa(prev.ChannelNo)})
			ph, pknown := s.history.DeviceHistory(prev.CentralName, prev.DeviceAddress)
			attrs = append(attrs, deviceAttrs("previous.", &ph, pknown)...)
		}
	}
	if known {
		attrs = append(attrs, historyAttrs(&h, r.Start.Add(-matterCommandSlack), r.End)...)
	}
	return diagreport.Section{Source: matterSectionSource, Title: matterSectionTitle, Attrs: attrs}, true
}

// deviceAttrs names the device as the daemon knows it, its keys under
// prefix.
func deviceAttrs(prefix string, h *diagnosis.DeviceHistory, known bool) []diagreport.Attr {
	if !known {
		return []diagreport.Attr{{Key: prefix + "known", Value: "false"}}
	}
	var attrs []diagreport.Attr
	if h.Model != "" {
		attrs = append(attrs, diagreport.Attr{Key: prefix + "model", Value: h.Model})
	}
	if h.Name != "" {
		attrs = append(attrs, diagreport.Attr{Key: prefix + "name", Value: h.Name})
	}
	return append(attrs, diagreport.Attr{Key: prefix + "present", Value: strconv.FormatBool(h.Present)})
}

// historyAttrs renders the device's history: the newest entry of each
// kind other than availability, whenever it was, and the availability
// changes between from and to, the newest maxSectionAvailability of them.
// Each entry is a group history.<n>, oldest first; its time is how long
// before to it happened, so the public variant keeps it.
func historyAttrs(h *diagnosis.DeviceHistory, from, to time.Time) []diagreport.Attr {
	newest := map[diagnosis.HistoryKind]int{}
	var avail []int
	for i := range h.Entries {
		e := &h.Entries[i]
		if e.Kind != diagnosis.HistoryAvailability {
			newest[e.Kind] = i
			continue
		}
		if !e.At.Before(from) && !e.At.After(to) {
			avail = append(avail, i)
		}
	}
	picked := make([]int, 0, len(newest)+maxSectionAvailability)
	for _, i := range newest {
		picked = append(picked, i)
	}
	attrs := []diagreport.Attr{{Key: "availability_changes", Value: strconv.Itoa(len(avail))}}
	if len(avail) > maxSectionAvailability {
		avail = avail[len(avail)-maxSectionAvailability:]
	}
	picked = append(picked, avail...)
	slices.Sort(picked)
	if h.Dropped > 0 {
		attrs = append(attrs, diagreport.Attr{Key: "history_dropped", Value: strconv.Itoa(h.Dropped)})
	}
	for n, i := range picked {
		attrs = append(attrs, historyEntryAttrs("history."+strconv.Itoa(n)+".", &h.Entries[i], to)...)
	}
	return attrs
}

// historyEntryAttrs renders one entry under prefix. The keys are the
// ones the public variant classifies: names and devices are hashed, the
// event, state, reason, direction and model stay.
func historyEntryAttrs(prefix string, e *diagnosis.HistoryEntry, to time.Time) []diagreport.Attr {
	ago := max(to.Sub(e.At), 0).Round(time.Second)
	attrs := []diagreport.Attr{
		{Key: prefix + "event", Value: string(e.Kind)},
		{Key: prefix + "ago", Value: ago.String()},
	}
	switch e.Kind {
	case diagnosis.HistoryRenamed:
		attrs = append(attrs,
			diagreport.Attr{Key: prefix + "name", Value: e.Name},
			diagreport.Attr{Key: prefix + "previous_name", Value: e.PreviousName})
	case diagnosis.HistoryReplaced:
		dir := "to"
		if e.Replacement {
			dir = "from"
		}
		attrs = append(attrs,
			diagreport.Attr{Key: prefix + "direction", Value: dir},
			diagreport.Attr{Key: prefix + "device", Value: e.Other})
		if e.OtherModel != "" {
			attrs = append(attrs, diagreport.Attr{Key: prefix + "model", Value: e.OtherModel})
		}
	case diagnosis.HistoryAvailability:
		state := "unreachable"
		if e.Available {
			state = "reachable"
		}
		attrs = append(attrs, diagreport.Attr{Key: prefix + "state", Value: state})
		if e.Cause != "" {
			attrs = append(attrs, diagreport.Attr{Key: prefix + "reason", Value: string(e.Cause)})
		}
	case diagnosis.HistoryCreated, diagnosis.HistoryRemoved, diagnosis.HistoryReadded:
	}
	return attrs
}
