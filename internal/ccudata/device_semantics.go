// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ccudata

import openccudata "sukramj.dev/go-openccu-data"

// DoorbellModels returns the models that ring: a key press on one of them
// announces a visitor. The set is curated in the device_semantics.json of
// the data-artifact module. The MQTT discovery consults it to give such a
// device's press events the doorbell class. An unreadable document yields
// an empty set, and every device is then an ordinary button.
func DoorbellModels() map[string]struct{} {
	return openccudata.DoorbellModels()
}
