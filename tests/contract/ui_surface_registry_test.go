// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/north/ui/surface"
)

// The Config UI's navigable entry points live in three SPA tables. The
// Go registry in internal/north/ui/surface must carry exactly the same
// set, because two consumers read it and neither can notice a gap on
// its own: the navigation gate and the profile editor that explains it.
//
// A view that lands without a registry entry is not a cosmetic omission.
// In the embedded profile it is either a leaked duplicate of something
// Home Assistant already owns, or a capability nobody can reach — and
// both look exactly like a working release until an operator hits them.

func spaFile(t *testing.T, parts ...string) string {
	t.Helper()
	path := filepath.Join(append([]string{"..", "..", "assets", "ui", "src"}, parts...)...)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

// sliceBetween returns the source between the first occurrence of start
// and the next occurrence of end after it.
func sliceBetween(t *testing.T, src, start, end string) string {
	t.Helper()
	i := strings.Index(src, start)
	if i < 0 {
		t.Fatalf("marker %q not found — the SPA table was renamed; update this test with it", start)
	}
	rest := src[i+len(start):]
	j := strings.Index(rest, end)
	if j < 0 {
		t.Fatalf("end marker %q not found after %q", end, start)
	}
	return rest[:j]
}

var (
	navHrefRe = regexp.MustCompile(`href:\s*"#/([a-z-]+)"`)
	tabIDRe   = regexp.MustCompile(`\{\s*id:\s*"([a-z_]+)"`)
	tsUnionRe = regexp.MustCompile(`"([a-z-]+)"`)
	anyKeyRe  = regexp.MustCompile(`"([a-z][a-zA-Z0-9_.-]*)"\s*:`)
	// A surface the device page gates by name rather than as a tab (the
	// header's lifecycle actions).
	visibleIDRe = regexp.MustCompile(`surfacesStore\.visible\("([a-z][a-z.-]*)"\)`)
)

// spaSurfaceIDs collects the surface ids the SPA actually renders.
func spaSurfaceIDs(t *testing.T) []surface.ID {
	t.Helper()
	out := make([]surface.ID, 0, len(surface.Registry()))

	nav := spaFile(t, "lib", "nav.ts")
	navBody := sliceBetween(t, nav, "export function navClusters", "\n}\n")
	for _, m := range navHrefRe.FindAllStringSubmatch(navBody, -1) {
		out = append(out, surface.ID("nav."+m[1]))
	}

	// The tab table is a rune, not a plain const: its labels call t(...), so a
	// top-level initializer would freeze every label at the language Settings
	// first opened in. Match the declaration without its initializer form so
	// wrapping it in a rune does not read as "the SPA lost its tabs".
	settings := spaFile(t, "routes", "Settings.svelte")
	tabs := sliceBetween(t, settings, "const ALL_TABS", "\n  ]")
	for _, m := range tabIDRe.FindAllStringSubmatch(tabs, -1) {
		out = append(out, surface.ID("settings."+m[1]))
	}

	detail := spaFile(t, "routes", "DeviceDetail.svelte")
	top := sliceBetween(t, detail, "type TopTab =", ";")
	for _, m := range tsUnionRe.FindAllStringSubmatch(top, -1) {
		out = append(out, surface.ID("device."+m[1]))
	}
	sub := sliceBetween(t, detail, "type ConfigSub =", ";")
	for _, m := range tsUnionRe.FindAllStringSubmatch(sub, -1) {
		out = append(out, surface.ID("device.configure."+m[1]))
	}
	seen := make(map[surface.ID]bool, len(out))
	for _, id := range out {
		seen[id] = true
	}
	for _, m := range visibleIDRe.FindAllStringSubmatch(detail, -1) {
		if id := surface.ID(m[1]); !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// TestEverySurfaceIsRegistered fails when the SPA and the Go registry
// disagree in either direction.
func TestEverySurfaceIsRegistered(t *testing.T) {
	t.Parallel()

	inSPA := spaSurfaceIDs(t)
	if len(inSPA) < 40 {
		t.Fatalf("only %d surfaces parsed out of the SPA — the parser lost a table rather than the SPA losing views", len(inSPA))
	}

	registered := map[surface.ID]bool{}
	for _, s := range surface.Registry() {
		registered[s.ID] = true
	}
	spa := map[surface.ID]bool{}
	for _, id := range inSPA {
		spa[id] = true
	}

	var missing, extra []string
	for id := range spa {
		if !registered[id] {
			missing = append(missing, string(id))
		}
	}
	for id := range registered {
		if !spa[id] {
			extra = append(extra, string(id))
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)

	if len(missing) > 0 {
		t.Errorf("%d SPA surfaces have no entry in internal/north/ui/surface "+
			"(classify each one — shipped default per profile, floor, write-gating):\n  %s",
			len(missing), strings.Join(missing, "\n  "))
	}
	if len(extra) > 0 {
		t.Errorf("%d registered surfaces no longer exist in the SPA "+
			"(drop them from the registry, or a profile keeps carrying a dead id):\n  %s",
			len(extra), strings.Join(extra, "\n  "))
	}
}

// TestSurfaceCopyIsComplete requires a description for every surface, in
// both locales, AND that the surface's label resolves to the key the
// navigation itself uses.
//
// The second half is the load-bearing one. The first design gave the
// editor its own `surface.label.*` catalogue, and it had drifted in 26
// of 48 rows before shipping — the editor called the fleet view "Fleet"
// while the sidebar said "CCUs". Labels now come from `nav.*`,
// `settings.tab.*` and `device.{top,sub}tab.*`; this test fails if one of
// those keys is missing, which is the only way the editor can now show a
// name the navigation does not.
//
// The description has no second source: it exists only for this editor,
// and it is the sentence that tells an operator what they are switching
// off.
func TestSurfaceCopyIsComplete(t *testing.T) {
	t.Parallel()

	path := filepath.Join("..", "..", "assets", "ui", "src", "lib", "i18n.ts")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read i18n.ts: %v", err)
	}
	src := string(raw)
	deStart := strings.Index(src, "const DE")
	if deStart < 0 {
		t.Fatal("i18n.ts: 'const DE' catalogue marker not found")
	}
	collect := func(block string) map[string]bool {
		out := map[string]bool{}
		for _, m := range anyKeyRe.FindAllStringSubmatch(block, -1) {
			out[m[1]] = true
		}
		return out
	}
	en, de := collect(src[:deStart]), collect(src[deStart:])

	var missing []string
	for _, s := range surface.Registry() {
		for _, key := range []string{
			surfaceLabelKey(s.ID),
			"surface.desc." + string(s.ID),
		} {
			if !en[key] {
				missing = append(missing, "EN "+key)
			}
			if !de[key] {
				missing = append(missing, "DE "+key)
			}
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("%d surface i18n entries missing in assets/ui/src/lib/i18n.ts "+
			"(every surface needs its navigation label AND surface.desc.<id>, in EN and DE):\n%s",
			len(missing), strings.Join(missing, "\n"))
	}
}

// surfaceLabelKey mirrors labelKey() in NavViewsAdmin.svelte: a surface
// borrows the label of the thing it addresses instead of carrying a copy.
// The two must agree, so a change here is a change there.
func surfaceLabelKey(id surface.ID) string {
	s := string(id)
	switch {
	case strings.HasPrefix(s, "nav."):
		return "nav." + strings.TrimPrefix(s, "nav.")
	case strings.HasPrefix(s, "settings."):
		return "settings.tab." + strings.TrimPrefix(s, "settings.")
	case s == "device.actions":
		// The header actions are no tab; they name themselves.
		return "device.lifecycle_actions"
	case strings.HasPrefix(s, "device.configure."):
		sub := strings.TrimPrefix(s, "device.configure.")
		return "device.subtab." + strings.ReplaceAll(sub, "-", "_")
	case strings.HasPrefix(s, "device."):
		return "device.toptab." + strings.TrimPrefix(s, "device.")
	default:
		return s
	}
}

// TestFloorSurfacesAreTheDocumentedSet pins the floor itself. It is the
// one part of the model an operator cannot repair from the UI once it is
// wrong: hiding Settings or this editor leaves YAML and the REST API as
// the only way back. Changing this set is a decision, so it changes here
// too, deliberately.
func TestFloorSurfacesAreTheDocumentedSet(t *testing.T) {
	t.Parallel()

	wantAlways := []surface.ID{"nav.devices", "nav.settings", "nav.about", "settings.navviews"}
	wantStandalone := []surface.ID{"settings.users", "settings.tokens"}

	var gotAlways, gotStandalone []surface.ID
	for _, s := range surface.Registry() {
		switch s.Floor {
		case surface.FloorAlways:
			gotAlways = append(gotAlways, s.ID)
		case surface.FloorStandalone:
			gotStandalone = append(gotStandalone, s.ID)
		case surface.FloorNone:
		}
	}
	slices.Sort(gotAlways)
	slices.Sort(gotStandalone)
	slices.Sort(wantAlways)
	slices.Sort(wantStandalone)

	if !slices.Equal(gotAlways, wantAlways) {
		t.Errorf("always-floor surfaces = %v, want %v", gotAlways, wantAlways)
	}
	if !slices.Equal(gotStandalone, wantStandalone) {
		t.Errorf("standalone-floor surfaces = %v, want %v", gotStandalone, wantStandalone)
	}
}

// TestDeclaredOpensRelationsAreLive pins the `opens` relation at both
// ends: the editor a read-only overview hands off to must exist, and the
// overview must actually ask whether it does.
//
// A dangling target would answer "hidden" for a surface nobody resolves,
// which reads as a working gate and never fires. A declared relation the
// SPA never consults is worse: the overview keeps deep-linking into a tab
// the profile removed, which is the state this relation was introduced to
// end — the rows looked live and landed on a device without the tab.
//
// The source side is checked by looking for the store call rather than
// the URL, because the call is what makes the link conditional; a view
// can build the href however it likes.
func TestDeclaredOpensRelationsAreLive(t *testing.T) {
	t.Parallel()

	known := map[surface.ID]bool{}
	for _, s := range surface.Registry() {
		known[s.ID] = true
	}

	// Every view that consults the relation, in one string — which view
	// owns which surface is the SPA's business, not this test's.
	spa := spaFile(t, "routes", "ScheduleList.svelte") +
		spaFile(t, "routes", "LinkList.svelte")

	declared := 0
	for _, s := range surface.Registry() {
		if s.Opens == "" {
			continue
		}
		declared++
		if s.Opens == s.ID {
			t.Errorf("surface %s declares itself as its own editor", s.ID)
		}
		if !known[s.Opens] {
			t.Errorf("surface %s opens %q, which is not in the registry", s.ID, s.Opens)
		}
		call := `opensVisible("` + string(s.ID) + `")`
		if !strings.Contains(spa, call) {
			t.Errorf("surface %s declares opens=%q but no view calls surfacesStore.%s — "+
				"its rows would keep linking into a tab the profile hides",
				s.ID, s.Opens, call)
		}
	}
	if declared == 0 {
		t.Fatal("no surface declares `opens` — the relation lost its last user, " +
			"so this guard is measuring nothing")
	}
}

// TestE2ESurfaceFixtureMatchesRegistry keeps the Playwright fixture from
// drifting away from the registry it stands in for.
//
// A stale fixture is worse than none: the browser suite would keep
// gating on a view set the daemon no longer serves, and every visual
// baseline would lock in a navigation nobody sees. Regenerate with the
// handler's own renderer rather than editing it by hand.
func TestE2ESurfaceFixtureMatchesRegistry(t *testing.T) {
	t.Parallel()

	path := filepath.Join("..", "..", "assets", "ui", "tests", "e2e", "fixtures", "ui-surfaces.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture struct {
		Effective map[string]bool `json:"effective"`
		Surfaces  []struct {
			ID   string `json:"id"`
			Gate string `json:"gate"`
		} `json:"surfaces"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}

	inFixture := map[string]bool{}
	gates := map[string]string{}
	for _, s := range fixture.Surfaces {
		inFixture[s.ID] = true
		gates[s.ID] = s.Gate
	}
	var missing []string
	for _, s := range surface.Registry() {
		if !inFixture[string(s.ID)] {
			missing = append(missing, string(s.ID))
		} else if gates[string(s.ID)] != string(s.Gate) {
			// The client applies the gates; a fixture without one lets
			// the browser suite offer a view the daemon would not.
			missing = append(missing, fmt.Sprintf("%s (gate %q, fixture %q)", s.ID, s.Gate, gates[string(s.ID)]))
		}
		if _, ok := fixture.Effective[string(s.ID)]; !ok {
			missing = append(missing, string(s.ID)+" (effective)")
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("%d surfaces missing from the e2e fixture "+
			"(regenerate assets/ui/tests/e2e/fixtures/ui-surfaces.json from the registry):\n  %s",
			len(missing), strings.Join(missing, "\n  "))
	}
	if len(fixture.Surfaces) != len(surface.Registry()) {
		t.Errorf("fixture has %d surfaces, registry has %d — it carries entries that no longer exist",
			len(fixture.Surfaces), len(surface.Registry()))
	}
}
