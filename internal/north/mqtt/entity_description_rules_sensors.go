// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

// sensorRulesByDeviceAndParam holds the per-(device-prefix, parameter)
// sensor overrides: one entry per device and parameter of the Home Assistant
// integration's sensor rules that name devices.
//
// The section headings name the integration's rule file of each group
// (temperature.py, level.py, energy.py, misc.py), and the names in
// parentheses are its translation keys. This table carries neither
// multipliers nor translation keys; [EntityDescriptionFor]'s caller reads
// both from [HARegistryDescriptionLookup], which is applied afterwards and
// wins where it has a rule.
var sensorRulesByDeviceAndParam = map[devParam]HARegistryDescription{
	// -------------------------------------------------------------------------
	// temperature.py — ACTUAL_TEMPERATURE as diagnostic on switch devices
	// -------------------------------------------------------------------------
	{"ELV-SH-BS", "ACTUAL_TEMPERATURE"}:    {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIP-BB", "ACTUAL_TEMPERATURE"}:      {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIP-BD", "ACTUAL_TEMPERATURE"}:      {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIP-BR", "ACTUAL_TEMPERATURE"}:      {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIP-BS", "ACTUAL_TEMPERATURE"}:      {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIP-DR", "ACTUAL_TEMPERATURE"}:      {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIP-FB", "ACTUAL_TEMPERATURE"}:      {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIP-FD", "ACTUAL_TEMPERATURE"}:      {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIP-FR", "ACTUAL_TEMPERATURE"}:      {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIP-FS", "ACTUAL_TEMPERATURE"}:      {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIP-MOD-OC8", "ACTUAL_TEMPERATURE"}: {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIP-PCB", "ACTUAL_TEMPERATURE"}:     {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIP-PD", "ACTUAL_TEMPERATURE"}:      {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIP-PS", "ACTUAL_TEMPERATURE"}:      {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIP-USB", "ACTUAL_TEMPERATURE"}:     {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIPW-DR", "ACTUAL_TEMPERATURE"}:     {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	{"HmIPW-FIO", "ACTUAL_TEMPERATURE"}:    {Key: "ACTUAL_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},

	// -------------------------------------------------------------------------
	// level.py — LEVEL on thermostat/valve devices (pipe_level)
	// -------------------------------------------------------------------------
	{"HmIP-eTRV", "LEVEL"}:        {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIP-HEATING", "LEVEL"}:     {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIP-FALMOT-C12", "LEVEL"}:  {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIPW-FALMOT-C12", "LEVEL"}: {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},

	// level.py — LEVEL on cover/shutter devices (cover_level)
	{"HmIP-BROLL", "LEVEL"}:  {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIP-FROLL", "LEVEL"}:  {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIP-BBL", "LEVEL"}:    {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIP-DRBLI4", "LEVEL"}: {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIPW-DRBL4", "LEVEL"}: {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIP-FBL", "LEVEL"}:    {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},

	// level.py — LEVEL on light/dimmer devices (light_level)
	{"HmIP-BSL", "LEVEL"}:     {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIP-BDT", "LEVEL"}:     {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIP-DRDI3", "LEVEL"}:   {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIP-FDT", "LEVEL"}:     {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIPW-PDT", "LEVEL"}:    {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIP-RGBW", "LEVEL"}:    {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIP-SCTH230", "LEVEL"}: {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIPW-DRD3", "LEVEL"}:   {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIPW-WRC6", "LEVEL"}:   {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},

	// level.py — LEVEL_2 (tilt) on blind devices (cover_tilt)
	{"HmIP-BBL", "LEVEL_2"}:    {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIP-DRBLI4", "LEVEL_2"}: {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIPW-DRBL4", "LEVEL_2"}: {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},
	{"HmIP-FBL", "LEVEL_2"}:    {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EnabledByDefault: new(false)},

	// level.py — COLOR on RGB/light devices (hidden; surfaced via Light entity)
	{"HmIP-BSL", "COLOR"}:   {Key: "COLOR", EnabledByDefault: new(false)},
	{"HmIP-RGBW", "COLOR"}:  {Key: "COLOR", EnabledByDefault: new(false)},
	{"HmIPW-WRC6", "COLOR"}: {Key: "COLOR", EnabledByDefault: new(false)},

	// level.py — VALVE_STATE on HM-CC-RT-DN and HM-CC-VD (pipe_level)
	{"HM-CC-RT-DN", "VALVE_STATE"}: {Key: "VALVE_STATE", StateClass: "measurement", UnitOfMeasurement: "%"},
	{"HM-CC-VD", "VALVE_STATE"}:    {Key: "VALVE_STATE", StateClass: "measurement", UnitOfMeasurement: "%"},

	// -------------------------------------------------------------------------
	// energy.py — FREQUENCY of HMW-IO-12-Sw14-DR: unit mHz, no state class
	// -------------------------------------------------------------------------
	{"HMW-IO-12-Sw14-DR", "FREQUENCY"}: {Key: "FREQUENCY", UnitOfMeasurement: "mHz"},

	// -------------------------------------------------------------------------
	// misc.py — HmIP-WKP CODE_STATE (enum)
	// -------------------------------------------------------------------------
	{"HmIP-WKP", "CODE_STATE"}: {Key: "WKP_CODE_STATE", DeviceClass: "enum"},

	// misc.py — Tri-state sensors (window handles): STATE (enum)
	{"HmIP-SRH", "STATE"}:   {Key: "TRI_STATE", DeviceClass: "enum"},
	{"HmIP-STV", "STATE"}:   {Key: "TRI_STATE", DeviceClass: "enum"},
	{"HM-Sec-RHS", "STATE"}: {Key: "TRI_STATE", DeviceClass: "enum"},
	{"HM-Sec-xx", "STATE"}:  {Key: "TRI_STATE", DeviceClass: "enum"},
	// The model name "ZEL STG RM FDK" contains spaces.
	{"ZEL STG RM FDK", "STATE"}: {Key: "TRI_STATE", DeviceClass: "enum"},

	// misc.py — HM-Sec-Key DIRECTION and ERROR (enum)
	{"HM-Sec-Key", "DIRECTION"}: {Key: "SEC-KEY_DIRECTION", DeviceClass: "enum"},
	{"HM-Sec-Key", "ERROR"}:     {Key: "SEC-KEY_ERROR", DeviceClass: "enum"},

	// misc.py — HM-Sec-WDS STATE (enum)
	{"HM-Sec-WDS", "STATE"}: {Key: "STATE", DeviceClass: "enum"},

	// misc.py — HM-Sec-Win STATUS, DIRECTION, ERROR (enum)
	{"HM-Sec-Win", "STATUS"}:    {Key: "SEC-WIN_STATUS", DeviceClass: "enum"},
	{"HM-Sec-Win", "DIRECTION"}: {Key: "SEC-WIN_DIRECTION", DeviceClass: "enum"},
	{"HM-Sec-Win", "ERROR"}:     {Key: "SEC-WIN_ERROR", DeviceClass: "enum"},

	// misc.py — HmIP-SWSD TIME_OF_OPERATION
	// The wire value is in seconds; the multiplier 1/86400 to days is in the
	// rule of haRegistryDescriptionRules.
	{"HmIP-SWSD", "TIME_OF_OPERATION"}: {Key: "TIME_OF_OPERATION", DeviceClass: "duration", StateClass: "total_increasing", UnitOfMeasurement: "d", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
}

// sensorRulesByParam holds the per-parameter sensor overrides that name no
// device. An entry of sensorRulesByDeviceAndParam that matches the device
// takes precedence.
//
// A rule of the integration for several parameters is one entry per
// parameter here, and Key is the key the rule has for all of them. The
// section headings name the integration's rule file of each group.
var sensorRulesByParam = map[string]HARegistryDescription{
	// -------------------------------------------------------------------------
	// air_quality.py
	// -------------------------------------------------------------------------

	// CO2 concentration (ppm)
	"CONCENTRATION": {Key: "CONCENTRATION", DeviceClass: "carbon_dioxide", StateClass: "measurement", UnitOfMeasurement: "ppm"},

	// Humidity
	"HUMIDITY":        {Key: "HUMIDITY", DeviceClass: "humidity", StateClass: "measurement", UnitOfMeasurement: "%"},
	"ACTUAL_HUMIDITY": {Key: "HUMIDITY", DeviceClass: "humidity", StateClass: "measurement", UnitOfMeasurement: "%"},

	// Vapor concentration (absolute humidity, disabled by default)
	"VAPOR_CONCENTRATION": {Key: "VAPOR_CONCENTRATION", DeviceClass: "absolute_humidity", StateClass: "measurement", UnitOfMeasurement: "g/m³", EnabledByDefault: new(false)},

	// Enthalpy (no device_class, custom icon, disabled by default)
	"ENTHALPY": {Key: "ENTHALPY", StateClass: "measurement", UnitOfMeasurement: "kJ/kg", Icon: "mdi:fire", EnabledByDefault: new(false)},

	// PM1 mass concentration (µg/m³)
	"MASS_CONCENTRATION_PM_1":             {Key: "MASS_CONCENTRATION_PM_1", DeviceClass: "pm1", StateClass: "measurement", UnitOfMeasurement: unitMicrogramsPerM3},
	"MASS_CONCENTRATION_PM_1_24H_AVERAGE": {Key: "MASS_CONCENTRATION_PM_1", DeviceClass: "pm1", StateClass: "measurement", UnitOfMeasurement: unitMicrogramsPerM3},

	// PM10 mass concentration (µg/m³)
	"MASS_CONCENTRATION_PM_10":             {Key: "MASS_CONCENTRATION_PM_10", DeviceClass: "pm10", StateClass: "measurement", UnitOfMeasurement: unitMicrogramsPerM3},
	"MASS_CONCENTRATION_PM_10_24H_AVERAGE": {Key: "MASS_CONCENTRATION_PM_10", DeviceClass: "pm10", StateClass: "measurement", UnitOfMeasurement: unitMicrogramsPerM3},

	// PM2.5 mass concentration (µg/m³)
	"MASS_CONCENTRATION_PM_2_5":             {Key: "MASS_CONCENTRATION_PM_2_5", DeviceClass: "pm25", StateClass: "measurement", UnitOfMeasurement: unitMicrogramsPerM3},
	"MASS_CONCENTRATION_PM_2_5_24H_AVERAGE": {Key: "MASS_CONCENTRATION_PM_2_5", DeviceClass: "pm25", StateClass: "measurement", UnitOfMeasurement: unitMicrogramsPerM3},

	// PM number concentrations (1/cm³)
	"NUMBER_CONCENTRATION_PM_1":   {Key: "NUMBER_CONCENTRATION_PM_1", StateClass: "measurement", UnitOfMeasurement: "1/cm³"},
	"NUMBER_CONCENTRATION_PM_10":  {Key: "NUMBER_CONCENTRATION_PM_10", StateClass: "measurement", UnitOfMeasurement: "1/cm³"},
	"NUMBER_CONCENTRATION_PM_2_5": {Key: "NUMBER_CONCENTRATION_PM_2_5", StateClass: "measurement", UnitOfMeasurement: "1/cm³"},

	// Typical particle size (µm)
	"TYPICAL_PARTICLE_SIZE": {Key: "TYPICAL_PARTICLE_SIZE", StateClass: "measurement", UnitOfMeasurement: unitMicrometers},

	// Air pressure (hPa)
	"AIR_PRESSURE": {Key: "AIR_PRESSURE", DeviceClass: "pressure", StateClass: "measurement", UnitOfMeasurement: "hPa"},

	// Dirt level (%)
	"DIRT_LEVEL": {Key: "DIRT_LEVEL", StateClass: "measurement", UnitOfMeasurement: "%"},

	// Smoke level (%)
	"SMOKE_LEVEL": {Key: "SMOKE_LEVEL", StateClass: "measurement", UnitOfMeasurement: "%"},

	// -------------------------------------------------------------------------
	// battery.py
	// -------------------------------------------------------------------------

	// Operating voltage / battery state (V, diagnostic, disabled by default)
	"BATTERY_STATE":     {Key: "OPERATING_VOLTAGE", DeviceClass: "voltage", StateClass: "measurement", UnitOfMeasurement: "V", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false), SuggestedDisplayPrecision: new(1)},
	"OPERATING_VOLTAGE": {Key: "OPERATING_VOLTAGE", DeviceClass: "voltage", StateClass: "measurement", UnitOfMeasurement: "V", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false), SuggestedDisplayPrecision: new(1)},

	// Operating voltage level (%, diagnostic, disabled by default)
	"OPERATING_VOLTAGE_LEVEL": {Key: "OPERATING_VOLTAGE_LEVEL", DeviceClass: "battery", StateClass: "measurement", UnitOfMeasurement: "%", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},

	// -------------------------------------------------------------------------
	// energy.py
	// -------------------------------------------------------------------------

	// Power (W)
	"POWER":     {Key: "POWER", DeviceClass: "power", StateClass: "measurement", UnitOfMeasurement: "W"},
	"IEC_POWER": {Key: "IEC_POWER", DeviceClass: "power", StateClass: "measurement", UnitOfMeasurement: "W"},

	// Energy counter (Wh, total_increasing)
	"ENERGY_COUNTER":         {Key: "ENERGY_COUNTER", DeviceClass: "energy", StateClass: "total_increasing", UnitOfMeasurement: "Wh"},
	"ENERGY_COUNTER_FEED_IN": {Key: "ENERGY_COUNTER", DeviceClass: "energy", StateClass: "total_increasing", UnitOfMeasurement: "Wh"},

	// IEC energy counter (kWh, total_increasing)
	"IEC_ENERGY_COUNTER": {Key: "IEC_ENERGY_COUNTER", DeviceClass: "energy", StateClass: "total_increasing", UnitOfMeasurement: "kWh"},

	// Voltage (V)
	"VOLTAGE": {Key: "VOLTAGE", DeviceClass: "voltage", StateClass: "measurement", UnitOfMeasurement: "V"},

	// Current (mA)
	"CURRENT": {Key: "CURRENT", DeviceClass: "current", StateClass: "measurement", UnitOfMeasurement: "mA"},

	// Frequency (Hz) — generic; HMW-IO-12-Sw14-DR overrides via device map above
	"FREQUENCY": {Key: "FREQUENCY", DeviceClass: "frequency", StateClass: "measurement", UnitOfMeasurement: "Hz"},

	// Gas sensors
	"GAS_ENERGY_COUNTER": {Key: "GAS_ENERGY_COUNTER", DeviceClass: "gas", StateClass: "total_increasing", UnitOfMeasurement: "m³"},
	"GAS_FLOW":           {Key: "GAS_FLOW", DeviceClass: "volume_flow_rate", StateClass: "measurement", UnitOfMeasurement: "m³/h"},
	// GAS_POWER: unit m³, no state_class
	"GAS_POWER":  {Key: "GAS_POWER", UnitOfMeasurement: "m³"},
	"GAS_VOLUME": {Key: "GAS_VOLUME", DeviceClass: "gas", StateClass: "total_increasing", UnitOfMeasurement: "m³"},

	// Water sensors
	"WATER_FLOW":              {Key: "WATER_FLOW", DeviceClass: "volume_flow_rate", StateClass: "measurement", UnitOfMeasurement: "L/min", SuggestedDisplayPrecision: new(1)},
	"WATER_VOLUME":            {Key: "WATER_VOLUME", DeviceClass: "water", StateClass: "total_increasing", UnitOfMeasurement: "L"},
	"WATER_VOLUME_SINCE_OPEN": {Key: "WATER_VOLUME_SINCE_OPEN", DeviceClass: "water", StateClass: "total", UnitOfMeasurement: "L"},

	// The integration's fallback rules match a unit, not a parameter, so they
	// have no entry here; they are the priority -100 rules of
	// haRegistryDescriptionRules.

	// -------------------------------------------------------------------------
	// level.py — generic LEVEL/LEVEL_2 and FILLING_LEVEL
	// -------------------------------------------------------------------------

	// Generic LEVEL (fallback when no device-specific override exists)
	"LEVEL":   {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%"},
	"LEVEL_2": {Key: "LEVEL", StateClass: "measurement", UnitOfMeasurement: "%"},

	// Filling level
	"FILLING_LEVEL": {Key: "FILLING_LEVEL", StateClass: "measurement", UnitOfMeasurement: "%"},

	// -------------------------------------------------------------------------
	// misc.py — generic (non-device-specific) rules
	// -------------------------------------------------------------------------

	// RSSI signal strength (dBm, diagnostic, disabled by default)
	"RSSI_DEVICE": {Key: "RSSI", DeviceClass: "signal_strength", StateClass: "measurement", UnitOfMeasurement: "dBm", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},
	"RSSI_PEER":   {Key: "RSSI", DeviceClass: "signal_strength", StateClass: "measurement", UnitOfMeasurement: "dBm", EntityCategory: EntityCategoryDiagnostic, EnabledByDefault: new(false)},

	// Carrier sense level (%, diagnostic, enabled by default)
	"CARRIER_SENSE_LEVEL": {Key: "CARRIER_SENSE_LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EntityCategory: EntityCategoryDiagnostic, Icon: "mdi:radio-tower"},

	// Duty cycle level (%, diagnostic, enabled by default)
	"DUTY_CYCLE_LEVEL": {Key: "DUTY_CYCLE_LEVEL", StateClass: "measurement", UnitOfMeasurement: "%", EntityCategory: EntityCategoryDiagnostic, Icon: "mdi:radio-tower"},

	// IP address (diagnostic, no state_class)
	"IP_ADDRESS": {Key: "IP_ADDRESS", EntityCategory: EntityCategoryDiagnostic, Icon: "mdi:ip-network"},

	// Code ID (no attributes)
	"CODE_ID": {Key: "CODE_ID"},

	// Activity state / direction (enum)
	"ACTIVITY_STATE": {Key: "DIRECTION", DeviceClass: "enum"},
	"DIRECTION":      {Key: "DIRECTION", DeviceClass: "enum"},

	// Door state (enum)
	"DOOR_STATE": {Key: "DOOR_STATE", DeviceClass: "enum"},

	// Lock state (enum)
	"LOCK_STATE": {Key: "LOCK_STATE", DeviceClass: "enum"},

	// Lock state reason (enum, disabled by default)
	"LOCK_STATE_REASON": {Key: "LOCK_STATE_REASON", DeviceClass: "enum", EnabledByDefault: new(false)},

	// Smoke detector alarm status (enum)
	"SMOKE_DETECTOR_ALARM_STATUS": {Key: "SMOKE_DETECTOR_ALARM_STATUS", DeviceClass: "enum"},

	// VALUE (generic measurement, no unit or device_class)
	"VALUE": {Key: "VALUE", StateClass: "measurement"},

	// -------------------------------------------------------------------------
	// temperature.py — generic rules (no device constraint)
	// -------------------------------------------------------------------------

	// Generic temperature
	"ACTUAL_TEMPERATURE": {Key: "TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C"},
	"TEMPERATURE":        {Key: "TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C"},

	// Dew point (disabled by default)
	"DEWPOINT":  {Key: "DEW_POINT", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EnabledByDefault: new(false)},
	"DEW_POINT": {Key: "DEW_POINT", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EnabledByDefault: new(false)},

	// Dew point spread (Kelvin, disabled by default)
	"DEW_POINT_SPREAD": {Key: "DEW_POINT_SPREAD", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "K", EnabledByDefault: new(false)},

	// Apparent temperature / frost point (disabled by default)
	"APPARENT_TEMPERATURE": {Key: "APPARENT_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EnabledByDefault: new(false)},
	"FROST_POINT":          {Key: "APPARENT_TEMPERATURE", DeviceClass: "temperature", StateClass: "measurement", UnitOfMeasurement: "°C", EnabledByDefault: new(false)},

	// -------------------------------------------------------------------------
	// weather.py
	// -------------------------------------------------------------------------

	// Brightness (no device_class, no unit — custom translation)
	"BRIGHTNESS": {Key: "BRIGHTNESS", StateClass: "measurement"},

	// Illuminance (lx)
	"ILLUMINATION":         {Key: "ILLUMINATION", DeviceClass: "illuminance", StateClass: "measurement", UnitOfMeasurement: "lx"},
	"AVERAGE_ILLUMINATION": {Key: "ILLUMINATION", DeviceClass: "illuminance", StateClass: "measurement", UnitOfMeasurement: "lx"},
	"CURRENT_ILLUMINATION": {Key: "ILLUMINATION", DeviceClass: "illuminance", StateClass: "measurement", UnitOfMeasurement: "lx"},
	"HIGHEST_ILLUMINATION": {Key: "ILLUMINATION", DeviceClass: "illuminance", StateClass: "measurement", UnitOfMeasurement: "lx"},
	"LOWEST_ILLUMINATION":  {Key: "ILLUMINATION", DeviceClass: "illuminance", StateClass: "measurement", UnitOfMeasurement: "lx"},
	"LUX":                  {Key: "ILLUMINATION", DeviceClass: "illuminance", StateClass: "measurement", UnitOfMeasurement: "lx"},

	// Wind direction (°, no device_class)
	"WIND_DIR":             {Key: "WIND_DIR", StateClass: "measurement", UnitOfMeasurement: "°"},
	"WIND_DIR_RANGE":       {Key: "WIND_DIR", StateClass: "measurement", UnitOfMeasurement: "°"},
	"WIND_DIRECTION":       {Key: "WIND_DIR", StateClass: "measurement", UnitOfMeasurement: "°"},
	"WIND_DIRECTION_RANGE": {Key: "WIND_DIR", StateClass: "measurement", UnitOfMeasurement: "°"},

	// Wind speed (km/h)
	"WIND_SPEED": {Key: "WIND_SPEED", DeviceClass: "wind_speed", StateClass: "measurement", UnitOfMeasurement: "km/h"},

	// Rain counter (mm, total_increasing)
	"RAIN_COUNTER": {Key: "RAIN_COUNTER", StateClass: "total_increasing", UnitOfMeasurement: "mm"},

	// Sunshine duration (min, total_increasing)
	"SUNSHINEDURATION": {Key: "SUNSHINEDURATION", StateClass: "total_increasing", UnitOfMeasurement: "min"},
}
