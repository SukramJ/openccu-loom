// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package interfaces

import (
	"fmt"
	"sync"

	"thingfabric.dev/go-fabric/schema"
	"thingfabric.dev/go-fabric/surface"
)

// MatterVersion is the Matter version the bridge is built at: the node, each
// of its devices, the definitions the configuration is checked against and
// the names shown to the operator. go-fabric has no default and refuses a
// node or a device that names none, so an update of the module never moves a
// paired bridge to another version; changing this constant does.
//
// It is apart from north.matter.spec_level, which limits the optional
// elements served within the version.
const MatterVersion = surface.Matter16

// MatterProfile returns what [MatterVersion] states: the revisions, the
// cluster definitions and the names of that version.
var MatterProfile = sync.OnceValue(func() *schema.VersionProfile {
	p, err := MatterVersion.Profile()
	if err != nil {
		// invariant: MatterVersion is a version the pinned go-fabric serves.
		panic(fmt.Sprintf("interfaces: MatterVersion: %v", err))
	}
	return p
})
