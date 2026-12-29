// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package adapter wires the central domain into the north-bound
// handler interfaces. Every adapter is a thin pointer-wrap around a
// [*central.Unit] (or the multi-CCU [*central.Registry]) so
// the REST/UI packages can consume the domain without importing
// anything transient.
//
// # File taxonomy
//
// The package is a single cohesive wiring layer (the composition-root
// helpers call into the feature adapters, which share unexported
// helpers and the [*central.Unit] type). It is intentionally NOT split
// into sub-packages — see ADR 0034. To keep a package of this size navigable,
// the files group into these clusters:
//
//   - Composition root / wiring: ccu_wiring, hub_wiring,
//     pingpong_wiring, health_wiring, hotplug_wiring, reliability_wiring,
//     device_refreshed_wiring, load_refresh, central_bringup,
//     interface_set, relevant_init, config, interfaces, stubs — assemble a Unit's
//     coordinators and register the south-bound clients.
//   - South profiles: south_profile, south_ccu, south_ccu_hub, south_lite,
//     lite_hub, lite_logic_hub, lite_connection, lite_features, lite_values, lite_metadata,
//     lite_meta_writes, lite_system, lite_hub_refresh, lite_groups,
//     lite_accounts, lite_onboarding, south_ccu_system, south_ccu_groups —
//     the per-central strategy that says where readiness, liveness, the hub session,
//     per-interface transports, value seeding, metadata, system management
//     and account checks come from, selected once per central from its
//     system type.
//   - Transport callers & callbacks: xmlrpc_caller, jsonrpc_caller,
//     binrpc_caller, ordered_caller, rpc_recorder, callback_handlers,
//     request_scope, wire_value — bridge the InterfaceClient
//     transports to the domain.
//   - CCU session & lifecycle: ccu_auth, ccu_connection, checkrega,
//     ccu_maintenance, rega_liveness — authenticate, wait for the boot marker, reboot, and
//     probe ReGa for the MQTT hub plane's liveness.
//   - Hub surface: hub, hub_mqtt_publisher, hub_mqtt_hold, hub_sysvar_fetch,
//     sysvar_history, sysvar_value_change — programs,
//     sysvars, inbox, service/alarm messages.
//   - Device lifecycle: devices, device_admin, device_availability,
//     device_pipeline, device_reloader, datapoint_resolver,
//     custom_dp_dispatcher, combined_bridge, bound_writer,
//     pending_devices, pending_device_persistence, device_communication.
//   - Device administration: device_replace, device_search, device_team,
//     device_search_runner, install_mode, firmware_domain,
//     device_firmware_files, rssi_domain, rssi_matrix — the DeviceAdminDomain surface and its siblings.
//   - Groups & rooms: groups, groups_write, room_function_admin,
//     taxonomy_admin.
//   - Direct links: central_links, links, link_resolver, link_profile,
//     link_profiles_adapter, link_param_metadata,
//     climate_link_peer_refresh.
//   - Schedules & week profiles: schedule_enabled, schedule_io,
//     schedule_query_adapter, schedules, schedule_time_normalize,
//     week_profile_filter, week_profile_io, week_profile_pointer.
//   - UI schema & labels: uischema_adapter, uischema_groups, uischema_link,
//     labels, valuelabels, parameter_determiner.
//   - Export: config_export, definition_export_service,
//     descriptor_persistence.
//   - Values cache & sources: values_cache_evict, values_cache_flush,
//     values_source_lifecycle, master_values_evict, channel_flags_evict,
//     recording_override_evict, recovery_load_data, paramsets,
//     paramset_apply, raw_description.
//   - Reliability & background jobs: reconnector, connectivity_probe,
//     auto_refresh, unobserved_sweep, unobserved_sweep_job, safego.
//   - Incidents: incidents, incident_publisher.
//   - North-bound sinks: mqtt_sink, mqtt_fanout, eventbridge,
//     eventbridge_live_subs, eventbridge_hold, eventbridge_last_seen,
//     discovery_description, event_source_feed.
//   - Backup: backup_restorer, backup_storage.
//   - Diagnostics & misc: diagnostics_introspect, diagnosis_timeline,
//     config_repair, interface_id.
//
// When adding a file, place it in (or name it after) the matching
// cluster so this map stays a reliable index.
package adapter
