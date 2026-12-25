// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmenum

// IncidentType classifies entries in the incident store.
type IncidentType string

// IncidentType values. The journal is a timeline of diagnoses (ADR 0098):
// a row records a diagnosis opening or clearing, and its code says which.
const (
	// IncidentTypeDiagnosisOpened is recorded when a diagnosis opens or
	// changes its code.
	IncidentTypeDiagnosisOpened IncidentType = "diagnosis_opened"

	// IncidentTypeDiagnosisCleared is recorded when a diagnosis clears, or
	// gives way to another code on the same key.
	IncidentTypeDiagnosisCleared IncidentType = "diagnosis_cleared"
)

// String returns the wire representation.
func (t IncidentType) String() string { return string(t) }

// IncidentSeverity orders incidents for filtering and alerting.
type IncidentSeverity string

// IncidentSeverity values.
const (
	IncidentSeverityInfo     IncidentSeverity = "info"
	IncidentSeverityWarning  IncidentSeverity = "warning"
	IncidentSeverityError    IncidentSeverity = "error"
	IncidentSeverityCritical IncidentSeverity = "critical"
)

// String returns the wire representation.
func (s IncidentSeverity) String() string { return string(s) }

// DeviceTriggerEventType names the domain event types the daemon
// surfaces for non-state device events.
type DeviceTriggerEventType string

// DeviceTriggerEventType values.
const (
	DeviceTriggerEventTypeDeviceError DeviceTriggerEventType = "homematic.device_error"
	DeviceTriggerEventTypeImpulse     DeviceTriggerEventType = "homematic.impulse"
	DeviceTriggerEventTypeKeypress    DeviceTriggerEventType = "homematic.keypress"
)

// String returns the wire representation.
func (t DeviceTriggerEventType) String() string { return string(t) }

// ServiceMessageType is the numeric type the CCU gives an alarm object, as
// the get_service_messages script reads it. What each number means is not
// stated in the open part of the firmware; the names are unverified.
type ServiceMessageType int

// ServiceMessageType values.
const (
	ServiceMessageTypeGeneric       ServiceMessageType = 0
	ServiceMessageTypeSticky        ServiceMessageType = 1
	ServiceMessageTypeConfigPending ServiceMessageType = 2
	ServiceMessageTypeAlarm         ServiceMessageType = 3
	ServiceMessageTypeUpdatePending ServiceMessageType = 4
	ServiceMessageTypeCommunication ServiceMessageType = 5
)

// String returns the lowercase identifier used by the REST API.
func (t ServiceMessageType) String() string {
	switch t {
	case ServiceMessageTypeGeneric:
		return "generic"
	case ServiceMessageTypeSticky:
		return "sticky"
	case ServiceMessageTypeConfigPending:
		return "config_pending"
	case ServiceMessageTypeAlarm:
		return "alarm"
	case ServiceMessageTypeUpdatePending:
		return "update_pending"
	case ServiceMessageTypeCommunication:
		return "communication"
	}
	return "unknown"
}
