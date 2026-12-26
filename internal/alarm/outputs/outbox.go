// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package outputs

import "sync"

// Outbox delivers messages about a state in the order the state changed.
//
// Whoever changes the state calls Put while still holding the lock that
// guards it, and Send after releasing it. No lock is held during a delivery,
// so a receiver may take locks of its own and may change the state again.
// While one goroutine delivers, the messages of others are left to it: a Send
// can return before its own message is out, and a receiver must not take a
// lock that a caller of Send may hold.
type Outbox struct {
	mu      sync.Mutex
	pending []func()
	sending bool
}

// Put adds a message.
func (o *Outbox) Put(deliver func()) {
	o.mu.Lock()
	o.pending = append(o.pending, deliver)
	o.mu.Unlock()
}

// Send delivers what is pending, unless another call is already at it.
func (o *Outbox) Send() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.sending {
		return
	}
	o.sending = true
	defer func() { o.sending = false }()
	for len(o.pending) > 0 {
		deliver := o.pending[0]
		o.pending = o.pending[1:]
		o.deliver(deliver)
	}
}

// deliver runs one message without the lock. The caller holds it and has it
// back afterwards, also when the message panics.
func (o *Outbox) deliver(message func()) {
	o.mu.Unlock()
	defer o.mu.Lock()
	message()
}
