// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build chiptool

package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric-ui/fabricui"
)

// ExposureItem is one row of go-fabric-ui's selection list
// (GET /api/v1/node/exposure) as the chip-tool suite reads it: the
// item's key, loom's source-key columns (`fields` central / device /
// channel / kind / key) and the verdict. Decoded here from the wire
// shape rather than imported — the harness talks to the daemon-under-test
// only through its REST/chip-tool surface, never by importing
// daemon-internal packages.
type ExposureItem struct {
	Key           string
	DeviceAddress string
	ChannelNo     int
	DPKind        string
	DPKey         string
	Enabled       bool
	// Mappable is the verdict's state: mappable | partially_mappable |
	// unmappable.
	Mappable string
	Clusters []uint32
}

// nodeItem is go-fabric-ui's Item on the wire.
type nodeItem struct {
	Key     string            `json:"key"`
	Enabled bool              `json:"enabled"`
	Fields  map[string]string `json:"fields"`
	Verdict struct {
		State    string   `json:"state"`
		Clusters []uint32 `json:"clusters"`
	} `json:"verdict"`
}

func (n nodeItem) item() ExposureItem {
	ch, _ := strconv.Atoi(n.Fields["channel"])
	return ExposureItem{
		Key:           n.Key,
		DeviceAddress: n.Fields["device"],
		ChannelNo:     ch,
		DPKind:        n.Fields["kind"],
		DPKey:         n.Fields["key"],
		Enabled:       n.Enabled,
		Mappable:      n.Verdict.State,
		Clusters:      n.Verdict.Clusters,
	}
}

// FetchExposable GETs the current selection list and fails the test on
// anything but 200.
func (b *Bridge) FetchExposable(t *testing.T) []ExposureItem {
	t.Helper()
	items, err := b.fetchExposable(context.Background(), t)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

// fetchExposable GETs the current selection list. Returns an error
// when the daemon does not answer 200 so callers can decide whether
// to Fatal or degrade to a skip.
func (b *Bridge) fetchExposable(ctx context.Context, t *testing.T) ([]ExposureItem, error) {
	t.Helper()
	var list struct {
		Items []nodeItem `json:"items"`
	}
	status := b.restGetCtx(ctx, t, "/api/v1/node/exposure", &list)
	if status != http.StatusOK {
		return nil, fmt.Errorf("GET /node/exposure: status=%d", status)
	}
	out := make([]ExposureItem, 0, len(list.Items))
	for _, it := range list.Items {
		out = append(out, it.item())
	}
	return out, nil
}

// fetchExposableCtx is fetchExposable without a testing.T, for the
// harness's own bring-up.
func (b *Bridge) fetchExposableCtx(ctx context.Context) ([]ExposureItem, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.RESTBase()+"/api/v1/node/exposure", http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("build list request: %w", err)
	}
	req.Header.Set("Authorization", b.AuthHeader())
	req.Header.Set(fabricui.RequestHeader, "1")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET /node/exposure: %w", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET /node/exposure: status=%d body=%s", resp.StatusCode, body)
	}
	var list struct {
		Items []nodeItem `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("parse selection list: %w", err)
	}
	out := make([]ExposureItem, 0, len(list.Items))
	for _, it := range list.Items {
		out = append(out, it.item())
	}
	return out, nil
}

// EndpointSource is the CCU-side source of one bridged endpoint: loom's
// source key (internal/store/matterendpoint, SourceKey.String) taken apart.
type EndpointSource struct {
	DeviceAddress string
	ChannelNo     int
	DPKind        string
	DPKey         string
}

// Address is the channel address, ADDRESS:CHANNEL.
func (s EndpointSource) Address() string { return fmt.Sprintf("%s:%d", s.DeviceAddress, s.ChannelNo) }

// EndpointSource reads which channel and data point the daemon built a bridged
// endpoint from. go-fabric-ui's endpoint list carries it as `source.key`,
// `central|address|channel|kind|key`. The endpoint's SerialNumber names the
// device only, which is not enough for a device with two buttons.
func (b *Bridge) EndpointSource(ctx context.Context, t *testing.T, endpointID uint16) (EndpointSource, bool) {
	t.Helper()
	var list struct {
		Endpoints []struct {
			EndpointID uint16            `json:"endpoint_id"`
			Source     map[string]string `json:"source"`
		} `json:"endpoints"`
	}
	if status := b.restGetCtx(ctx, t, "/api/v1/node/endpoints", &list); status != http.StatusOK {
		t.Logf("GET /node/endpoints: status=%d", status)
		return EndpointSource{}, false
	}
	for _, e := range list.Endpoints {
		if e.EndpointID == endpointID {
			return parseEndpointSource(e.Source["key"])
		}
	}
	return EndpointSource{}, false
}

func parseEndpointSource(key string) (EndpointSource, bool) {
	parts := strings.Split(key, "|")
	if len(parts) != 5 {
		return EndpointSource{}, false
	}
	ch, err := strconv.Atoi(parts[2])
	if err != nil {
		return EndpointSource{}, false
	}
	return EndpointSource{DeviceAddress: parts[1], ChannelNo: ch, DPKind: parts[3], DPKey: parts[4]}, true
}

// ResolveCCUAddress resolves a bridged Matter endpoint to the channel address
// and dp_key to inject into or read from on the CCU: the enabled exposure
// (GET /api/v1/node/exposure) of the endpoint's own channel that carries the
// cluster ([Bridge.EndpointSource]). clusterID 0 takes any cluster.
//
// A cluster can come from another channel of the device, as a meter or the
// battery does. Then the device's exposures decide, but only when they name
// one channel; with several the endpoint has no answer and ok is false.
//
// preferDPKeys names the parameters wanted when several carry the cluster, for
// example the lock's own LOCK_TARGET_LEVEL.
func (b *Bridge) ResolveCCUAddress(ctx context.Context, t *testing.T, endpointID, clusterID uint16, preferDPKeys ...string) (address, dpKey string, ok bool) {
	t.Helper()
	src, ok := b.EndpointSource(ctx, t, endpointID)
	if !ok {
		return "", "", false
	}
	items, err := b.fetchExposable(ctx, t)
	if err != nil {
		t.Logf("ResolveCCUAddress: %v", err)
		return "", "", false
	}
	pick, err := pickExposure(items, src, clusterID, preferDPKeys)
	if err != nil {
		t.Logf("ResolveCCUAddress: endpoint %d (%s): %v", endpointID, src.Address(), err)
		return "", "", false
	}
	return fmt.Sprintf("%s:%d", pick.DeviceAddress, pick.ChannelNo), pick.DPKey, true
}

// pickExposure is the choice [Bridge.ResolveCCUAddress] documents.
func pickExposure(items []ExposureItem, src EndpointSource, clusterID uint16, preferDPKeys []string) (ExposureItem, error) {
	var own, other []ExposureItem
	for _, it := range items {
		if !it.Enabled || it.DeviceAddress != src.DeviceAddress {
			continue
		}
		if clusterID != 0 && !HasCluster(it.Clusters, uint32(clusterID)) {
			continue
		}
		if it.ChannelNo == src.ChannelNo {
			own = append(own, it)
		} else {
			other = append(other, it)
		}
	}
	preferred := func(it ExposureItem) bool { return slices.Contains(preferDPKeys, it.DPKey) }
	if len(own) > 0 {
		if i := slices.IndexFunc(own, preferred); i >= 0 {
			return own[i], nil
		}
		if i := slices.IndexFunc(own, func(it ExposureItem) bool { return it.DPKey == src.DPKey }); i >= 0 {
			return own[i], nil
		}
		return own[0], nil
	}
	if slices.ContainsFunc(other, preferred) {
		other = slices.DeleteFunc(other, func(it ExposureItem) bool { return !preferred(it) })
	}
	if len(other) == 0 {
		return ExposureItem{}, fmt.Errorf("no enabled exposure of the device carries cluster 0x%04X", clusterID)
	}
	for _, it := range other {
		if it.ChannelNo != other[0].ChannelNo {
			return ExposureItem{}, fmt.Errorf("cluster 0x%04X comes from channel %d or %d of the device", clusterID, other[0].ChannelNo, it.ChannelNo)
		}
	}
	return other[0], nil
}

// FireDeviceEventEnum injects a device-originated ENUM change identified by
// its VALUE_LIST label. It reads the parameter's VALUE_LIST off the daemon
// (GET /devices/{dev}/channels/{ch}/data-points/{param}) and fires the
// resolved 0-based index — mirroring how a real CCU delivers an ENUM event
// (always the numeric index, never the label). A label-valued inject is
// silently wrong: godevccu / the daemon coerce an unrecognised string to
// index 0, so e.g. firing "LOCKED" lands as UNKNOWN(0) rather than LOCKED(1).
// address is ADDRESS:CHANNEL.
func (b *Bridge) FireDeviceEventEnum(t *testing.T, address, param, label string) error {
	t.Helper()
	dev, ch, ok := splitChannelAddress(address)
	if !ok {
		return fmt.Errorf("bad channel address %q", address)
	}
	var dp struct {
		ValueList []string `json:"value_list"`
	}
	path := fmt.Sprintf("/api/v1/devices/%s/channels/%s/data-points/%s", dev, ch, param)
	if status := b.RESTGet(t, path, &dp); status != http.StatusOK {
		return fmt.Errorf("GET %s: status=%d", path, status)
	}
	idx := -1
	for i, v := range dp.ValueList {
		if v == label {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("ENUM label %q not in VALUE_LIST %v for %s on %s", label, dp.ValueList, param, address)
	}
	return b.CCU.FireDeviceEvent(address, param, idx)
}

// splitChannelAddress splits an ADDRESS:CHANNEL string into its device
// address and channel-number components on the final colon.
func splitChannelAddress(address string) (dev, ch string, ok bool) {
	i := strings.LastIndex(address, ":")
	if i <= 0 || i == len(address)-1 {
		return "", "", false
	}
	return address[:i], address[i+1:], true
}

// CCUAddressForCluster discovers a bridged endpoint whose Descriptor
// ServerList advertises clusterID, then resolves it to a CCU
// (address, dp_key) pair via [Bridge.ResolveCCUAddress]. This is the
// entry point send/receive table rows use to go from "I want to test
// the OnOff cluster" to "here is the CCU-side channel to inject/
// assert against" without hand-picking a fixture device.
//
// Endpoint discovery mirrors clusters_test.go's
// discoverEndpointsWith: one wildcard Descriptor.ServerList read
// across every endpoint (EP 0xFFFF) rather than N per-endpoint reads
// — sequential per-EP reads accumulate CASE sessions on the daemon
// and start timing out past ~25 endpoints. The logic is duplicated
// here (instead of imported) because that helper lives in the
// _test.go-only `chiptool` package, which this harness package
// cannot import.
func (b *Bridge) CCUAddressForCluster(ctx context.Context, t *testing.T, clusterID uint16) (endpointID uint16, address, dpKey string, ok bool) {
	t.Helper()
	ctl := b.SharedCtl
	if ctl == nil {
		return 0, "", "", false
	}
	out, err := ctl.ReadAttr(ctx, t, "descriptor", "server-list", 0xFFFF)
	if err != nil {
		return 0, "", "", false
	}
	perEP := ServerListIDsPerEndpoint(out)
	eps := make([]uint16, 0, len(perEP))
	for ep := range perEP {
		eps = append(eps, ep)
	}
	sort.Slice(eps, func(i, j int) bool { return eps[i] < eps[j] })

	cluster32 := uint32(clusterID)
	for _, ep := range eps {
		if !HasCluster(perEP[ep], cluster32) {
			continue
		}
		addr, dp, resolved := b.ResolveCCUAddress(ctx, t, ep, clusterID)
		if resolved {
			return ep, addr, dp, true
		}
	}
	return 0, "", "", false
}
