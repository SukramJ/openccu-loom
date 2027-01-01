// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package light

import (
	"context"
	"errors"
	"testing"

	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"

	"thingfabric.dev/go-fabric/cluster/spec"
	onoffspec "thingfabric.dev/go-fabric/cluster/spec/onoff"
	"thingfabric.dev/go-fabric/endpoint"
	"thingfabric.dev/go-fabric/im"
	"thingfabric.dev/go-fabric/tlv"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// errNoDefinition marks a command the generated registry does not decode;
// the wire test below must never hit it for OnOff.
var errNoDefinition = errors.New("no generated definition decodes this command")

// generatedFieldsReader is the first step of go-fabric's command-fields
// reader (cluster/wire/appcodec.go, CommandFieldsReader): the request is
// decoded by spec.DecodeRequest, with the generated definition that
// cluster/spec/onoff links into the binary. Its second step, the plain tag
// map for a command without a definition, is an error here.
func generatedFieldsReader(path im.CommandPath, dec *tlv.Decoder, el tlv.Element) (any, error) {
	fields, ok, err := spec.DefinitionsOf(interfaces.MatterProfile()).DecodeRequest(path.ClusterID(), path.CommandID(), dec, el)
	if !ok {
		return nil, errNoDefinition
	}
	return fields, err
}

// encodeOnWithTimedOffInvoke builds an InvokeRequestMessage carrying
// OnOff (0x0006) OnWithTimedOff (0x42) on the given endpoint. The field ids
// are OnOffControl 0, OnTime 1 and OffWaitTime 2 (matter.js
// packages/model/src/standard/elements/on-off.element.ts:51-54).
func encodeOnWithTimedOffInvoke(t *testing.T, ep uint16, control uint8, onTime, offWait uint16) []byte {
	t.Helper()
	enc := tlv.NewEncoder()
	enc.StartStruct(tlv.AnonymousTag())
	enc.PutBool(tlv.ContextTag(0), false) // SuppressResponse
	enc.PutBool(tlv.ContextTag(1), false) // TimedRequest
	enc.StartArray(tlv.ContextTag(2))     // InvokeRequests
	enc.StartStruct(tlv.AnonymousTag())   // CommandDataIB
	enc.StartList(tlv.ContextTag(0))      // CommandPath
	enc.PutUint(tlv.ContextTag(0), uint64(ep))
	enc.PutUint(tlv.ContextTag(1), 0x0006)
	enc.PutUint(tlv.ContextTag(2), 0x42)
	_ = enc.EndContainer()
	enc.StartStruct(tlv.ContextTag(1)) // CommandFields
	enc.PutUint(tlv.ContextTag(0), uint64(control))
	enc.PutUint(tlv.ContextTag(1), uint64(onTime))
	enc.PutUint(tlv.ContextTag(2), uint64(offWait))
	_ = enc.EndContainer()
	_ = enc.EndContainer()
	_ = enc.EndContainer()
	enc.PutUint(tlv.ContextTag(0xFF), uint64(interfaces.MatterProfile().InteractionModelRevision()))
	_ = enc.EndContainer()
	b, err := enc.Bytes()
	if err != nil {
		t.Fatalf("encode InvokeRequest: %v", err)
	}
	return b
}

// TestOnWithTimedOffFromWireReachesTheCCU drives OnWithTimedOff from TLV
// bytes through the IM invoke decode with the generated OnOff definition
// and the real TopologyDispatcher onto the Light's OnOff server, and
// asserts the CCU write and the armed countdown attributes. With the generated
// definition linked, the server receives onoff.OnWithTimedOffRequest, not
// the tag map; a decoder that only knows the map answers the command with
// an error and nothing reaches the CCU.
func TestOnWithTimedOffFromWireReachesTheCCU(t *testing.T) {
	w := &stubWriter{last: -1}
	l, _ := newLightRig(t, "HmIP-BDT:4", w, custom.LightCapabilities{Dimmable: true})
	t.Cleanup(l.Close)
	l.OnLevel(0.0)

	const ep = 2
	top := &endpoint.Topology{Version: interfaces.MatterProfile(), Endpoints: []*endpoint.Endpoint{
		{ID: 0, Version: interfaces.MatterProfile()},
		{ID: ep, Version: interfaces.MatterProfile(), DeviceType: l.MatterDeviceType(), Reachable: true, Source: matterDeviceOf(t, l)},
	}}
	dispatcher := endpoint.NewTopologyDispatcher(top)

	req, err := im.UnmarshalInvokeRequestTLV(tlv.NewDecoder(encodeOnWithTimedOffInvoke(t, ep, 0, 30, 7)), generatedFieldsReader)
	if err != nil {
		t.Fatalf("UnmarshalInvokeRequestTLV: %v", err)
	}
	if len(req.Invokes) != 1 {
		t.Fatalf("decoded %d invocations, want 1", len(req.Invokes))
	}
	inv := req.Invokes[0]
	if _, ok := inv.Fields.(onoffspec.OnWithTimedOffRequest); !ok {
		t.Fatalf("decoded fields are %T, want onoff.OnWithTimedOffRequest — the generated definition is not the decode path", inv.Fields)
	}

	peer := contract.Subject{AuthMode: datatype.AuthModeCASE, Fabric: 1, NodeID: 0x1122}
	path, ok := inv.Path.(im.ConcreteCommandPath)
	if !ok {
		t.Fatalf("decoded path is %T, want a concrete command path", inv.Path)
	}
	res := dispatcher.Invoke(context.Background(), peer, path, inv.Fields)
	if res.Status != contract.StatusSuccess {
		t.Fatalf("OnWithTimedOff status = %v, want Success", res.Status)
	}
	if w.last <= 0 {
		t.Fatalf("CCU write after OnWithTimedOff = %v, want a turn-on level", w.last)
	}
	srv := onOffServer(t, l)
	if v, ok := srv.MatterRead(context.Background(), 0x4001); !ok || v.(uint16) != 30 {
		t.Fatalf("OnTime after wire invoke = (%v, %v), want (30, true)", v, ok)
	}
	if v, ok := srv.MatterRead(context.Background(), 0x4002); !ok || v.(uint16) != 7 {
		t.Fatalf("OffWaitTime after wire invoke = (%v, %v), want (7, true)", v, ok)
	}
}
