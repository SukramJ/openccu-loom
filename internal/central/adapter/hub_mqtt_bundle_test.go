// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// warnRecorder is a slog handler that keeps every warning's message.
type warnRecorder struct {
	mu   sync.Mutex
	msgs []string
}

func (*warnRecorder) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelWarn }

func (r *warnRecorder) Handle(_ context.Context, rec slog.Record) error {
	line := rec.Message
	rec.Attrs(func(a slog.Attr) bool {
		line += " " + a.Key + "=" + a.Value.String()
		return true
	})
	r.mu.Lock()
	r.msgs = append(r.msgs, line)
	r.mu.Unlock()
	return nil
}

func (r *warnRecorder) WithAttrs([]slog.Attr) slog.Handler { return r }
func (r *warnRecorder) WithGroup(string) slog.Handler      { return r }

func (r *warnRecorder) refusals() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, m := range r.msgs {
		if strings.HasPrefix(m, "mqtt.hub_discovery.publish_failed") {
			out = append(out, m)
		}
	}
	return out
}

// bundleDoc is one published device document, decoded.
type bundleDoc struct {
	topic      string
	device     []string
	components map[string]map[string]any
}

func bundleDocs(t *testing.T, msgs []mqtt.Publication) []bundleDoc {
	t.Helper()
	var out []bundleDoc
	for _, m := range msgs {
		if !strings.HasPrefix(m.Topic, "homeassistant/device/") || len(m.Payload) == 0 {
			continue
		}
		var raw struct {
			Device struct {
				Identifiers []string `json:"identifiers"`
			} `json:"device"`
			Components map[string]map[string]any `json:"components"`
		}
		if err := json.Unmarshal(m.Payload, &raw); err != nil {
			t.Fatalf("decode %s: %v", m.Topic, err)
		}
		out = append(out, bundleDoc{topic: m.Topic, device: raw.Device.Identifiers, components: raw.Components})
	}
	return out
}

// publishHubInBundleBatch runs the hub publisher over a central in bundle
// mode with the bridge's boot batch open, on the real go-hamqtt runtime, and
// fails the test on any document the runtime refused: a refusal from a
// per-call publish is logged by PublishHubDiscovery, one from the flush is
// returned by FlushBundles.
func publishHubInBundleBatch(t *testing.T, setup func(*central.Unit)) []bundleDoc {
	t.Helper()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(c); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}
	logs := &warnRecorder{}
	pub := mqtt.NewNoopClient()
	bridge := mqtt.NewBridge(mqtt.BridgeConfig{
		Base: "openccu-loom", CentralName: "ccu-01",
		RawEnabled: true, HADiscoveryEnabled: true, HADiscoveryBundles: true,
		Logger: slog.New(logs),
	}, pub)
	publisher := NewHubMQTTPublisher(reg, mqtt.NewWiring(bridge, nil), nil)
	c.SetSystemInformation(central.SystemInfo{Model: "HomeMatic Central", Serial: "3014F711A0001F0123456789"})
	setup(c)
	c.MarkSouthboundReady()
	bridge.BeginBundleBatch()
	publisher.Start(context.Background())
	t.Cleanup(publisher.Stop)
	publisher.Flush()
	if err := bridge.FlushBundles(context.Background()); err != nil {
		t.Errorf("the flush refused a document: %v", err)
	}
	if r := logs.refusals(); len(r) > 0 {
		t.Errorf("the runtime refused %d hub document(s):\n%s", len(r), strings.Join(r, "\n"))
	}
	return bundleDocs(t, pub.Published())
}

// lastDoc returns the last published document on topic.
func lastDoc(docs []bundleDoc, topic string) (bundleDoc, bool) {
	for i := len(docs) - 1; i >= 0; i-- {
		if docs[i].topic == topic {
			return docs[i], true
		}
	}
	return bundleDoc{}, false
}

func linkedSysvar(name string, vid int, channel string) *hub.Sysvar {
	sv := &hub.Sysvar{Name: name, Vid: vid, ValueType: hmenum.HubValueTypeFloat}
	sv.SetChannel(channel)
	return sv
}

// TestTheHubCardPublishesEveryDocumentInBundleMode pins the hub plane in the
// device-document form, inside the boot batch, on the real runtime: every
// hub node's document is published — they all carry the central's device and
// share it on purpose — and a sysvar or program linked to a physical device
// lands in that device's own document, after its old key was removed from
// the hub document in a document of its own. A hub node whose entities are
// all linked keeps a document that only removes them.
//
// Falsifiability: drop the SharedDevice flag in publishDeviceBundle and the
// second hub document is refused; publish a linked entity under its hub node
// (no placement) and it is missing from its device's document.
func TestTheHubCardPublishesEveryDocumentInBundleMode(t *testing.T) {
	t.Parallel()
	docs := publishHubInBundleBatch(t, func(c *central.Unit) {
		c.HubModel.PutSysvar(&hub.Sysvar{Name: "Anwesenheit", Vid: 4700, ValueType: hmenum.HubValueTypeLogic})
		c.HubModel.PutSysvar(linkedSysvar("Heizung Soll", 4701, "0001ABCD:1"))
		prog := &hub.Program{ID: "1234"}
		prog.Name = "Morgens"
		prog.SetChannel("0001ABCD:2")
		c.HubModel.PutProgram(prog)
	})

	const centralCard = "openccu-loom_central_ccu-01"
	for _, node := range []string{"ccu-01_sysvars", "ccu-01_programs", "ccu-01_messages", "ccu-01_system"} {
		doc, ok := lastDoc(docs, "homeassistant/device/"+node+"/config")
		if !ok {
			t.Errorf("no document for the hub node %s", node)
			continue
		}
		if len(doc.device) != 1 || doc.device[0] != centralCard {
			t.Errorf("%s describes %v, want the central's device alone", node, doc.device)
		}
	}

	device := "homeassistant/device/ccu-01_0001abcd/config"
	devDoc, ok := lastDoc(docs, device)
	if !ok {
		t.Fatalf("the linked entities' device has no document; topics=%v", bundleDocTopics(docs))
	}
	var sysvarKey, programKey string
	for k, c := range devDoc.components {
		if len(c) <= 1 {
			continue
		}
		switch {
		case strings.HasPrefix(k, "sysvar_"):
			sysvarKey = k
		case strings.HasPrefix(k, "program_"):
			programKey = k
		}
	}
	if sysvarKey == "" || programKey == "" {
		t.Fatalf("the device document lacks the linked sysvar or program: keys %v", componentKeys(devDoc.components))
	}

	// The program node holds the linked program only: its document removes
	// it and carries nothing live.
	progDoc, _ := lastDoc(docs, "homeassistant/device/ccu-01_programs/config")
	for k, c := range progDoc.components {
		if len(c) > 1 {
			t.Errorf("the programs document still carries %s live", k)
		}
	}
	// The move: the hub document removed the linked sysvar's key before the
	// device document first carried it.
	hubKey := strings.TrimPrefix(sysvarKey, "sysvar_")
	removedAt, addedAt := -1, -1
	for i, d := range docs {
		if d.topic == "homeassistant/device/ccu-01_sysvars/config" && removedAt < 0 {
			if c, ok := d.components[hubKey]; ok && len(c) == 1 {
				removedAt = i
			}
		}
		if d.topic == device && addedAt < 0 {
			if c, ok := d.components[sysvarKey]; ok && len(c) > 1 {
				addedAt = i
			}
		}
	}
	if removedAt < 0 || removedAt > addedAt {
		t.Errorf("the hub document removed %s at %d, the device document added it at %d; want the removal first", hubKey, removedAt, addedAt)
	}
}

func bundleDocTopics(docs []bundleDoc) []string {
	out := make([]string, 0, len(docs))
	for _, d := range docs {
		out = append(out, d.topic)
	}
	return out
}

func componentKeys(m map[string]map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
