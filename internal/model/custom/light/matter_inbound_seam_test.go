// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package light

import fabriclight "thingfabric.dev/go-fabric/cluster/light"

// colorInbound is asserted on Device.Server; a changed signature of the
// kit's ColorControl server would drop every inbound color silently. This
// line makes that drift a compile error.
var _ colorInbound = (*fabriclight.ColorControlServer)(nil)
