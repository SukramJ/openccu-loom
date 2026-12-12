// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package siren

import "thingfabric.dev/go-fabric/cluster/alarm"

// alarmRefresher is asserted on Device.Server; a changed Refresh signature
// of the kit's SmokeCoAlarm server would stop the alarm events silently.
// This line makes that drift a compile error.
var _ alarmRefresher = (*alarm.Server)(nil)
