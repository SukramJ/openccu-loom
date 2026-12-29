// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"sukramj.dev/go-hmrpc/occulited"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// liteRequirement is what an openccu-lite system needs for one feature.
type liteRequirement struct {
	// never marks a feature the system does not have at all.
	never bool
	// scope is the credential scope that grants the feature; empty means
	// every credential has it.
	scope string
	// logic marks a feature the box has only while its Logic add-on's
	// interface is attached and running (ADR 0097, point 6).
	logic bool
}

// liteFeatureTable is what openccu-lite offers and which scope grants it.
// It is data taken from the box's documented scope and method-tier
// tables: the lite-rpc tiers for device operations, the metadata scopes
// for names and rooms, the system scopes for management. Features that
// need ReGa (the inbox, alarm messages, the com-test, the astro position,
// safe mode) or an acknowledge the box does not offer are never available.
// System variables and programs come from the Logic add-on while it runs,
// under the device-control scope (ADR 0097, point 6); their change times
// are not kept across restarts (only a CCU connection installs the
// system-variable history) and no ValueChange push exists. Every hmenum.Feature
// has a row (TestLiteFeatureTableCoversEveryKey).
var liteFeatureTable = map[hmenum.Feature]liteRequirement{
	hmenum.FeatureHubSysvars:              {logic: true, scope: occulited.ScopeRPCOperate},
	hmenum.FeatureHubSysvarsPush:          {never: true},
	hmenum.FeatureHubSysvarsChangeTime:    {never: true},
	hmenum.FeatureHubPrograms:             {logic: true, scope: occulited.ScopeRPCOperate},
	hmenum.FeatureHubAlarmMessages:        {never: true},
	hmenum.FeatureHubInbox:                {never: true},
	hmenum.FeatureHubServiceMessages:      {scope: occulited.ScopeSystemRead},
	hmenum.FeatureHubServiceMessagesAck:   {never: true},
	hmenum.FeatureHubServiceMessagesMute:  {scope: occulited.ScopeRPCAdmin},
	hmenum.FeatureHubSystemUpdate:         {scope: occulited.ScopeSystemRead},
	hmenum.FeatureHubSystemUpdateInstall:  {scope: occulited.ScopePower},
	hmenum.FeatureSystemBackupCreate:      {scope: occulited.ScopeBackup},
	hmenum.FeatureSystemBackupRestore:     {scope: occulited.ScopePower},
	hmenum.FeatureSystemReboot:            {scope: occulited.ScopePower},
	hmenum.FeatureSystemPowerOff:          {scope: occulited.ScopePower},
	hmenum.FeatureSystemRecoveryMode:      {scope: occulited.ScopePower},
	hmenum.FeatureSystemSafeMode:          {never: true},
	hmenum.FeatureSystemPosition:          {never: true},
	hmenum.FeatureSystemAuthDelegation:    {}, // uses the operator's own account credentials
	hmenum.FeatureDeviceControl:           {scope: occulited.ScopeRPCOperate},
	hmenum.FeatureDeviceConfigure:         {scope: occulited.ScopeRPCConfigure},
	hmenum.FeatureDeviceAdmin:             {scope: occulited.ScopeRPCAdmin},
	hmenum.FeatureDeviceFirmwareUpdate:    {scope: occulited.ScopeRPCAdmin},
	hmenum.FeatureDeviceFirmwareFiles:     {never: true}, // the box manages them on its Updates page
	hmenum.FeatureDeviceCommunicationTest: {never: true},
	hmenum.FeatureDeviceRename:            {scope: occulited.ScopeMetaWrite},
	hmenum.FeatureTaxonomyRead:            {scope: occulited.ScopeMetaRead},
	hmenum.FeatureTaxonomyAssign:          {scope: occulited.ScopeMetaWrite},
	hmenum.FeatureTaxonomyEdit:            {scope: occulited.ScopeMetaWrite},
	hmenum.FeatureTaxonomyTree:            {scope: occulited.ScopeMetaWrite},
	hmenum.FeatureHeatingGroupsRead:       {scope: occulited.ScopeSystemRead},
	hmenum.FeatureHeatingGroupsWrite:      {scope: occulited.ScopeSystemWrite},
	hmenum.FeatureInstallMode:             {scope: occulited.ScopeRPCConfigure},
	hmenum.FeatureInstallModeLocal:        {scope: occulited.ScopeRPCAdmin},
	hmenum.FeatureRadioDutyCycle:          {scope: occulited.ScopeRPCRead},
	hmenum.FeatureConnectivity:            {scope: occulited.ScopeRPCRead},
}

// logicAddonState is what a central knows of the box's Logic add-on.
type logicAddonState int

const (
	// logicAbsent: the box does not list the add-on's interface.
	logicAbsent logicAddonState = iota
	// logicDown: the interface is attached, but not connected.
	logicDown
	// logicRunning: the interface is connected.
	logicRunning
)

// liteFeatures derives an openccu-lite central's feature set from the
// scopes its credential is granted (already expanded) and the Logic
// add-on's state. A box without the add-on does not offer what it
// provides; an installed add-on that does not run says so, unless the
// credential lacks the scope anyway, which a running add-on would not
// cure.
func liteFeatures(granted map[string]bool, logic logicAddonState) central.Features {
	states := make(map[hmenum.Feature]central.FeatureState, len(liteFeatureTable))
	for k, req := range liteFeatureTable {
		switch {
		case req.never, req.logic && logic == logicAbsent:
			states[k] = central.FeatureState{Reason: hmenum.FeatureReasonNotSupported}
		case req.scope != "" && !granted[req.scope]:
			states[k] = central.FeatureState{Reason: hmenum.FeatureReasonMissingScope, Scope: req.scope}
		case req.logic && logic != logicRunning:
			states[k] = central.FeatureState{Reason: hmenum.FeatureReasonAddonNotRunning, Addon: string(logicInterface)}
		default:
			states[k] = central.FeatureState{Available: true}
		}
	}
	return central.NewFeatures(hmenum.SystemTypeOpenCCULite, hmenum.SystemVariantOpenCCULite, states)
}
