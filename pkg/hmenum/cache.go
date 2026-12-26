// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmenum

// CacheType identifies one of the daemon's internal caches.
type CacheType string

// CacheType values.
const (
	CacheTypeDeviceDescription   CacheType = "device_description"
	CacheTypeParamsetDescription CacheType = "paramset_description"
	CacheTypeData                CacheType = "data"
	CacheTypeDetails             CacheType = "details"
	CacheTypeVisibility          CacheType = "visibility"
)

// String returns the wire representation.
func (c CacheType) String() string { return string(c) }

// CacheInvalidationReason explains why a cache was invalidated.
type CacheInvalidationReason string

// CacheInvalidationReason values.
const (
	CacheInvalidationReasonDeviceAdded   CacheInvalidationReason = "device_added"
	CacheInvalidationReasonDeviceRemoved CacheInvalidationReason = "device_removed"
	CacheInvalidationReasonDeviceUpdated CacheInvalidationReason = "device_updated"
	CacheInvalidationReasonRefresh       CacheInvalidationReason = "refresh"
	CacheInvalidationReasonManual        CacheInvalidationReason = "manual"
	CacheInvalidationReasonStartup       CacheInvalidationReason = "startup"
	CacheInvalidationReasonShutdown      CacheInvalidationReason = "shutdown"
)

// String returns the wire representation.
func (r CacheInvalidationReason) String() string { return string(r) }

// DataOperationResult reports the outcome of a persistent-store load or
// save.
type DataOperationResult int

// DataOperationResult values.
const (
	DataOperationResultLoadFail        DataOperationResult = 0
	DataOperationResultLoadSuccess     DataOperationResult = 1
	DataOperationResultVersionMismatch DataOperationResult = 2
	DataOperationResultSaveFail        DataOperationResult = 10
	DataOperationResultSaveSuccess     DataOperationResult = 11
	DataOperationResultNoLoad          DataOperationResult = 20
	DataOperationResultNoSave          DataOperationResult = 21
)

// DataRefreshType categorises a coordinator-driven refresh operation.
type DataRefreshType string

// DataRefreshType values.
const (
	DataRefreshTypeAlarmMessages   DataRefreshType = "alarm_messages"
	DataRefreshTypeClientData      DataRefreshType = "client_data"
	DataRefreshTypeConnectivity    DataRefreshType = "connectivity"
	DataRefreshTypeInbox           DataRefreshType = "inbox"
	DataRefreshTypeServiceMessages DataRefreshType = "service_messages"
	DataRefreshTypeMetrics         DataRefreshType = "metrics"
	DataRefreshTypeProgram         DataRefreshType = "program"
	DataRefreshTypeSystemUpdate    DataRefreshType = "system_update"
	DataRefreshTypeSysvar          DataRefreshType = "sysvar"
)

// String returns the wire representation.
func (r DataRefreshType) String() string { return string(r) }

// DataFetchOperation names the type of data-fetch phase that completed.
// Nothing uses the type: [hmevent.DataFetchCompletedEvent] carries its
// operation as a plain string, and its one publisher (the device coordinator)
// sends "new_devices", which is not one of the values below.
type DataFetchOperation string

// DataFetchOperation values.
const (
	// DataFetchOperationFetchDeviceDescriptions names the fetch of device
	// descriptions into the description cache.
	DataFetchOperationFetchDeviceDescriptions DataFetchOperation = "fetch_device_descriptions"
	// DataFetchOperationFetchParamsetDescriptions names the fetch of
	// paramset descriptions into the paramset cache.
	DataFetchOperationFetchParamsetDescriptions DataFetchOperation = "fetch_paramset_descriptions"
)

// String returns the wire representation.
func (o DataFetchOperation) String() string { return string(o) }
