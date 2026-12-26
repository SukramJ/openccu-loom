// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/ccudata"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// TestUISchemaLabelsFallBackFromTheTranslationTable pins the order a group
// title and a preset label are resolved in: the requested locale, English,
// then the text the easymode archive carries inline. A key the table lacks
// must not reach the operator as a key while one of these has a text.
func TestUISchemaLabelsFallBackFromTheTranslationTable(t *testing.T) {
	t.Parallel()
	const address, channelType = "LBL0000001", "LABEL_CHAN"
	unit, err := central.New(central.Config{Name: "ccu"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(unit); err != nil {
		t.Fatalf("register: %v", err)
	}
	dev := device.New(device.Config{Address: address, InterfaceID: "HmIP-RF", Interface: hmenum.InterfaceHmIPRF, Model: "HmIP-PS"})
	ch := dev.AddChannel(address+":1", 1, channelType, hmenum.ParamsetKeyValues)
	ch.Put(generic.NewDataPoint[float64](generic.Spec{
		Key: hmtypes.DataPointKey{
			InterfaceID: "HmIP-RF", ChannelAddress: address + ":1", ParamsetKey: hmenum.ParamsetKeyValues, Parameter: "LEVEL",
		},
		Descriptor: hmproto.ParameterData{
			Type: hmenum.ParameterTypeFloat, Operations: hmenum.OperationsRead | hmenum.OperationsWrite, Flags: hmenum.FlagVisible,
		},
	}))
	unit.ModelRegistry.Put(dev)
	translations := &ccudata.Translations{UILabels: map[string]map[string]string{
		"de": {"both": "Deutsch"},
		"en": {"both": "English", "english_only": "English only"},
	}}

	for name, tc := range map[string]struct {
		key        string
		inline     map[string]string
		group      string
		optionText string
		option     string
	}{
		"in the locale":           {"BOTH", map[string]string{"de": "Archiv"}, "Deutsch", "Archive", "Deutsch"},
		"in English only":         {"english_only", map[string]string{"de": "Archiv"}, "English only", "Archive", "English only"},
		"in the archive":          {"missing", map[string]string{"de": "Archiv", "en": "Archive"}, "Archiv", "Archive", "Archive"},
		"in the archive, English": {"missing", map[string]string{"en": "Archive"}, "Archive", "Archive", "Archive"},
		"nowhere":                 {"missing", nil, "missing", "", "missing"},
	} {
		easymode := &ccudata.Easymode{
			ChannelMetadata: map[string]ccudata.ChannelMetadata{channelType: {
				ChannelType: channelType,
				SenderTypes: map[string]ccudata.SenderTypeMetadata{"_MASTER": {
					ParameterGroups: []ccudata.ParameterGroupDef{{ID: "g", LabelKey: tc.key, Label: tc.inline, Parameters: []string{"LEVEL"}}},
					OptionPresets:   map[string]string{"LEVEL": "p"},
				}},
			}},
			OptionPresets: map[string]ccudata.OptionPreset{"p": {
				Options: []ccudata.OptionPresetVal{{Value: 1.0, Label: tc.optionText, LabelKey: tc.key}},
			}},
		}
		schema, err := NewUISchemaAdapter(reg, nil, translations, easymode, nil).UISchema(context.Background(), hmapi.UISchemaRequest{
			Address: address, Channel: 1, Paramset: "VALUES", Locale: "de",
		})
		if err != nil {
			t.Fatalf("%s: UISchema: %v", name, err)
		}
		if len(schema.Groups) == 0 || schema.Groups[0].Label != tc.group {
			t.Errorf("%s: groups = %+v, want the title %q", name, schema.Groups, tc.group)
		}
		if len(schema.Parameters) != 1 || len(schema.Parameters[0].Presets) != 1 {
			t.Fatalf("%s: parameters = %+v, want LEVEL with one preset", name, schema.Parameters)
		}
		if got := schema.Parameters[0].Presets[0].Label; got != tc.option {
			t.Errorf("%s: preset label = %q, want %q", name, got, tc.option)
		}
	}
}
