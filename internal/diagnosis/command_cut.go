// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// DefaultCommandWindow is how far back a command report reaches when the
// caller names no window.
const DefaultCommandWindow = 10 * time.Minute

// Placeholder names of the command codes beyond the reachability ones.
const (
	phAddress      = "address"
	phParameter    = "parameter"
	phFaultCode    = "fault_code"
	phFaultMessage = "fault_message"
)

// CommandCut is the content of a cut of kind command.
type CommandCut struct {
	// Address is the device or channel address the cut is for; Device is
	// its device part.
	Address string
	Device  string
	Channel *int
	// Target is the device model's view of the device at the cut.
	Target DeviceFlags
	Known  bool
	// TargetInterfaceID is the interface the device model holds the device
	// on; empty when it does not hold it.
	TargetInterfaceID string
	// Writes are the writes of the window, oldest first.
	Writes []commandView
	// Decisive is the write the cut's diagnosis rests on: the newest one
	// that raised a code; nil when none did.
	Decisive *commandView
}

// CutCommand cuts a report of kind command for address (a device or a
// channel address) over the window ending now. Its diagnosis is the
// newest write in the window that raised a code. It pins nothing.
func (r *Recorder) CutCommand(address string, window time.Duration) (Cut, bool) {
	if !r.active() {
		return Cut{}, false
	}
	if window <= 0 {
		window = DefaultCommandWindow
	}
	end := r.now()
	return r.CutCommandSpan(address, end.Add(-window), end, hmapi.ReportTriggerOnDemand)
}

// CutCommandSpan cuts a report of kind command for address over the
// span from start to end, cut for trigger. An end past now is cut at now,
// so the report never claims a time the ring has not seen yet; a start
// after the end is moved to it.
func (r *Recorder) CutCommandSpan(address string, start, end time.Time, trigger string) (Cut, bool) {
	if !r.active() {
		return Cut{}, false
	}
	if now := r.now(); end.IsZero() || end.After(now) {
		end = now
	}
	if start.After(end) {
		start = end
	}
	device, channel := splitAddress(address)
	cc := &CommandCut{Address: address, Device: device, Channel: channel}
	cc.Writes = r.commands.window(device, channel, start, end, r.devices)

	r.mu.Lock()
	defer r.mu.Unlock()
	// The device model holds a device on one interface; the newest write
	// names it, else every configured interface is asked.
	ifaces := make([]string, 0, len(r.topology)+1)
	if n := len(cc.Writes); n > 0 {
		ifaces = append(ifaces, cc.Writes[n-1].interfaceID)
	}
	for _, it := range r.topology {
		ifaces = append(ifaces, it.ID)
	}
	if r.devices != nil {
		for _, id := range ifaces {
			if f, ok := r.devices(id, device); ok {
				cc.Target, cc.Known, cc.TargetInterfaceID = f, true, id
				break
			}
		}
	}
	for i := len(cc.Writes) - 1; i >= 0; i-- {
		if cc.Writes[i].code != "" {
			v := cc.Writes[i]
			cc.Decisive = &v
			break
		}
	}
	var d *hmevent.Diagnosis
	if cc.Decisive != nil {
		if dd, ok := r.commandDiagnosis(cc.Decisive); ok {
			d = &dd
		}
	}
	c := r.cutLocked(newReportID(), cc.TargetInterfaceID, trigger, start, end, d)
	c.Kind = KindCommand
	c.Command = cc
	c.Outcome = hmapi.ReportOutcomeSucceeded
	if d != nil {
		c.Outcome = hmapi.ReportOutcomeFailed
	}
	return c, true
}

// commandDiagnosis is the diagnosis a write's code names, scoped to its
// device.
func (r *Recorder) commandDiagnosis(v *commandView) (hmevent.Diagnosis, bool) {
	e, ok := r.cat.entry(v.code)
	if !ok {
		return hmevent.Diagnosis{}, false
	}
	values := map[string]string{
		phCentral:     r.central,
		phInterfaceID: v.interfaceID,
		phAddress:     v.address,
	}
	if len(v.parameters) == 1 {
		values[phParameter] = v.parameters[0]
	}
	if v.faultCode != nil {
		values[phFaultCode] = strconv.Itoa(*v.faultCode)
		values[phFaultMessage] = v.faultText
	}
	ph := map[string]string{}
	for _, name := range e.Placeholders {
		if val := values[name]; val != "" {
			ph[name] = val
		}
	}
	return hmevent.Diagnosis{
		Key:            r.central + "/" + KindCommand + "/" + v.device,
		Code:           v.code,
		Parent:         r.cat.parents(v.code),
		Kind:           KindCommand,
		Severity:       e.Severity,
		Responsibility: e.Responsibility,
		Shared:         slices.Clone(e.Shared),
		Likely:         e.Likely,
		Scope:          hmevent.DiagnosisScope{CentralName: r.central, InterfaceID: v.interfaceID, Device: v.device},
		Placeholders:   ph,
		State:          hmevent.DiagnosisOpen,
	}, true
}

// commandTargetOf renders the cut's target.
func commandTargetOf(cc *CommandCut, phase string) *hmapi.ReportTarget {
	t := &hmapi.ReportTarget{Address: cc.Address, InterfaceID: cc.TargetInterfaceID, Known: cc.Known, Phase: phase}
	if cc.Known {
		t.Model = cc.Target.Model
		t.RxMode = cc.Target.RxMode
		t.Unreach = cc.Target.Unreach
		t.ConfigPending = cc.Target.ConfigPending
		t.DutyCycle = cc.Target.DutyCycle
	}
	return t
}

// commandsOf renders the cut's writes.
func commandsOf(cc *CommandCut) []hmapi.ReportCommand {
	out := make([]hmapi.ReportCommand, 0, len(cc.Writes))
	for i := range cc.Writes {
		v := &cc.Writes[i]
		out = append(out, hmapi.ReportCommand{
			At:            v.at.UTC(),
			DurationMS:    float64(v.duration.Microseconds()) / 1000,
			InterfaceID:   v.interfaceID,
			Address:       v.address,
			Method:        string(v.method),
			Paramset:      string(v.paramset),
			ParamsetKey:   v.key,
			Parameters:    nonNilSlice(slices.Clone(v.parameters)),
			RxMode:        v.rxRaw,
			Surface:       string(v.surface),
			Outcome:       string(v.outcome),
			FaultCode:     v.faultCode,
			FaultMessage:  v.faultText,
			Error:         v.errText,
			Confirmation:  string(v.confirmation),
			Unreach:       v.unreach,
			ConfigPending: v.configPending,
			Code:          v.code,
		})
	}
	return out
}

// commandEvidence lists the decisive write's signal record, one line per
// field.
func commandEvidence(cc *CommandCut) []string {
	ev := []string{}
	if cc.Decisive == nil {
		return ev
	}
	s, ok := cc.Decisive.signals()
	if !ok {
		return ev
	}
	fields := map[string]string{
		"outcome":        string(s.Outcome),
		"interface":      string(s.Interface),
		"method":         string(s.Method),
		"paramset":       string(s.Paramset),
		"rx_mode_sent":   string(s.RxModeSent),
		"device_rx_mode": strconv.Itoa(s.DeviceRxMode),
		"unreach":        strconv.FormatBool(s.Unreach),
		"config_pending": strconv.FormatBool(s.ConfigPending),
		"confirmation":   string(s.Confirmation),
	}
	if s.FaultCode != nil {
		fields["fault_code"] = strconv.Itoa(*s.FaultCode)
	}
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		ev = append(ev, cc.Decisive.address+": "+k+"="+fields[k])
	}
	return ev
}

// publicCommands redacts the target and the writes of a command report by
// the shared rule list: an address is a device token, free text is
// scrubbed, and the model and the parameter names follow their keys'
// classes there.
func publicCommands(r *hmapi.DiagnosticReport, red *Redactor) {
	if t := r.Target; t != nil {
		t.Address = red.Attr("address", t.Address)
		t.InterfaceID = red.Text(t.InterfaceID)
		t.Model = red.Attr("model", t.Model)
	}
	for i := range r.Commands {
		c := &r.Commands[i]
		c.Address = red.Attr("address", c.Address)
		c.InterfaceID = red.Text(c.InterfaceID)
		if c.Paramset == string(ParamsetLink) {
			c.ParamsetKey = red.Attr("address", c.ParamsetKey)
		}
		for j, p := range c.Parameters {
			c.Parameters[j] = red.Attr("parameter", p)
		}
		c.FaultMessage = red.Text(c.FaultMessage)
		c.Error = red.Text(c.Error)
	}
}

// markdownCommands renders the target and the writes of a command report.
func markdownCommands(w mdWriter, r *hmapi.DiagnosticReport) {
	if t := r.Target; t != nil {
		w("\n### Device\n\n- address `%s`", t.Address)
		if !t.Known {
			w(" (not in the device model)\n")
		} else {
			w(", model `%s`, rx_mode %d, unreach=%t, config_pending=%t", t.Model, t.RxMode, t.Unreach, t.ConfigPending)
			if t.DutyCycle != nil {
				w(", duty_cycle=%t", *t.DutyCycle)
			}
			w("\n")
		}
		if t.Phase != "" {
			w("- central phase: %s\n", t.Phase)
		}
	}
	if len(r.Commands) == 0 {
		if r.Target != nil {
			w("\n_No write to the device in the window._\n")
		}
		return
	}
	w("\n### Writes\n\n| Time | Surface | Method | Address | Parameters | ms | Outcome | Confirmation | Code |\n|---|---|---|---|---|---|---|---|---|\n")
	for i := range r.Commands {
		c := &r.Commands[i]
		outcome := c.Outcome
		switch {
		case c.FaultCode != nil:
			outcome = fmt.Sprintf("fault %d %s", *c.FaultCode, c.FaultMessage)
		case c.Error != "":
			outcome += " " + c.Error
		}
		w("| %s | %s | %s %s | `%s` | %s | %.1f | %s | %s | %s |\n", c.At.Format("15:04:05.000"), c.Surface, c.Method, c.Paramset,
			c.Address, cell(strings.Join(c.Parameters, ", ")), c.DurationMS, cell(outcome), c.Confirmation, c.Code)
	}
}
