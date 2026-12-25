// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/alarm/outputs"
)

var (
	// editorKeyAccess matches the editors' config accessors, which take the
	// key as a string: cfgNum(s, "hold_time"), setNum(o, "level", …).
	editorKeyAccess = regexp.MustCompile(`\b(?:cfg|out|set)(?:Num|Bool|Str|Flag)\(\s*[so],\s*"([a-z_]+)"`)
	// editorPatch matches the object literal handed to the config updaters.
	editorPatch = regexp.MustCompile(`update(?:Sensor|Output)Config\(\s*[so]\.id,\s*\{([^}]*)\}`)
	// editorPatchKey matches one key of such a literal with its value. A key
	// that is only ever set to undefined removes a retired field.
	editorPatchKey = regexp.MustCompile(`(?:^|,)\s*([a-z_]+):\s*([^,]*)`)
	// editorFlagList matches the list of boolean flags the sensor editor
	// renders in a loop.
	editorFlagList = regexp.MustCompile(`(?s)const BOOL_FLAGS = \[(.*?)\]`)
	editorQuoted   = regexp.MustCompile(`"([a-z_]+)"`)
)

// alarmEditorConfigKeys returns the config keys an alarm editor reads or
// writes.
func alarmEditorConfigKeys(src string) map[string]struct{} {
	keys := map[string]struct{}{}
	for _, m := range editorKeyAccess.FindAllStringSubmatch(src, -1) {
		keys[m[1]] = struct{}{}
	}
	for _, m := range editorPatch.FindAllStringSubmatch(src, -1) {
		for _, kv := range editorPatchKey.FindAllStringSubmatch(m[1], -1) {
			if strings.TrimSpace(kv[2]) != "undefined" {
				keys[kv[1]] = struct{}{}
			}
		}
	}
	for _, m := range editorFlagList.FindAllStringSubmatch(src, -1) {
		for _, q := range editorQuoted.FindAllStringSubmatch(m[1], -1) {
			keys[q[1]] = struct{}{}
		}
	}
	return keys
}

// TestAlarmEditorsUseTheEnginesConfigKeys compares the configuration keys the
// alarm editors of the web interface use with the JSON tags the daemon
// decodes. The configuration travels as an open object, so a key the daemon
// does not know is stored, shown again and never takes effect.
func TestAlarmEditorsUseTheEnginesConfigKeys(t *testing.T) {
	t.Parallel()
	cases := []struct {
		file string
		typ  reflect.Type
		// want is a key the extraction has to find; without it a changed
		// spelling in the editor would leave nothing to compare.
		want []string
		// retired keys are read from old configurations only and removed on
		// the next edit.
		retired []string
	}{
		{"AlarmSensors.svelte", reflect.TypeFor[engine.SensorConfig](), []string{"modes", "hold_time", "always_on", "panic_silent", "group"}, nil},
		{"AlarmOutputs.svelte", reflect.TypeFor[outputs.OutputConfig](), []string{"modes", "duration_s", "outdoor", "notify_mqtt"}, []string{"tone", "chirp_chime_tone"}},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			t.Parallel()
			src, err := os.ReadFile(filepath.Join("..", "..", "assets", "ui", "src", "routes", "alarm", tc.file))
			if err != nil {
				t.Fatalf("read editor: %v", err)
			}
			known := map[string]struct{}{}
			for f := range tc.typ.Fields() {
				name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				known[name] = struct{}{}
			}
			used := alarmEditorConfigKeys(string(src))
			for _, k := range tc.want {
				if _, ok := used[k]; !ok {
					t.Errorf("extraction no longer finds %q in %s", k, tc.file)
				}
			}
			for k := range used {
				if _, ok := known[k]; !ok && !slices.Contains(tc.retired, k) {
					t.Errorf("%s uses config key %q, which %s does not decode", tc.file, k, tc.typ)
				}
			}
		})
	}
}
