// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package cover

import (
	"slices"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

func groupSlot(t *testing.T, address string, p hmenum.Parameter) *generic.Float {
	t.Helper()
	return generic.NewFloat(generic.Spec{
		Key: hmtypes.DataPointKey{
			ChannelAddress: address,
			ParamsetKey:    hmenum.ParamsetKeyValues,
			Parameter:      string(p),
		},
		Descriptor: hmproto.ParameterData{
			Type:       hmenum.ParameterTypeFloat,
			Operations: hmenum.OperationsRead | hmenum.OperationsEvent,
		},
	})
}

func keyStrings(keys []hmtypes.DataPointKey) []string {
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k.ChannelAddress+"/"+k.Parameter)
	}
	slices.Sort(out)
	return out
}

// The event bridge re-renders a cover on an event of any key it reports, so
// the keys are exactly the slots its state is read from: the group channel's
// only while the cover follows it.
func TestSubDataPointKeysNameTheSlotsTheStateIsReadFrom(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		useGroup bool
		cover    []string
		blind    []string
	}{
		{
			name: "group_channel_used", useGroup: true,
			cover: []string{"GRP0009:3/LEVEL", "GRP0009:4/LEVEL"},
			blind: []string{"GRP0009:3/LEVEL", "GRP0009:3/LEVEL_2", "GRP0009:4/LEVEL", "GRP0009:4/LEVEL_2"},
		},
		{
			name: "own_channel_used", useGroup: false,
			cover: []string{"GRP0009:4/LEVEL"},
			blind: []string{"GRP0009:4/LEVEL", "GRP0009:4/LEVEL_2"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, _, _ := newRig(t, "GRP0009:4", &stubWriter{}, CoverCaps)
			c.SetGroupLevel(groupSlot(t, "GRP0009:3", hmenum.ParameterLevel), tc.useGroup)
			if got := keyStrings(c.SubDataPointKeys()); !slices.Equal(got, tc.cover) {
				t.Errorf("cover keys = %v, want %v", got, tc.cover)
			}

			b := newBlindRig(t, "GRP0009:4", &stubWriter{}, custom.CoverCapabilities{SupportsTilt: true}, BlindKindHM)
			b.SetGroupLevel(groupSlot(t, "GRP0009:3", hmenum.ParameterLevel), tc.useGroup)
			b.SetGroupLevel2(groupSlot(t, "GRP0009:3", hmenum.ParameterLevel2))
			if got := keyStrings(b.SubDataPointKeys()); !slices.Equal(got, tc.blind) {
				t.Errorf("blind keys = %v, want %v", got, tc.blind)
			}
		})
	}
}
