// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"fmt"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// KindCommand is the diagnosis kind of one write to a device: what the CCU
// answered and what the device did afterwards.
const KindCommand = "command"

// Catalogue codes of kind command this classifier emits.
const (
	CodeCommandTargetUnknown      = "command-target-unknown"
	CodeCommandParamsetUnknown    = "command-paramset-unknown"
	CodeCommandParameterUnknown   = "command-parameter-unknown"
	CodeCommandDeviceNotAnswering = "command-device-not-answering"
	CodeCommandConfigPending      = "command-config-pending"
	CodeCommandQueuedForWakeup    = "command-queued-for-wakeup"
	CodeCommandUnconfirmed        = "command-unconfirmed"
	CodeCommandCCUReportedError   = "command-ccu-reported-error"
	CodeCommandCCUUnreachable     = "command-ccu-unreachable"
	CodeCommandReplyLost          = "command-reply-lost"
	CodeCommandTimeout            = "command-timeout"
	CodeCommandCircuitOpen        = "command-circuit-open"
	CodeCommandShed               = "command-shed"
	CodeCommandPermissionDenied   = "command-permission-denied"
)

// CommandOutcome is how the write call ended (signal record v1 of kind
// command, the data module's diagnosis_fixture.schema.json).
type CommandOutcome string

// CommandOutcome values of signal record v1.
const (
	OutcomeOK               CommandOutcome = "ok"
	OutcomeFault            CommandOutcome = "fault"
	OutcomeNoConnection     CommandOutcome = "no_connection"
	OutcomeReplyLost        CommandOutcome = "reply_lost"
	OutcomeTimeout          CommandOutcome = "timeout"
	OutcomeCircuitOpen      CommandOutcome = "circuit_open"
	OutcomeShed             CommandOutcome = "shed"
	OutcomePermissionDenied CommandOutcome = "permission_denied"
)

// InterfaceFamily is the daemon family the write's target belongs to.
type InterfaceFamily string

// InterfaceFamily values of signal record v1.
const (
	FamilyBidCosRF    InterfaceFamily = "bidcos_rf"
	FamilyBidCosWired InterfaceFamily = "bidcos_wired"
	FamilyHmIPRF      InterfaceFamily = "hmip_rf"
	FamilyHmIPWired   InterfaceFamily = "hmip_wired"
	FamilyOther       InterfaceFamily = "other"
)

// WriteMethod is the wire write.
type WriteMethod string

// WriteMethod values of signal record v1.
const (
	MethodSetValue    WriteMethod = "set_value"
	MethodPutParamset WriteMethod = "put_paramset"
)

// ParamsetKind is the paramset a write targets.
type ParamsetKind string

// ParamsetKind values of signal record v1.
const (
	ParamsetValues ParamsetKind = "values"
	ParamsetMaster ParamsetKind = "master"
	ParamsetLink   ParamsetKind = "link"
)

// RxModeSent is the receive mode passed with the call.
type RxModeSent string

// RxModeSent values of signal record v1.
const (
	RxSentNone   RxModeSent = "none"
	RxSentWakeup RxModeSent = "wakeup"
	RxSentBurst  RxModeSent = "burst"
	RxSentOther  RxModeSent = "other"
)

// Confirmation says whether an event confirmed the written value.
type Confirmation string

// Confirmation values of signal record v1.
const (
	ConfirmationConfirmed   Confirmation = "confirmed"
	ConfirmationUnconfirmed Confirmation = "unconfirmed"
	ConfirmationNone        Confirmation = "none"
)

// CommandSignals is signal record v1 of kind command for one write. A nil
// pointer is the record's null.
type CommandSignals struct {
	Outcome       CommandOutcome  `json:"outcome"`
	FaultCode     *int            `json:"fault_code"`
	Interface     InterfaceFamily `json:"interface"`
	Method        WriteMethod     `json:"method"`
	Paramset      ParamsetKind    `json:"paramset"`
	RxModeSent    RxModeSent      `json:"rx_mode_sent"`
	DeviceRxMode  int             `json:"device_rx_mode"`
	Unreach       bool            `json:"unreach"`
	ConfigPending bool            `json:"config_pending"`
	Confirmation  Confirmation    `json:"confirmation"`
}

// validate rejects a value outside the record's vocabulary.
func (s *CommandSignals) validate() error {
	switch s.Outcome {
	case OutcomeOK, OutcomeFault, OutcomeNoConnection, OutcomeReplyLost, OutcomeTimeout,
		OutcomeCircuitOpen, OutcomeShed, OutcomePermissionDenied:
	default:
		return fmt.Errorf("outcome %q", s.Outcome)
	}
	if (s.Outcome == OutcomeFault) != (s.FaultCode != nil) {
		return fmt.Errorf("fault_code %v with outcome %q", s.FaultCode, s.Outcome)
	}
	switch s.Interface {
	case FamilyBidCosRF, FamilyBidCosWired, FamilyHmIPRF, FamilyHmIPWired, FamilyOther:
	default:
		return fmt.Errorf("interface %q", s.Interface)
	}
	switch s.Method {
	case MethodSetValue, MethodPutParamset:
	default:
		return fmt.Errorf("method %q", s.Method)
	}
	switch s.Paramset {
	case ParamsetValues, ParamsetMaster, ParamsetLink:
	default:
		return fmt.Errorf("paramset %q", s.Paramset)
	}
	switch s.RxModeSent {
	case RxSentNone, RxSentWakeup, RxSentBurst, RxSentOther:
	default:
		return fmt.Errorf("rx_mode_sent %q", s.RxModeSent)
	}
	if s.DeviceRxMode < 0 {
		return fmt.Errorf("device_rx_mode %d", s.DeviceRxMode)
	}
	switch s.Confirmation {
	case ConfirmationConfirmed, ConfirmationUnconfirmed, ConfirmationNone:
	default:
		return fmt.Errorf("confirmation %q", s.Confirmation)
	}
	return nil
}

// commandRules are the classifier's rules in the order ClassifyCommand
// tests them; each is its catalogue code's `signal` text. The outcome
// separates most codes; inside one outcome the catalogue's texts fix the
// order: the specific fault codes before the catch-all, and
// command-unconfirmed only when neither config-pending nor
// queued-for-wakeup holds.
var commandRules = []struct {
	code  string
	holds func(s *CommandSignals) bool
}{
	{CodeCommandPermissionDenied, outcomeIs(OutcomePermissionDenied)},
	{CodeCommandShed, outcomeIs(OutcomeShed)},
	{CodeCommandCircuitOpen, outcomeIs(OutcomeCircuitOpen)},
	{CodeCommandCCUUnreachable, outcomeIs(OutcomeNoConnection)},
	{CodeCommandReplyLost, outcomeIs(OutcomeReplyLost)},
	{CodeCommandTimeout, outcomeIs(OutcomeTimeout)},
	{CodeCommandTargetUnknown, func(s *CommandSignals) bool { return s.fault(-2) && s.bidcos() }},
	{CodeCommandParamsetUnknown, func(s *CommandSignals) bool { return s.fault(-3) && s.bidcos() }},
	{CodeCommandParameterUnknown, func(s *CommandSignals) bool {
		return s.fault(-5) && s.Interface == FamilyBidCosRF && s.Method == MethodSetValue &&
			(s.RxModeSent == RxSentNone || s.RxModeSent == RxSentWakeup || s.RxModeSent == RxSentBurst)
	}},
	{CodeCommandDeviceNotAnswering, func(s *CommandSignals) bool {
		return s.fault(-1) && s.Interface == FamilyBidCosRF && s.Unreach
	}},
	{CodeCommandCCUReportedError, outcomeIs(OutcomeFault)},
	{CodeCommandConfigPending, func(s *CommandSignals) bool {
		return s.Outcome == OutcomeOK && s.Interface == FamilyBidCosRF && s.Paramset == ParamsetMaster && s.ConfigPending
	}},
	{CodeCommandQueuedForWakeup, func(s *CommandSignals) bool {
		return s.Outcome == OutcomeOK && s.Interface == FamilyBidCosRF && s.Paramset == ParamsetValues &&
			(s.RxModeSent == RxSentWakeup ||
				(s.RxModeSent == RxSentNone && s.DeviceRxMode&int(hmenum.RxModeWakeup) != 0 && s.DeviceRxMode&int(hmenum.RxModeBurst) == 0))
	}},
	{CodeCommandUnconfirmed, func(s *CommandSignals) bool {
		return s.Outcome == OutcomeOK && s.Confirmation == ConfirmationUnconfirmed
	}},
}

func outcomeIs(o CommandOutcome) func(*CommandSignals) bool {
	return func(s *CommandSignals) bool { return s.Outcome == o }
}

// fault reports a fault answer with code c.
func (s *CommandSignals) fault(c int) bool {
	return s.Outcome == OutcomeFault && s.FaultCode != nil && *s.FaultCode == c
}

// bidcos reports a target served by rfd or hs485d.
func (s *CommandSignals) bidcos() bool {
	return s.Interface == FamilyBidCosRF || s.Interface == FamilyBidCosWired
}

// hasCommandRule reports whether the classifier has a rule for code.
func hasCommandRule(code string) bool {
	for _, r := range commandRules {
		if r.code == code {
			return true
		}
	}
	return false
}

// ClassifyCommand derives the code of one write's signal record, or ""
// when the write raises no diagnosis.
func ClassifyCommand(s CommandSignals) string {
	for _, r := range commandRules {
		if r.holds(&s) {
			return r.code
		}
	}
	return ""
}
