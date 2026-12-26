// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// sysvarStatePublications returns the publications on the raw state topic
// of the named system variable.
func sysvarStatePublications(pub *mqtt.NoopClient, name string) []mqtt.Publication {
	var out []mqtt.Publication
	for _, p := range pub.Published() {
		if strings.HasSuffix(p.Topic, "/hub/sysvars/"+name) {
			out = append(out, p)
		}
	}
	return out
}

// A value the backend stops knowing clears the retained state topic, which
// consumers read as unknown, and the value coming back publishes it again.
func TestSysvarValueUnknownRetractsTheStateTopic(t *testing.T) {
	t.Parallel()
	_, c, pub, publisher := hubMQTTFixture(t)
	sv := hub.NewSysvar("ccu-01", "Sonnenazimut", "", hmenum.HubValueTypeFloat, nil)
	sv.OnValue(hmtypes.FloatValue(181.5))
	c.HubModel.PutSysvar(sv)
	publisher.Start(context.Background())
	defer publisher.Stop()
	publisher.Flush()
	if got := sysvarStatePublications(pub, "Sonnenazimut"); len(got) != 1 || len(got[0].Payload) == 0 {
		t.Fatalf("precondition: state publications %v, want the value once", got)
	}

	sv.OnValueUnknown(time.Now())
	publisher.Flush()
	got := sysvarStatePublications(pub, "Sonnenazimut")
	if len(got) != 2 || len(got[1].Payload) != 0 || !got[1].Retain {
		t.Fatalf("state publications after unknown %v, want an empty retained one", got)
	}

	sv.OnValue(hmtypes.FloatValue(182))
	publisher.Flush()
	got = sysvarStatePublications(pub, "Sonnenazimut")
	if len(got) != 3 || len(got[2].Payload) == 0 {
		t.Fatalf("state publications after the value came back %v, want it published", got)
	}
}

// A variable already unknown when it is wired clears the state topic a
// previous daemon run left retained; one not observed yet leaves it to the
// first observation.
func TestSysvarWiredUnknownRetractsTheStateTopic(t *testing.T) {
	t.Parallel()
	_, c, pub, publisher := hubMQTTFixture(t)
	unknown := hub.NewSysvar("ccu-01", "Sonnenhoehe", "", hmenum.HubValueTypeFloat, nil)
	unknown.OnValueUnknown(time.Now())
	c.HubModel.PutSysvar(unknown)
	c.HubModel.PutSysvar(hub.NewSysvar("ccu-01", "Unbeobachtet", "", hmenum.HubValueTypeFloat, nil))
	publisher.Start(context.Background())
	defer publisher.Stop()
	publisher.Flush()

	if got := sysvarStatePublications(pub, "Sonnenhoehe"); len(got) != 1 || len(got[0].Payload) != 0 {
		t.Errorf("state publications of the unknown variable %v, want one empty", got)
	}
	if got := sysvarStatePublications(pub, "Unbeobachtet"); len(got) != 0 {
		t.Errorf("state publications of the variable not observed yet %v, want none", got)
	}
}
