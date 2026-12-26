// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package generic

import "github.com/SukramJ/openccu-loom/internal/payload"

// Service-method param decoders are unexported aliases to the public
// helpers in [internal/payload]. The aliases keep the per-wrapper
// constructors short (e.g. `paramBool` instead of `payload.ParamBool`)
// while sharing the implementation across the codebase.
var (
	paramBool    = payload.ParamBool
	paramFloat64 = payload.ParamFloat64
	paramInt32   = payload.ParamInt32
	paramString  = payload.ParamString
)
