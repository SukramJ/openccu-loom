// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import hadiscovery "sukramj.dev/go-hamqtt/discovery"

// BuildOriginInfo returns the HA Discovery `origin` block that identifies
// the bridge in every Discovery payload (HA 2024+). All call-sites use
// this function so the name/version/support_url triple stays consistent
// across every file of this package that renders a component.
//
// The version is read from [originVersionStore] so [SetOriginVersion]
// propagates automatically to every Discovery emit.
func BuildOriginInfo() *hadiscovery.Origin {
	return &hadiscovery.Origin{
		Name: originName,
		SW:   originVersion(),
		URL:  originSupportURL,
	}
}
