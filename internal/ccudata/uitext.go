// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package ccudata

import (
	"bytes"
	"encoding/json"
	"html"
)

// UnescapeUIText decodes the HTML character references the CCU's own
// display strings may carry.
//
// The extracts come from the CCU WebUI, whose texts are HTML fragments: a
// profile called "Bewässerungsaktor" can be spelled
// "Bew&auml;sserungsaktor", and "on/off & louder" "on/off &amp; louder".
// The archives of data release 2026.12.7 hold no such reference; another
// release's can. Rendering them verbatim shows the entity source to the
// operator, because every north-bound surface (SPA, MQTT, REST) treats
// these as plain text — correctly so, since escaping them again is what
// stops a device name from injecting markup.
//
// Decoding therefore belongs on the read side, once per load, rather than
// in each consumer. It is a no-op for a string without a reference.
func UnescapeUIText(s string) string {
	// html.UnescapeString allocates a new string only when it finds an
	// '&', so the common case costs one scan and no allocation.
	return html.UnescapeString(s)
}

// UnescapeUITextMap applies [UnescapeUIText] to every value of a
// locale-keyed display map in place and returns it, so callers can chain
// it onto a freshly decoded structure. A nil map is returned unchanged.
func UnescapeUITextMap(m map[string]string) map[string]string {
	for k, v := range m {
		m[k] = UnescapeUIText(v)
	}
	return m
}

// unescapeUITextJSON returns raw with every string value decoded by
// [UnescapeUIText], leaving the document's structure untouched.
//
// [ProfileStore] keeps the profile documents as raw JSON, so there is no
// typed field to decode a display string on; decoding happens here, at the
// one point where a document is loaded, for whoever reads it later.
//
// Decoding runs on the parsed document, never on the JSON text: unescaping
// the text would turn a "&quot;" inside a value into a real quote and break
// the document. Numbers are read as [json.Number] so a value re-serialises
// exactly as it arrived instead of round-tripping through float64.
func unescapeUITextJSON(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return raw, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	out, err := json.Marshal(unescapeWalk(doc))
	if err != nil {
		return nil, err
	}
	return out, nil
}

// unescapeWalk applies [UnescapeUIText] to every string in a decoded JSON
// document, in place where the container allows it.
func unescapeWalk(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, vv := range t {
			t[k] = unescapeWalk(vv)
		}
		return t
	case []any:
		for i, vv := range t {
			t[i] = unescapeWalk(vv)
		}
		return t
	case string:
		return UnescapeUIText(t)
	default:
		return v
	}
}
