// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmproto

import (
	"encoding/json"
	"reflect"
	"strings"
	"sync"
)

// deviceDescriptionFields is DeviceDescription without its methods, so the
// codec below can hand the modelled fields to encoding/json without
// recursing into itself.
type deviceDescriptionFields DeviceDescription

// deviceDescriptionKeys holds the lower-cased JSON names of every modelled
// field. encoding/json matches object keys to fields case-insensitively, so
// a key counts as modelled under the same rule.
var deviceDescriptionKeys = sync.OnceValue(func() map[string]struct{} {
	t := reflect.TypeFor[DeviceDescription]()
	keys := make(map[string]struct{}, t.NumField())
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" || !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		keys[strings.ToLower(name)] = struct{}{}
	}
	return keys
})

// UnmarshalJSON decodes the modelled fields and keeps every other key in
// Extra, so a description carries what an interface process adds beyond
// the CCU's fields (an add-on's own keys, for one) through decoding and
// persistence.
func (d *DeviceDescription) UnmarshalJSON(data []byte) error {
	var fields deviceDescriptionFields
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	known := deviceDescriptionKeys()
	var extra map[string]json.RawMessage
	for k, v := range all {
		if _, ok := known[strings.ToLower(k)]; ok {
			continue
		}
		if extra == nil {
			extra = make(map[string]json.RawMessage)
		}
		extra[k] = v
	}
	*d = DeviceDescription(fields)
	d.Extra = extra
	return nil
}

// MarshalJSON encodes the modelled fields and then every Extra key that
// no modelled field already wrote, so a decode of the result yields the
// same description.
func (d DeviceDescription) MarshalJSON() ([]byte, error) {
	base, err := json.Marshal(deviceDescriptionFields(d))
	if err != nil || len(d.Extra) == 0 {
		return base, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(base, &all); err != nil {
		return nil, err
	}
	known := deviceDescriptionKeys()
	for k, v := range d.Extra {
		if _, ok := known[strings.ToLower(k)]; ok {
			continue
		}
		all[k] = v
	}
	return json.Marshal(all)
}
