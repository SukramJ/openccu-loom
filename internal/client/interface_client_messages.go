// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package client

import (
	"context"

	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// MessageAcknowledger is the optional capability a backend can expose to
// acknowledge a CCU service or alarm message. Only [backends.CcuBackend]
// implements it; it runs the acknowledge_message script through its own script
// runner. [InterfaceClient.AcknowledgeMessage] uses it when [Config.RegaRunner]
// is nil.
type MessageAcknowledger interface {
	AcknowledgeMessage(ctx context.Context, messageID string) (bool, error)
}

// AcknowledgeMessage acknowledges a CCU service or alarm message identified
// by messageID (the ReGa ISE-ID). Returns true when the CCU confirmed the
// acknowledgement, false otherwise.
//
// Resolution order:
//
//  1. [Config.RegaRunner], when set.
//  2. The backend, when it implements [MessageAcknowledger].
//  3. Otherwise (false, [hmerr.ErrUnsupported]).
//
// The daemon's hub acknowledges its messages through the script runner directly
// and does not come through here.
func (c *InterfaceClient) AcknowledgeMessage(ctx context.Context, messageID string, b backends.Operations) (bool, error) {
	if c.cfg.RegaRunner != nil {
		return c.cfg.RegaRunner.AcknowledgeMessage(ctx, messageID)
	}
	if b != nil {
		if ack, ok := b.(MessageAcknowledger); ok {
			return ack.AcknowledgeMessage(ctx, messageID)
		}
	}
	return false, hmerr.ErrUnsupported
}
