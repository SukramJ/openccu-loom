// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// parameter_determiner.go — ParameterDeterminerAdapter wires the
// ws.ParameterDeterminer interface onto the backend's DetermineParameter
// operation.
//
// The WS layer passes (interfaceID, channelAddress, parameterID). This
// adapter resolves the channel address to the owning central and backend
// via the registry, then delegates to backends.Operations.DetermineParameter.
//
// Mirrors the Python path in websocket_api.py:ws_determine_parameter which
// calls device.client.determine_parameter(channel_address, parameter).

package adapter

import (
	"context"
	"errors"
	"fmt"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// ErrNoDetermineBackend is returned when no backend can be resolved for
// the given channel address.
var ErrNoDetermineBackend = errors.New("parameter_determiner: no backend for device")

// ParameterDeterminerAdapter implements ws.ParameterDeterminer by
// routing DetermineParameter calls through the central registry and the
// client ValueWriter.
//
// Construct with [NewParameterDeterminerAdapter]; the zero value is not
// useful.
type ParameterDeterminerAdapter struct {
	registry *central.Registry
	writer   *client.ValueWriter
	audit    audit.Recorder
}

// NewParameterDeterminerAdapter wires the adapter.
func NewParameterDeterminerAdapter(r *central.Registry, w *client.ValueWriter) *ParameterDeterminerAdapter {
	return &ParameterDeterminerAdapter{registry: r, writer: w}
}

// SetAuditRecorder wires the audit sink. A started calibration records here,
// so REST and WebSocket callers leave the same entry. Returns the receiver.
func (a *ParameterDeterminerAdapter) SetAuditRecorder(rec audit.Recorder) *ParameterDeterminerAdapter {
	a.audit = rec
	return a
}

// DetermineParameter implements ws.ParameterDeterminer.
//
// Resolves the owning central and backend for channelAddress, then calls
// backends.Operations.DetermineParameter. The interfaceID argument from
// the WS request is ignored in favour of the registry-derived interface
// so the lookup is consistent with how other adapters work. A backend
// without the method (CUxD) answers with backends.ErrUnsupported, which is
// returned wrapped.
//
// The paramset is MASTER: the call carries no key, and every parameter the
// BidCos-RF device descriptions mark with the determine operation belongs to
// a MASTER paramset (LOAD_ERROR_CALIB in OpenCCU-Base
// firmware/rftypes/rf_d.xml:103 and its sibling dimmer descriptions).
func (a *ParameterDeterminerAdapter) DetermineParameter(
	ctx context.Context,
	_ string, // interfaceID — resolved from registry
	channelAddress string,
	parameterID string,
) (any, error) {
	if a.registry == nil || a.writer == nil {
		return nil, ErrNoDetermineBackend
	}
	devAddr := deviceAddressOf(channelAddress)
	for _, u := range a.registry.Scoped(ctx) {
		dev, ok := u.ModelRegistry.Get(devAddr)
		if !ok {
			continue
		}
		b, ok := a.writer.Backend(u.Name(), hmtypes.ParseWireInterfaceID(dev.InterfaceID))
		if !ok {
			return nil, fmt.Errorf("%w: %s/%s", ErrNoDetermineBackend, u.Name(), dev.InterfaceID)
		}
		value, err := b.DetermineParameter(ctx, channelAddress, hmenum.ParamsetKeyMaster, parameterID)
		if err != nil {
			return nil, fmt.Errorf("parameter_determiner: %w", err)
		}
		audit.RecordFrom(ctx, a.audit, audit.Entry{
			Action: audit.ActionParameterDetermine, Central: u.Name(), DeviceAddress: channelAddress,
			Paramset: string(hmenum.ParamsetKeyMaster), Parameter: parameterID, Note: audit.SourceNote(ctx, ""),
		})
		return value, nil
	}
	return nil, fmt.Errorf("%w: device %s", ErrNoDetermineBackend, devAddr)
}
