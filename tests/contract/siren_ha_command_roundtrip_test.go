// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/model/custom"
	_ "github.com/SukramJ/openccu-loom/internal/model/custom/siren"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	mqtt "github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/internal/payload"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// sirenASIRValues is the VALUES description of an HmIP-ASIR's siren channel
// (VCU9333179:3 of the godevccu simulator's captured devices).
const sirenASIRValues = `{
 "ACOUSTIC_ALARM_ACTIVE": {"TYPE": "BOOL", "OPERATIONS": 5, "FLAGS": 1, "MIN": false, "MAX": true, "DEFAULT": false},
 "OPTICAL_ALARM_ACTIVE": {"TYPE": "BOOL", "OPERATIONS": 5, "FLAGS": 1, "MIN": false, "MAX": true, "DEFAULT": false},
 "ACOUSTIC_ALARM_SELECTION": {"TYPE": "ENUM", "OPERATIONS": 2, "FLAGS": 1, "MIN": "DISABLE_ACOUSTIC_SIGNAL", "MAX": "ERROR", "DEFAULT": "DISABLE_ACOUSTIC_SIGNAL",
  "VALUE_LIST": ["DISABLE_ACOUSTIC_SIGNAL", "FREQUENCY_RISING", "FREQUENCY_FALLING", "FREQUENCY_RISING_AND_FALLING", "FREQUENCY_ALTERNATING_LOW_HIGH", "FREQUENCY_ALTERNATING_LOW_MID_HIGH", "FREQUENCY_HIGHON_OFF", "FREQUENCY_HIGHON_LONGOFF", "FREQUENCY_LOWON_OFF_HIGHON_OFF", "FREQUENCY_LOWON_LONGOFF_HIGHON_LONGOFF", "LOW_BATTERY", "DISARMED", "INTERNALLY_ARMED", "EXTERNALLY_ARMED", "DELAYED_INTERNALLY_ARMED", "DELAYED_EXTERNALLY_ARMED", "EVENT", "ERROR"]},
 "OPTICAL_ALARM_SELECTION": {"TYPE": "ENUM", "OPERATIONS": 2, "FLAGS": 1, "MIN": "DISABLE_OPTICAL_SIGNAL", "MAX": "CONFIRMATION_SIGNAL_2", "DEFAULT": "DISABLE_OPTICAL_SIGNAL",
  "VALUE_LIST": ["DISABLE_OPTICAL_SIGNAL", "BLINKING_ALTERNATELY_REPEATING", "BLINKING_BOTH_REPEATING", "DOUBLE_FLASHING_REPEATING", "FLASHING_BOTH_REPEATING", "CONFIRMATION_SIGNAL_0", "CONFIRMATION_SIGNAL_1", "CONFIRMATION_SIGNAL_2"]},
 "DURATION_UNIT": {"TYPE": "ENUM", "OPERATIONS": 2, "FLAGS": 1, "MIN": "S", "MAX": "H", "DEFAULT": "S", "VALUE_LIST": ["S", "M", "H"]},
 "DURATION_VALUE": {"TYPE": "INTEGER", "OPERATIONS": 2, "FLAGS": 1, "MIN": 0, "MAX": 16343, "DEFAULT": 0}
}`

// sirenSWSDValues is the VALUES description of an HmIP-SWSD's detector
// channel (VCU2822385:1 of the same captures), reduced to the two parameters
// the smoke siren binds.
const sirenSWSDValues = `{
 "SMOKE_DETECTOR_ALARM_STATUS": {"TYPE": "ENUM", "OPERATIONS": 5, "FLAGS": 1, "MIN": "IDLE_OFF", "MAX": "SECONDARY_ALARM", "DEFAULT": "IDLE_OFF",
  "VALUE_LIST": ["IDLE_OFF", "PRIMARY_ALARM", "INTRUSION_ALARM", "SECONDARY_ALARM"]},
 "SMOKE_DETECTOR_COMMAND": {"TYPE": "ENUM", "OPERATIONS": 2, "FLAGS": 1, "MIN": "RESERVED_ALARM_OFF", "MAX": "COMMUNICATION_TEST_REPEATED", "DEFAULT": "RESERVED_ALARM_OFF",
  "VALUE_LIST": ["RESERVED_ALARM_OFF", "INTRUSION_ALARM_OFF", "INTRUSION_ALARM", "SMOKE_TEST", "COMMUNICATION_TEST", "COMMUNICATION_TEST_REPEATED"]}
}`

// sirenMP3PValuesPath is the captured VALUES description of an HmIP-MP3P's
// sound channel (VCU1543608:2), shared with the siren package's own tests.
const sirenMP3PValuesPath = "../../internal/model/custom/siren/testdata/hmip_mp3p_sound_receiver_values.json"

// TestSirenHomeAssistantCommandRoundTrip takes the bytes Home Assistant's
// MQTT siren publishes for "turn on" and "turn off", delivers them to the
// command topic the discovery payload declares, through the production
// command subscriber and [adapter.MQTTCommandSink], and compares the writes
// that reach the device.
//
// The off direction is the one a siren must not get wrong, and the platform's
// payload for it is a JSON object unless the discovery payload names a
// command template (MqttSiren._async_publish,
// homeassistant/components/mqtt/siren.py). A test that delivers the bare
// payload_off instead passes over a siren that starts to sound on "off".
func TestSirenHomeAssistantCommandRoundTrip(t *testing.T) {
	t.Parallel()

	mp3p, err := os.ReadFile(sirenMP3PValuesPath)
	if err != nil {
		t.Fatalf("read the HmIP-MP3P descriptor: %v", err)
	}

	cases := []struct {
		model, channelType string
		channelNo          int
		values             string
		// tone and wantOnBytes / wantOffBytes state what Home Assistant puts
		// on the wire; wantOn / wantOff what the device has to receive.
		tone                      string
		wantOnBytes, wantOffBytes string
		wantOn, wantOff           string
	}{
		{
			model: "HmIP-ASIR", channelType: "ALARM_SWITCH_VIRTUAL_RECEIVER", channelNo: 3,
			values:       sirenASIRValues,
			tone:         "FREQUENCY_RISING",
			wantOnBytes:  `{"state":"on","tone":"FREQUENCY_RISING"}`,
			wantOffBytes: `{"state":"off"}`,
			wantOn: "PUT SIREN0001:3 ACOUSTIC_ALARM_SELECTION=FREQUENCY_RISING,DURATION_UNIT=0,DURATION_VALUE=0," +
				"OPTICAL_ALARM_SELECTION=DISABLE_OPTICAL_SIGNAL",
			wantOff: "PUT SIREN0001:3 ACOUSTIC_ALARM_SELECTION=DISABLE_ACOUSTIC_SIGNAL,DURATION_UNIT=0,DURATION_VALUE=0," +
				"OPTICAL_ALARM_SELECTION=DISABLE_OPTICAL_SIGNAL",
		},
		{
			model: "HmIP-MP3P", channelType: "ACOUSTIC_SIGNAL_VIRTUAL_RECEIVER", channelNo: 2,
			values:       string(mp3p),
			tone:         "SOUNDFILE_002",
			wantOnBytes:  `{"state":"on","tone":"SOUNDFILE_002"}`,
			wantOffBytes: `{"state":"off"}`,
			wantOn:       "PUT SIREN0001:2 LEVEL=0.5,SOUNDFILE=SOUNDFILE_002",
			wantOff:      "PUT SIREN0001:2 DURATION_UNIT=0,DURATION_VALUE=0,LEVEL=0",
		},
		{
			model: "HmIP-SWSD", channelType: "SMOKE_DETECTOR", channelNo: 1,
			values: sirenSWSDValues,
			// No tone: the detector advertises none.
			wantOnBytes:  "INTRUSION_ALARM",
			wantOffBytes: "INTRUSION_ALARM_OFF",
			// The indices of the two commands in the VALUE_LIST above.
			wantOn:  "SET SIREN0001:1 SMOKE_DETECTOR_COMMAND=2",
			wantOff: "SET SIREN0001:1 SMOKE_DETECTOR_COMMAND=1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.model, func(t *testing.T) {
			t.Parallel()

			w := &lightSetLevelWriter{}
			reg, source := sirenRegistry(t, w, tc.model, tc.channelType, tc.channelNo, tc.values)
			disc := sirenDiscovery(t, source, tc.channelType, tc.channelNo)

			noop := mqtt.NewNoopClient()
			sink := &sirenRecordingSink{MQTTCommandSink: adapter.NewMQTTCommandSink(reg, sirenUnusedWriter{})}
			sub := mqtt.NewCommandSubscriber(noop, mqtt.NewTopicBuilder("openccu-loom"), sink, nil)
			sub.WithCDPSink(sink)
			if err := sub.Start(context.Background()); err != nil {
				t.Fatalf("CommandSubscriber.Start: %v", err)
			}
			t.Cleanup(sub.Close)

			topic := requireStringField(t, disc, "command_topic")
			filter := topicFilter(topic)
			if !slices.Contains(noop.SubscribedFilters(), filter) {
				t.Fatalf("command_topic %q: the subscriber registers no filter %q", topic, filter)
			}

			send := func(direction, body, wantBody, want string) {
				t.Helper()
				if body != wantBody {
					t.Errorf("%s: Home Assistant publishes %s, want %s", direction, body, wantBody)
				}
				before := len(w.rendered())
				sink.err = nil
				if !noop.DeliverInbound(filter, topic, []byte(body)) {
					t.Fatalf("%s: no handler behind %q", direction, filter)
				}
				sub.WaitIdle()
				if sink.err != nil {
					t.Errorf("%s: %s was refused: %v", direction, body, sink.err)
				}
				if got := w.rendered()[before:]; !slices.Equal(got, []string{want}) {
					t.Errorf("%s: %s reached the device as %q, want %q", direction, body, got, want)
				}
			}
			send("turn on", haSirenOn(t, disc, tc.tone), tc.wantOnBytes, tc.wantOn)
			send("turn off", haSirenOff(t, disc), tc.wantOffBytes, tc.wantOff)
		})
	}
}

// haSirenOn is what MqttSiren.async_turn_on publishes: command_template
// rendered over payload_on, or without one the JSON object of the state and
// the service's arguments.
func haSirenOn(t *testing.T, disc map[string]any, tone string) string {
	t.Helper()
	on := requireStringField(t, disc, "payload_on")
	if tmpl, ok := disc["command_template"].(string); ok {
		return renderJinja(t, tmpl, on)
	}
	return haSirenObject(t, on, tone)
}

// haSirenOff is what MqttSiren.async_turn_off publishes. The set-up falls
// back to command_template when command_off_template is absent.
func haSirenOff(t *testing.T, disc map[string]any) string {
	t.Helper()
	off := requireStringField(t, disc, "payload_off")
	for _, key := range []string{"command_off_template", "command_template"} {
		if tmpl, ok := disc[key].(string); ok {
			return renderJinja(t, tmpl, off)
		}
	}
	return haSirenObject(t, off, "")
}

func haSirenObject(t *testing.T, state, tone string) string {
	t.Helper()
	body, err := json.Marshal(struct {
		State string `json:"state"`
		Tone  string `json:"tone,omitempty"`
	}{state, tone})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(body)
}

// sirenRecordingSink is the production sink with the error of the last
// command kept, which the subscriber only logs.
type sirenRecordingSink struct {
	*adapter.MQTTCommandSink
	err error
}

func (s *sirenRecordingSink) SetValue(ctx context.Context, centralName, iface, channelAddress string,
	p hmenum.Parameter, v any, prio hmenum.CommandPriority,
) error {
	s.err = s.MQTTCommandSink.SetValue(ctx, centralName, iface, channelAddress, p, v, prio)
	return s.err
}

func (s *sirenRecordingSink) InvokeChannelService(ctx context.Context, centralName, iface, deviceAddress string,
	channel int, method string, params map[string]any, prio hmenum.CommandPriority,
) error {
	s.err = s.MQTTCommandSink.InvokeChannelService(ctx, centralName, iface, deviceAddress, channel, method, params, prio)
	return s.err
}

// sirenUnusedWriter is the raw fallback writer the sink wants to exist. A
// command for a channel the model knows never reaches it.
type sirenUnusedWriter struct{}

func (sirenUnusedWriter) SetValue(_ context.Context, _, _, channelAddress string,
	p hmenum.Parameter, _ any, _ hmenum.CommandPriority,
) error {
	return fmt.Errorf("%s %s went through the raw writer, not the channel's", channelAddress, p)
}

const sirenDeviceAddress = "SIREN0001"

// sirenDiscovery is the discovery payload the MQTT plane emits for source.
func sirenDiscovery(t *testing.T, source payload.Source, channelType string, channelNo int) map[string]any {
	t.Helper()
	db := mqtt.NewDefaultDiscoveryBuilder(mqtt.NewTopicBuilder("openccu-loom"), "ccu-01")
	_, _, _, buf, ok := db.Build(mqtt.Event{
		Central: "ccu-01", Interface: "HmIP-RF", DeviceAddress: sirenDeviceAddress, ChannelNo: channelNo,
		ChannelAddress: hmtypes.ChannelAddress(sirenDeviceAddress, channelNo), ChannelType: channelType,
		Category: hmenum.DataPointCategorySiren, Source: source,
	})
	if !ok {
		t.Fatal("Build returned ok=false for the siren aggregate")
	}
	var disc map[string]any
	if err := json.Unmarshal(buf, &disc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return disc
}

// sirenRegistry builds a central registry holding one device whose channel
// carries the data points of values and the custom data point the profile
// registry builds for the model, all wired to w.
func sirenRegistry(t *testing.T, w *lightSetLevelWriter, model, channelType string, channelNo int, values string,
) (*central.Registry, payload.Source) {
	t.Helper()
	c, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(c); err != nil {
		t.Fatalf("reg.Register: %v", err)
	}
	dev := device.New(device.Config{
		InterfaceID: "HmIP-RF", Interface: hmenum.InterfaceHmIPRF, Address: sirenDeviceAddress, Model: model,
	})
	chAddr := hmtypes.ChannelAddress(sirenDeviceAddress, channelNo)
	ch := dev.AddChannel(chAddr, channelNo, channelType, hmenum.ParamsetKeyValues)
	ch.SetWriter(w)

	var descriptors map[string]hmproto.ParameterData
	if err := json.Unmarshal([]byte(values), &descriptors); err != nil {
		t.Fatalf("decode the %s descriptor: %v", model, err)
	}
	for name := range descriptors {
		desc := descriptors[name]
		spec := generic.Spec{
			Key: hmtypes.DataPointKey{
				InterfaceID: "HmIP-RF", ChannelAddress: chAddr,
				ParamsetKey: hmenum.ParamsetKeyValues, Parameter: name,
			},
			Descriptor: desc, Writer: w,
		}
		switch kind := generic.ResolveDataPointKind(generic.ResolveInput{Parameter: name, Descriptor: desc}); kind {
		case generic.KindActionSelect:
			ch.Put(generic.NewActionSelect(spec))
		case generic.KindSelect:
			ch.Put(generic.NewSelect(spec))
		case generic.KindSensor:
			if desc.Type == hmenum.ParameterTypeBool {
				ch.Put(generic.NewBinarySensor(spec))
				continue
			}
			ch.Put(generic.NewIntegerSensor(spec))
		case generic.KindNumberFloat:
			ch.Put(generic.NewFloat(spec))
		case generic.KindActionInteger:
			ch.Put(generic.NewActionInteger(spec))
		default:
			t.Fatalf("%s resolves to %v, which this rig does not build", name, kind)
		}
	}

	if err := custom.CreateCustomDataPoints(dev, custom.DefaultRegistry()); err != nil {
		t.Fatalf("CreateCustomDataPoints: %v", err)
	}
	c.ModelRegistry.Put(dev)
	source, ok := ch.CustomDataPoint().(payload.Source)
	if !ok {
		t.Fatalf("%s: channel %d carries %T, which is no payload.Source", model, channelNo, ch.CustomDataPoint())
	}
	return reg, source
}
