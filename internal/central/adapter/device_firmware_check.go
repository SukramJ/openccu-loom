// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/devicefirmware"
	"github.com/SukramJ/openccu-loom/internal/warnings"
)

// firmwareCheckPeriod is the least time between two requests to eQ-3 for one
// central, a failed one included.
const firmwareCheckPeriod = 24 * time.Hour

// FirmwareCheckStore persists the last check of a central. The production
// implementation is sqlite.DeviceFirmwareCheckStore.
type FirmwareCheckStore interface {
	Load(ctx context.Context, centralName string) (at time.Time, releasesJSON string, err error)
	Save(ctx context.Context, centralName string, at time.Time, releasesJSON string) error
}

// firmwareCheckState is what the last check of one central found.
type firmwareCheckState struct {
	at       time.Time
	releases []devicefirmware.Release
	// files are the files the CCU stores; filesKnown is false until they
	// were read, and nothing is reported before.
	files      []devicefirmware.File
	filesKnown bool
}

// FirmwareCheck asks eQ-3 once a day for device firmware newer than what the
// devices of a central run, while the operator has it switched on, and
// reports what the CCU does not store yet as [warnings.FirmwareSource].
type FirmwareCheck struct {
	registry *central.Registry
	store    FirmwareCheckStore
	enabled  func(context.Context) bool
	now      func() time.Time

	mu     sync.Mutex
	states map[string]*firmwareCheckState
}

// NewFirmwareCheck returns a check over the registry's centrals. enabled is
// asked on every use, so a saved switch applies at once.
func NewFirmwareCheck(r *central.Registry, store FirmwareCheckStore, enabled func(context.Context) bool) *FirmwareCheck {
	return &FirmwareCheck{
		registry: r, store: store, enabled: enabled, now: time.Now,
		states: map[string]*firmwareCheckState{},
	}
}

// Run does what is due for one central: ask eQ-3 when the last request is a
// day old, or read the CCU's files when an earlier answer waits for them.
// Anything else costs nothing, so it may run often.
func (c *FirmwareCheck) Run(ctx context.Context, centralName string) error {
	if !c.enabled(ctx) {
		return nil
	}
	unit, ok := c.registry.Get(centralName)
	if !ok || unit == nil {
		return nil
	}
	port := unit.SystemServices().FirmwareFiles
	if port == nil {
		return nil
	}
	st, err := c.state(ctx, centralName)
	if err != nil {
		return err
	}
	if age := c.now().Sub(st.at); age >= firmwareCheckPeriod || age < 0 {
		return c.ask(ctx, unit, port)
	}
	if len(st.releases) == 0 || st.filesKnown {
		return nil
	}
	files, err := port.List(ctx)
	if err != nil {
		return ignoreUnsupported(err)
	}
	c.update(centralName, func(s *firmwareCheckState) { s.files, s.filesKnown = files, true })
	return nil
}

// ask searches at eQ-3 and keeps the answer. A failed request counts as the
// day's one; a CCU that did not answer before it does not.
func (c *FirmwareCheck) ask(ctx context.Context, unit *central.Unit, port central.DeviceFirmwareFiles) error {
	files, err := port.List(ctx)
	if err != nil {
		return ignoreUnsupported(err)
	}
	offers, err := port.Offers(ctx)
	if err != nil && !errors.Is(err, devicefirmware.ErrSourceUnavailable) {
		return ignoreUnsupported(err)
	}
	at := c.now()
	var releases []devicefirmware.Release
	held := c.update(unit.Name(), func(s *firmwareCheckState) {
		s.at, s.files, s.filesKnown = at, files, true
		if err == nil {
			s.releases = make([]devicefirmware.Release, 0, len(offers))
			for _, o := range offers {
				s.releases = append(s.releases, o.Release)
			}
		}
		releases = s.releases
	})
	if !held {
		// The central left meanwhile; a row now would reach its successor.
		return err
	}
	raw, encErr := json.Marshal(releases)
	if encErr != nil {
		return fmt.Errorf("device firmware check: %w", encErr)
	}
	return errors.Join(err, c.store.Save(ctx, unit.Name(), at, string(raw)))
}

// ignoreUnsupported drops the refusal of a system that manages the files
// itself.
func ignoreUnsupported(err error) error {
	if errors.Is(err, backends.ErrUnsupported) {
		return nil
	}
	return err
}

// state returns a copy of a central's state, read from the store first.
func (c *FirmwareCheck) state(ctx context.Context, centralName string) (firmwareCheckState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if st, ok := c.states[centralName]; ok {
		return *st, nil
	}
	at, raw, err := c.store.Load(ctx, centralName)
	if err != nil {
		return firmwareCheckState{}, err
	}
	st := &firmwareCheckState{at: at}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &st.releases); err != nil {
			return firmwareCheckState{}, fmt.Errorf("device firmware check: stored releases: %w", err)
		}
	}
	c.states[centralName] = st
	return *st, nil
}

// update changes a held state and reports whether there was one.
func (c *FirmwareCheck) update(centralName string, change func(*firmwareCheckState)) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.states[centralName]
	if st == nil {
		return false
	}
	change(st)
	return true
}

// Forget drops what is held for a central that left the registry; a later
// one of the name starts from the store.
func (c *FirmwareCheck) Forget(centralName string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.states, centralName)
}

// changed takes over a file that was stored on or removed from the CCU. Safe
// on nil.
func (c *FirmwareCheck) changed(centralName string, file devicefirmware.File, stored bool) {
	if c == nil {
		return
	}
	c.update(centralName, func(s *firmwareCheckState) {
		// Copied, because a reader may hold the slice.
		files := slices.DeleteFunc(slices.Clone(s.files), func(f devicefirmware.File) bool {
			return f.Name == file.Name && f.Version == file.Version
		})
		if stored {
			files = append(files, file)
		}
		s.files = files
	})
}

// NewDeviceFirmware implements [warnings.FirmwareSource]: per central, what
// the last check found that is still newer than what a device runs and not on
// the CCU yet.
func (c *FirmwareCheck) NewDeviceFirmware(ctx context.Context) []warnings.NewFirmware {
	c.mu.Lock()
	held := make(map[string]firmwareCheckState, len(c.states))
	for name, st := range c.states {
		if len(st.releases) > 0 && st.filesKnown {
			held[name] = *st
		}
	}
	c.mu.Unlock()
	if len(held) == 0 || !c.enabled(ctx) {
		return nil
	}
	var out []warnings.NewFirmware
	for name, st := range held {
		unit, ok := c.registry.Get(name)
		if !ok || unit == nil {
			continue
		}
		n := warnings.NewFirmware{Central: name}
		for _, o := range devicefirmware.Offers(st.releases, installedFirmware(unit), st.files) {
			if !o.Stored {
				n.Firmware = append(n.Firmware, o.Type+" "+o.Version)
			}
		}
		if len(n.Firmware) > 0 {
			out = append(out, n)
		}
	}
	return out
}

var _ warnings.FirmwareSource = (*FirmwareCheck)(nil)
