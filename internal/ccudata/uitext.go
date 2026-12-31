// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ccudata

import (
	"bytes"
	"encoding/json"
	"html"
	"strconv"
	"strings"
)

// UnescapeUIText decodes the HTML character references and the percent
// sequences the CCU's own display strings may carry.
//
// The extracts come from the CCU WebUI, whose texts are HTML fragments: a
// profile called "Bewässerungsaktor" can be spelled
// "Bew&auml;sserungsaktor", and "on/off & louder" "on/off &amp; louder".
// The archives of data release 2026.12.13 hold no such reference; another
// release's can. Rendering them verbatim shows the entity source to the
// operator, because every north-bound surface (SPA, MQTT, REST) treats
// these as plain text — correctly so, since escaping them again is what
// stops a device name from injecting markup.
//
// Other texts of the WebUI spell the same letters as percent sequences in
// ISO-8859-1 ("Bet%E4tigung"); see [unescapeLatin1Percent].
//
// Decoding therefore belongs on the read side, once per load, rather than
// in each consumer. It is a no-op for a string without either form.
func UnescapeUIText(s string) string {
	// html.UnescapeString allocates a new string only when it finds an
	// '&', so the common case costs two scans and no allocation.
	return unescapeLatin1Percent(html.UnescapeString(s))
}

// unescapeLatin1Percent replaces every %XX that stands for a printable
// ISO-8859-1 character outside ASCII (A0 to FF). Everything else keeps its
// percent sign: a sequence that is cut short or not hexadecimal, a code in the
// ASCII range ("%20"), which no text of the archives uses, and a percent sign
// behind a digit, which ends a percentage ("100%ab").
func unescapeLatin1Percent(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	afterDigit := false
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && !afterDigit && i+2 < len(s) {
			if code, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil && code >= 0xA0 {
				b.WriteRune(rune(code))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
		afterDigit = s[i] >= '0' && s[i] <= '9'
	}
	return b.String()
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
