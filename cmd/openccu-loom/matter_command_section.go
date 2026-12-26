// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"thingfabric.dev/go-fabric/diagreport"
	fabricendpoint "thingfabric.dev/go-fabric/endpoint"

	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/internal/store/matterendpoint"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
)

// matterSectionSource and matterSectionTitle name the daemon's section in
// a Matter report: the CCU's side of the same operation.
const (
	matterSectionSource = "openccu-loom"
	matterSectionTitle  = "CCU"
)

// matterCommandSlack widens the Matter report's window on both sides when
// the daemon cuts its own view: a write the Matter handler started just
// before the report's window, and the CCU's answer or event just after
// it, belong to the same operation.
const matterCommandSlack = 5 * time.Second

// commandSpanCutter cuts and keeps the daemon's command report over a
// span (diagnosis.Reports.CutCommandSpan).
type commandSpanCutter interface {
	CutCommandSpan(ctx context.Context, central, address string, start, end time.Time, trigger string) (hmapi.DiagnosticReport, error)
}

// endpointLister lists the stored endpoint identities of one central
// (matterendpoint.Store.ListEndpoints).
type endpointLister interface {
	ListEndpoints(ctx context.Context, scope string) ([]fabricendpoint.Record, error)
}

// matterCommandSection is the daemon's source of the CCU section in the
// Matter bridge's command reports. A command report names one bridged
// endpoint; the section names the CCU device behind it, the daemon's
// write outcome for it, and refers to the daemon's own command report
// over the same window, which it cuts and keeps for that purpose.
type matterCommandSection struct {
	reports   commandSpanCutter
	endpoints endpointLister
	centrals  func() []string
	logger    *slog.Logger
}

// source is the section source registered on each node for the command
// kind.
func (s *matterCommandSection) source(ctx context.Context, r *diagreport.Report) []diagreport.Section {
	if r == nil || r.Command == nil {
		return nil
	}
	key, ok := s.endpointKey(ctx, r.Command.Endpoint)
	if !ok {
		return nil
	}
	start := r.Start
	if !r.Command.Since.IsZero() && r.Command.Since.Before(start) {
		start = r.Command.Since
	}
	// The daemon's report covers the whole device: one Matter endpoint
	// stands for one device, and its handlers may write to another
	// channel of it than the one the endpoint's source lives on.
	rep, err := s.reports.CutCommandSpan(ctx, key.CentralName, key.DeviceAddress,
		start.Add(-matterCommandSlack), r.End.Add(matterCommandSlack), hmapi.ReportTriggerMatter)
	if err != nil {
		s.logger.Debug("matter.diagnostic_report.command_section",
			slog.Int("endpoint", int(r.Command.Endpoint)), slog.String("err", err.Error()))
		return nil
	}
	sec := diagreport.Section{
		Source: matterSectionSource,
		Title:  matterSectionTitle,
		Attrs:  commandSectionAttrs(&key, &rep),
	}
	if rep.ID != "" {
		sec.Ref = &diagreport.SectionRef{ID: rep.ID, Path: "api/v1/diagnostic-reports/" + rep.ID}
	}
	return []diagreport.Section{sec}
}

// endpointKey finds the source key of the bridged endpoint number ep
// among the endpoint identities the daemon stored for its centrals.
func (s *matterCommandSection) endpointKey(ctx context.Context, ep uint16) (matterendpoint.SourceKey, bool) {
	for _, central := range s.centrals() {
		recs, err := s.endpoints.ListEndpoints(ctx, central)
		if err != nil {
			s.logger.Debug("matter.diagnostic_report.endpoint_lookup",
				slog.String("central", central), slog.String("err", err.Error()))
			continue
		}
		for i := range recs {
			if uint16(recs[i].EndpointID) != ep {
				continue
			}
			if k, ok := recs[i].Key.(matterendpoint.SourceKey); ok {
				return k, true
			}
		}
	}
	return matterendpoint.SourceKey{}, false
}

// commandSectionAttrs renders the daemon's report as the section's
// attributes: the device, the code the report's diagnosis names, and the
// decisive write — the newest one that did not end ok, else the newest.
func commandSectionAttrs(key *matterendpoint.SourceKey, rep *hmapi.DiagnosticReport) []diagreport.Attr {
	attrs := []diagreport.Attr{
		{Key: "central", Value: key.CentralName},
		{Key: "device", Value: key.DeviceAddress},
		{Key: "channel", Value: strconv.Itoa(key.ChannelNo)},
	}
	if t := rep.Target; t != nil {
		if t.Model != "" {
			attrs = append(attrs, diagreport.Attr{Key: "model", Value: t.Model})
		}
		attrs = append(attrs,
			diagreport.Attr{Key: "unreach", Value: strconv.FormatBool(t.Unreach)},
			diagreport.Attr{Key: "config_pending", Value: strconv.FormatBool(t.ConfigPending)})
		if t.DutyCycle != nil {
			attrs = append(attrs, diagreport.Attr{Key: "duty_cycle", Value: strconv.FormatBool(*t.DutyCycle)})
		}
		if t.Phase != "" {
			attrs = append(attrs, diagreport.Attr{Key: "phase", Value: t.Phase})
		}
	}
	if rep.Diagnosis != nil && rep.Diagnosis.Code != "" {
		attrs = append(attrs, diagreport.Attr{Key: "code", Value: rep.Diagnosis.Code})
	}
	attrs = append(attrs, diagreport.Attr{Key: "writes", Value: strconv.Itoa(len(rep.Commands))})
	if c := decisiveCommand(rep.Commands); c != nil {
		attrs = append(attrs,
			diagreport.Attr{Key: "outcome", Value: c.Outcome},
			diagreport.Attr{Key: "duration", Value: time.Duration(c.DurationMS * float64(time.Millisecond)).String()})
		if msg := commandError(c); msg != "" {
			attrs = append(attrs, diagreport.Attr{Key: "error", Value: msg})
		}
	}
	return attrs
}

// decisiveCommand is the newest write that did not end ok, else the
// newest write; nil when the window holds none. Commands are oldest
// first (diagnosis.CommandCut.Writes).
func decisiveCommand(cmds []hmapi.ReportCommand) *hmapi.ReportCommand {
	for i := len(cmds) - 1; i >= 0; i-- {
		if cmds[i].Outcome != string(diagnosis.OutcomeOK) {
			return &cmds[i]
		}
	}
	if n := len(cmds); n > 0 {
		return &cmds[n-1]
	}
	return nil
}

// commandError is the write's fault text: the CCU's fault message, else
// the transport error.
func commandError(c *hmapi.ReportCommand) string {
	if c.FaultMessage != "" {
		return c.FaultMessage
	}
	return c.Error
}
