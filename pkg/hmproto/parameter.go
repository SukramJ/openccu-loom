// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmproto

import (
	"encoding/json"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// ParameterData describes a single parameter inside a paramset.
//
// Numeric bounds (Min/Max/Default) arrive on the wire as values whose
// Go type depends on TYPE; we keep them as [json.RawMessage] so the
// original lexical form survives normalisation and hashing. The
// normaliser only compacts their JSON.
type ParameterData struct {
	Type       hmenum.ParameterType `json:"TYPE"`
	Flags      hmenum.Flag          `json:"FLAGS"`
	Operations hmenum.Operations    `json:"OPERATIONS"`

	Min     json.RawMessage `json:"MIN,omitempty"`
	Max     json.RawMessage `json:"MAX,omitempty"`
	Default json.RawMessage `json:"DEFAULT,omitempty"`

	Unit      string   `json:"UNIT,omitempty"`
	ValueList []string `json:"VALUE_LIST,omitempty"`
	TabOrder  *int     `json:"TAB_ORDER,omitempty"`

	// ID is the parameter's own name as the description carries it; not
	// every description has one.
	ID string `json:"ID,omitempty"`

	// Control hints (display-role for the CCU WebUI).
	Control string `json:"CONTROL,omitempty"`

	// Special is an arbitrary per-parameter blob; preserved verbatim.
	Special json.RawMessage `json:"SPECIAL,omitempty"`

	// Extra captures fields we do not model explicitly.
	Extra map[string]json.RawMessage `json:"-"`
}

// Signature returns a stable 16-character hex fingerprint of the
// parameter descriptor: the FNV-1a steps (64 bit) over its JSON encoding,
// from a start value of its own that is not the FNV offset basis, so the
// result does not equal a standard FNV-1a digest. The daemon's change
// detection does not use it; it hashes with [HashParamset].
//
// Errors during JSON marshalling yield an empty string.
func (p *ParameterData) Signature() string {
	buf, err := json.Marshal(p)
	if err != nil {
		return ""
	}
	const (
		fnvOffset64 = 1469598103934665603
		fnvPrime64  = 1099511628211
	)
	h := uint64(fnvOffset64)
	for _, b := range buf {
		h ^= uint64(b)
		h *= fnvPrime64
	}
	const hex = "0123456789abcdef"
	out := make([]byte, 16)
	for i := 15; i >= 0; i-- {
		out[i] = hex[h&0xF]
		h >>= 4
	}
	return string(out)
}

// IsReadable reports whether OPERATIONS has the READ bit set.
func (p *ParameterData) IsReadable() bool { return p.Operations.IsReadable() }

// IsWritable reports whether OPERATIONS has the WRITE bit set.
func (p *ParameterData) IsWritable() bool { return p.Operations.IsWritable() }

// IsEvent reports whether OPERATIONS has the EVENT bit set.
func (p *ParameterData) IsEvent() bool { return p.Operations.IsEvent() }

// IsDeterminable reports whether OPERATIONS has the DETERMINE bit set —
// the device can establish the parameter itself on demand, via
// determineParameter.
func (p *ParameterData) IsDeterminable() bool { return p.Operations.IsDeterminable() }

// IsVisible reports whether FLAGS has the VISIBLE bit set.
func (p *ParameterData) IsVisible() bool { return p.Flags.IsVisible() }

// IsInternal reports whether FLAGS has the INTERNAL bit set.
func (p *ParameterData) IsInternal() bool { return p.Flags.IsInternal() }

// IsService reports whether FLAGS has the SERVICE bit set.
func (p *ParameterData) IsService() bool { return p.Flags.IsService() }

// Paramset maps a parameter name to its description. The CCU returns
// a paramset as a map on the wire; our type keeps it that way.
// [HashParamset] walks it in sorted key order.
type Paramset map[string]ParameterData
