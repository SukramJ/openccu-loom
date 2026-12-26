// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package routingkey

import (
	"strconv"
	"strings"
)

// logicSegmentPrefix marks a hub key segment built from an openccu-lite
// Logic key rather than from a ReGa id (ADR 0097, point 4). A Logic key
// is lower-case letters, digits and single hyphens; the underscore keeps
// such a segment apart from every numeric ReGa id, even for an object
// whose key is "1234".
const logicSegmentPrefix = "logic_"

// LogicKeySegment is the key segment of a hub object that carries no
// usable ReGa id: logic_<key>. Empty for an empty key.
func LogicKeySegment(key string) string {
	if key == "" {
		return ""
	}
	return logicSegmentPrefix + key
}

// IsLogicKeySegment reports whether id is a segment [LogicKeySegment]
// built.
func IsLogicKeySegment(id string) bool {
	return strings.HasPrefix(id, logicSegmentPrefix) && len(id) > len(logicSegmentPrefix)
}

// SysvarKeySegment is the identity segment of a system variable's key,
// the part after loom_<serial10>_sysvar_: the ReGa id when it is known,
// else the Logic key, else the name's slug. The name is the fallback, not
// the identity: it is editable, and two names that differ only in
// punctuation slug alike.
func SysvarKeySegment(vid int, logicKey, name string) string {
	if vid > 0 {
		return strconv.Itoa(vid)
	}
	if logicKey != "" {
		return LogicKeySegment(logicKey)
	}
	return HubSlug(name)
}

// ProgramKeySegment is the identity segment of a program's key: its id —
// a ReGa id, or a segment [LogicKeySegment] built, which is kept as is —
// else the name's slug.
func ProgramKeySegment(id, name string) string {
	if IsLogicKeySegment(id) {
		return id
	}
	if slug := HubSlug(id); slug != "" {
		return slug
	}
	return HubSlug(name)
}
