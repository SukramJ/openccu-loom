// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmproto

// LinkDescription is one entry returned by the CCU's `getLinks`
// XML-RPC call. A link is a direct sender→receiver association
// between two channels (e.g. a button linked to a switch); each side
// maintains its own LINK paramset that parameterises the triggered
// behaviour.
//
// The fields of an entry are:
//
//	SENDER      — sender channel address
//	RECEIVER    — receiver channel address
//	NAME        — display name of the link
//	DESCRIPTION — free-form description
//	FLAGS       — CCU-internal flags (bitmask)
//
// Device and channel names, the direction and the translations a frontend
// needs are not part of the entry; the links adapter in
// internal/central/adapter adds them.
type LinkDescription struct {
	Sender      string `json:"SENDER"`
	Receiver    string `json:"RECEIVER"`
	Name        string `json:"NAME,omitempty"`
	Description string `json:"DESCRIPTION,omitempty"`
	Flags       int    `json:"FLAGS,omitempty"`
}
