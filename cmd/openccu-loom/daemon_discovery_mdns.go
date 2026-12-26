// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"database/sql"
	"log/slog"
	"net"
	"sort"
	"strconv"
	"strings"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/deployment"
	discoverymdns "github.com/SukramJ/openccu-loom/internal/north/discovery/mdns"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// Daemon discovery over mDNS: the service that lets a client find this
// daemon's REST surface on the local network. It is unrelated to the Matter
// bridge's own DNS-SD records, which go-fabric's node facade publishes.

// startMDNSAdvertiser parses the REST listen address, builds the
// daemon-discovery TXT bundle, and starts a multicast advertiser.
// Returns (nil, nil) when the listen address has no usable port
// (Unix socket etc.) so the caller can skip without an error path.
// Returns (nil, err) when the port is malformed or zeroconf fails to
// register; the caller is expected to log and continue (mDNS is a
// convenience, not a hard dependency).
func startMDNSAdvertiser(ctx context.Context, cfg *config.Config, self mdnsSelf, reg *central.Registry, logger *slog.Logger) (discoverymdns.Advertiser, error) {
	svc, ok := mdnsServiceFor(cfg, self, len(reg.Names()), mdnsCCUIdentities(reg))
	if !ok {
		return nil, nil
	}
	adv := discoverymdns.NewMulticast(svc)
	if err := adv.Start(ctx); err != nil {
		return nil, err
	}
	logger.Info("discovery.mdns.started",
		slog.String("service_type", discoverymdns.ServiceType),
		slog.Int("port", svc.Port))
	return adv, nil
}

// mdnsServiceFor builds the mDNS service advertised for client
// auto-discovery from the daemon config. Returns ok=false when the
// REST listen address carries no usable port (mDNS is then skipped).
//
// The TXT bundle gives a discovering client everything it needs to
// reach and label the daemon before authenticating: the API mount
// path, the wire-contract version (mirrors GET /info), whether the
// daemon's own listener is TLS (1 when the daemon serves its own
// certificate, 0 when it listens plain — then TLS, if any, is terminated
// upstream by a reverse proxy / HA ingress), the friendly instance label, a
// pre-auth hint of how many CCUs this daemon serves, and — per
// ADR 0058 — the resolved CCU serial suffixes (`ccus=`), and per ADR 0096
// the key anchors that differ from them (`keys=`). Serials
// resolve during the readiness-gated bring-up and change on live
// adopt, so the record is re-announced at runtime via
// [discoverymdns.Advertiser.UpdateTXT]; `GET /api/v1/system/ccu`
// stays the authoritative post-auth source.
func mdnsServiceFor(cfg *config.Config, self mdnsSelf, centralCount int, ccus mdnsCCUs) (discoverymdns.Service, bool) {
	port, ok := splitListenPort(cfg.North.REST.Listen)
	if !ok {
		return discoverymdns.Service{}, false
	}
	return discoverymdns.Service{
		InstanceName: cfg.North.Discovery.MDNS.InstanceName,
		Port:         port,
		TXT:          mdnsTXT(cfg, self, centralCount, ccus),
	}, true
}

// mdnsSelf is the daemon's self-description as the mDNS record carries
// it: the short form of what `/info` says (ADR 0081). It is built from
// the values `/info` serves — the resolved deployment and the capability
// detector's login paths — so the record cannot say something else.
type mdnsSelf struct {
	kind       deployment.Kind
	tls        bool
	loginPaths []string
	// instanceID is this installation's identity, announced as `id` so a
	// client can tell this daemon from another serving the same CCU
	// (ADR 0058). Empty without a database; the key is then left out.
	instanceID string
}

// mdnsTXTVersion versions the record's key set (RFC 6763 section 6.7).
const mdnsTXTVersion = "1"

// mdnsTXT assembles the TXT bundle. Shared by the initial Register and
// every runtime re-announce so both paths stay identical.
func mdnsTXT(cfg *config.Config, self mdnsSelf, centralCount int, ccus mdnsCCUs) []string {
	tls := "0"
	if self.tls {
		tls = "1"
	}
	txt := []string{
		"txtvers=" + mdnsTXTVersion,
		"path=/api/v1",
		"api_version=" + handlers.APIVersion,
		"tls=" + tls,
		"instance=" + cfg.North.Discovery.MDNS.ResolveInstanceName(),
		"centrals=" + strconv.Itoa(centralCount),
		"deploy=" + string(self.kind),
	}
	if p := self.kind.IngressPath(); p != "" {
		txt = append(txt, "ingress="+p)
	}
	if len(self.loginPaths) > 0 {
		txt = append(txt, "auth="+strings.Join(self.loginPaths, ","))
	}
	if v := mdnsCCUsValue(ccus.serials); v != "" {
		txt = append(txt, "ccus="+v)
	}
	if v := mdnsCCUsValue(ccus.keys); v != "" {
		txt = append(txt, "keys="+v)
	}
	if self.instanceID != "" {
		txt = append(txt, "id="+self.instanceID)
	}
	return txt
}

// resolveInstanceID returns this installation's identity, served on /info
// and announced over mDNS (ADR 0058). Without the database there is none to
// keep, and an id that changed on every start would name nothing — so it
// stays empty, as it does when the read fails.
func resolveInstanceID(ctx context.Context, db *sql.DB, logger *slog.Logger) string {
	if db == nil {
		return ""
	}
	id, err := sqlitestore.InstanceID(ctx, db)
	if err != nil {
		logger.Warn("instance_identity.unavailable", slog.String("err", err.Error()))
		return ""
	}
	return id
}

// listenIsLoopbackOnly reports whether the REST listen address binds a
// loopback address only (127.0.0.0/8, ::1, "localhost"). An empty host
// (":8119") binds every interface and is not loopback-only.
func listenIsLoopbackOnly(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// mdnsCCUsValue joins the resolved serial suffixes sorted and
// comma-separated, dropping whole entries once the TXT string would
// exceed the DNS 255-byte-per-string limit (an invalid record helps
// nobody; the list is best-effort by contract, ADR 0058).
func mdnsCCUsValue(serials []string) string {
	const maxLen = 255 - len("ccus=")
	sorted := make([]string, 0, len(serials))
	for _, sn := range serials {
		if sn != "" {
			sorted = append(sorted, sn)
		}
	}
	sort.Strings(sorted)
	out := ""
	for _, sn := range sorted {
		next := sn
		if out != "" {
			next = out + "," + sn
		}
		if len(next) > maxLen {
			break
		}
		out = next
	}
	return out
}

// mdnsCCUs is what the record says about the configured centrals: their live
// serials (`ccus=`, ADR 0058) and the key anchors that differ from them
// (`keys=`, ADR 0096).
type mdnsCCUs struct {
	serials []string
	keys    []string
}

// mdnsCCUIdentities collects, for every registered central, the canonical
// (last-10, case-preserved) live serial and — when the central has moved to
// new hardware — its key anchor. A client that keyed its setup on the old
// serial finds it in `keys=` and recognises the moved daemon. Unresolved
// centrals are skipped and appear on a later re-announce.
//
// Both values must be the exact strings GET /system/ccu reports (`serial`,
// `key_serial`): the Home Assistant integration de-dupes discovery by
// matching each serial in the TXT against the config entry's unique_id (the
// /system/ccu serial) with a case-sensitive string compare. The lower-cased
// routing form ([central.Registry.SerialSuffix]) never matches an
// upper-case-hex CCU serial, so HA would re-discover an already-integrated
// daemon on every restart.
func mdnsCCUIdentities(reg *central.Registry) mdnsCCUs {
	var out mdnsCCUs
	if reg == nil {
		return out
	}
	for _, name := range reg.Names() {
		sn := reg.CanonicalSerial(name)
		if sn == "" {
			continue
		}
		out.serials = append(out.serials, sn)
		if key := reg.CanonicalKeySerial(name); key != "" && key != sn {
			out.keys = append(out.keys, key)
		}
	}
	return out
}
