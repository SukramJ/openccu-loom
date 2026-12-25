// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmtypes

import (
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// Latin1ToUTF8 reinterprets an ISO-8859-1 byte slice as UTF-8: each byte
// 0x00-0xFF maps to the code point of the same value. ASCII bytes are
// unchanged, so a JSON document keeps its structure while a high byte
// inside a string value becomes a correct multi-byte rune.
//
// This is the forward direction. [FixXMLRPCEncoding] is the inverse: it
// recovers a UTF-8 string that was mis-decoded as ISO-8859-1.
//
// Whether to apply it is per-transport policy and stays with the caller;
// the byte loop is not policy.
func Latin1ToUTF8(b []byte) []byte {
	runes := make([]rune, len(b))
	for i, c := range b {
		runes[i] = rune(c)
	}
	return []byte(string(runes))
}

// Latin1ToUTF8String is [Latin1ToUTF8] for a string input.
func Latin1ToUTF8String(s string) string {
	return string(Latin1ToUTF8([]byte(s)))
}

// FixXMLRPCEncoding reverses the encoding mis-interpretation that occurs
// when the CCU XML-RPC interface stores user-defined strings (link names,
// room names, …) as raw UTF-8 bytes inside an ISO-8859-1 XML document.
//
// When Go's xml.Decoder reads those bytes under the ISO-8859-1 charset
// reader, multi-byte UTF-8 sequences are decoded as individual ISO-8859-1
// code points (e.g. 'ü' → 'Ã¼').  This function reverses the
// mis-interpretation by re-encoding the string as ISO-8859-1 to recover
// the original byte sequence and then decoding those bytes as UTF-8.
//
// The input comes back unchanged when it holds a character outside
// ISO-8859-1 or when the recovered bytes are not valid UTF-8; for ASCII the
// result equals the input. Genuine ISO-8859-1 text whose bytes happen to form
// valid UTF-8 cannot be told apart and is converted too.
func FixXMLRPCEncoding(text string) string {
	// Re-encode: each Go rune that fell into the ISO-8859-1 range is mapped
	// back to a single byte. Characters outside that range cannot have come
	// from ISO-8859-1 decoding, so the string is already correct.
	raw, err := charmap.ISO8859_1.NewEncoder().Bytes([]byte(text))
	if err != nil {
		return text
	}
	// Attempt to interpret the recovered bytes as UTF-8. If they are not
	// valid UTF-8 the mis-interpretation theory is wrong; return original.
	if !utf8.Valid(raw) {
		return text
	}
	decoded := string(raw)
	return decoded
}
