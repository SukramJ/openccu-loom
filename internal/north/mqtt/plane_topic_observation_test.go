// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/model/naming"
)

// observedPlane is the fake broker every `*PlaneTopicsRoundTrip` guard
// runs its plane against. It answers every write and every subscription
// and remembers what it was asked to carry.
//
// The guards exist to catch one thing: the publisher writing a topic the
// discovery config does not declare, or the other way round. A "published"
// set assembled by calling the same topic helpers the declaration calls
// cannot express that — both halves move together by construction, and a
// rename in the real publisher leaves the guard green. Every published or
// subscribed topic in this file therefore comes from a real run of the
// production code against this recorder; nothing is restated.
type observedPlane struct {
	mu        sync.Mutex
	published []publishRecord
	filters   []string
	// afterPublish runs on the caller's goroutine once the write has been
	// recorded and the lock released, which is the shape of the window the
	// recorder cannot see: the bridge's index insert and its counter
	// increment happen there, after the client call, and a worker
	// descheduled in it is quiet on the broker while the plane is not
	// finished. Tests set it to make that window wide and certain instead
	// of rare and load-dependent.
	afterPublish func()
}

func newObservedPlane() *observedPlane { return &observedPlane{} }

func (o *observedPlane) Publish(_ context.Context, topic string, payload []byte, qos QoS, retain bool, _ ...PublishOption) error {
	o.mu.Lock()
	o.published = append(o.published, publishRecord{topic: topic, payload: string(payload), qos: qos, retain: retain})
	after := o.afterPublish
	o.mu.Unlock()
	if after != nil {
		after()
	}
	return nil
}

func (o *observedPlane) Subscribe(_ context.Context, filter string, _ QoS, _ MessageHandler, _ ...SubscribeOption) (SubscribeResult, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.filters = append(o.filters, filter)
	return SubscribeResult{}, nil
}

func (o *observedPlane) Unsubscribe(context.Context, string) error { return nil }

// records returns a snapshot of every write the plane performed.
func (o *observedPlane) records() []publishRecord {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]publishRecord(nil), o.published...)
}

// planeQuiescer is a plane whose worker can state that it has finished,
// rather than have a guard infer it from a quiet broker. Both async
// publishers in this package implement it.
type planeQuiescer interface {
	quiesce(ctx context.Context) error
}

// settle waits until every plane handed to it has finished, and then until
// the recorder has written something of its own AND stopped writing.
//
// The publishers hand their writes to a worker goroutine so a domain's bus
// is never blocked on the broker, which means the last state topic of a
// reconcile can land after the call that triggered it returned. Waiting for
// a specific topic would be circular here — the topic set is what the guard
// is trying to observe.
//
// Quiescence ALONE was the defect (finding **F5**). A plane that has not
// started yet is quiet in exactly the way a plane that has finished is, and
// three of the five runners announce the bridge before starting their
// publisher — so `settle` returned 60 ms in with `bridge/status` and
// `bridge/health` recorded and the plane's own first write still pending.
// Every guard downstream then measured an empty plane and passed. Requiring
// one [observedPlane.planeTopics] entry is what makes "quiet" mean finished:
// the bridge's own announce cannot satisfy it, so the wait cannot end before
// the plane under test has spoken.
//
// That guard fixed the vacuous direction and left the trailing one open
// (finding **F12**). A publish does not end when the fake broker returns:
// the bridge records the retained topic in its index and counts the message
// after the client call, on the same worker goroutine, and a reconcile
// pauses for no reason a recorder can see. Sixty milliseconds of silence
// therefore still means "no new writes", never "the plane is done" — so a
// worker descheduled anywhere past the broker call, or between two
// messages of one burst, is indistinguishable from a finished one. Passing
// the plane itself closes that: the worker answers the barrier only after
// draining every reconcile and every queued message, bookkeeping included,
// and it answers in FIFO order behind the work, so the answer cannot
// arrive early. The quiescence loop stays as the backstop for the writes a
// test makes outside a worker, and against a check over an empty plane.
func (o *observedPlane) settle(t *testing.T, planes ...planeQuiescer) {
	t.Helper()
	const (
		quiet    = 60 * time.Millisecond
		deadline = 5 * time.Second
		step     = 5 * time.Millisecond
	)
	for _, p := range planes {
		ctx, cancel := context.WithTimeout(context.Background(), deadline)
		err := p.quiesce(ctx)
		cancel()
		if err != nil {
			t.Fatalf("the plane worker did not finish within %s: %v — it is still "+
				"reconciling or publishing, so any topic set read here is partial", deadline, err)
		}
	}
	start := time.Now()
	last := -1
	stable := time.Now()
	for time.Since(start) < deadline {
		o.mu.Lock()
		n := len(o.published)
		o.mu.Unlock()
		if n != last {
			last = n
			stable = time.Now()
		} else if time.Since(stable) >= quiet && len(o.planeTopics()) > 0 {
			return
		}
		time.Sleep(step)
	}
	if len(o.planeTopics()) == 0 {
		t.Fatalf("the plane wrote nothing of its own in %s (%d writes, all bridge-level): the "+
			"run observed the bridge announcing itself and nothing else, so every guard built "+
			"on it would pass while seeing none of the plane it names", deadline, last)
	}
	t.Fatalf("the plane never stopped publishing (%d writes in %s); the guard cannot observe a stable topic set", last, deadline)
}

// declaredTopics extracts every topic named inside the discovery configs
// the plane really published: the top-level topic fields plus every
// availability source.
//
// An availability source counts as a declared topic like any other. With
// `availability_mode: "all"` a source nothing writes to is strictly worse
// than a missing state topic, because it takes the whole entity down
// rather than one value.
func (o *observedPlane) declaredTopics(t *testing.T) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, rec := range o.records() {
		if !isDiscoveryConfigTopic(rec.topic) || rec.payload == "" {
			// An empty payload is a retraction, not a declaration.
			continue
		}
		collectDeclaredTopicsFromPayload(t, out, rec.topic, []byte(rec.payload))
	}
	return out
}

// publishedTopics is every topic the plane wrote a state to — the
// discovery configs themselves excluded, since they carry the
// declarations rather than being declared.
func (o *observedPlane) publishedTopics() map[string]bool {
	out := map[string]bool{}
	for _, rec := range o.records() {
		if isDiscoveryConfigTopic(rec.topic) {
			continue
		}
		out[rec.topic] = true
	}
	return out
}

// bridgeAnnounceTails are the topic tails [Bridge.AnnounceOnline] writes
// before any plane has produced anything of its own. Derived from the
// production builder rather than spelled out, so a rename moves them here
// too.
//
// They are the reason [observedPlane.planeTopics] has to exist. Three of the
// five runners announce the bridge first, so `publishedTopics` is never empty
// — which made every vacuity guard in this package satisfiable by a run in
// which the plane under test contributed nothing at all. Finding **F5**: a
// 200 ms delay at the top of `SecurityMQTTPublisher.run` left
// TestEveryStatePlaneIsDisjointFromCommandSubscriptions and
// TestCarriedWithoutDeclarationExemptionsAreAllStillCarried green, security
// subtest included, and the same race showed up unmutated as a ~1-in-3 flake
// of TestSecurityZoneTopicsCarryTheStoredSlug under load.
var bridgeAnnounceTails = func() []string {
	const probe = "\x00base"
	b := NewTopicBuilder(probe)
	out := make([]string, 0, 2)
	for _, topic := range []string{b.Connected(), b.Info()} {
		out = append(out, strings.TrimPrefix(topic, probe))
	}
	return out
}()

// isBridgeAnnounceTopic reports whether topic is one of the bridge-level
// announce topics every runner gets for free.
//
// The instance topics sit directly below the base, so a topic with a
// function level (`…/status/…/info`, a device's info item) is never one of
// them, however it ends.
func isBridgeAnnounceTopic(topic string) bool {
	for _, fn := range []string{"/status/", "/set/", "/meta/"} {
		if strings.Contains(topic, fn) {
			return false
		}
	}
	for _, tail := range bridgeAnnounceTails {
		if strings.HasSuffix(topic, tail) {
			return true
		}
	}
	return false
}

// instanceInfoTail is the tail of `<base>/info`, the spec §6 introspection
// document: carried on every connect, deliberately declared by no entity.
var instanceInfoTail = strings.TrimPrefix(NewTopicBuilder("\x00base").Info(), "\x00base")

// planeTopics is every topic the plane under test contributed itself: the
// published set minus the discovery configs and minus the bridge-level
// announce topics.
//
// Every vacuity guard in this package asks its question of THIS set, not of
// `publishedTopics`. "The run wrote something" is not the question — the
// question is whether the plane being swept wrote something.
func (o *observedPlane) planeTopics() map[string]bool {
	out := map[string]bool{}
	for topic := range o.publishedTopics() {
		if isBridgeAnnounceTopic(topic) {
			continue
		}
		out[topic] = true
	}
	return out
}

// subscribedFilters is every filter the plane really registered.
func (o *observedPlane) subscribedFilters() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.filters...)
}

// isDiscoveryConfigTopic reports whether topic is an HA Discovery config
// topic, using the model layer's own format rather than a literal prefix.
func isDiscoveryConfigTopic(topic string) bool {
	prefix, _, _ := strings.Cut(naming.DiscoveryConfigTopic("c", "n", "o"), "/")
	return strings.HasPrefix(topic, prefix+"/") && strings.HasSuffix(topic, "/config")
}

// collectDeclaredTopicsFromPayload adds every topic one discovery payload
// names to out.
func collectDeclaredTopicsFromPayload(t *testing.T, out map[string]bool, label string, payload []byte) {
	t.Helper()
	// The payload is decoded generically because it is compared as wire
	// JSON, not as a Go struct.
	var body map[string]any
	if err := json.Unmarshal(payload, &body); err != nil {
		t.Fatalf("discovery payload on %q is not JSON: %v", label, err)
	}
	for _, field := range []string{"state_topic", "command_topic", "json_attributes_topic", "latest_version_topic"} {
		if v, ok := body[field].(string); ok && v != "" {
			out[v] = true
		}
	}
	list, ok := body["availability"].([]any)
	if !ok {
		return
	}
	for _, entry := range list {
		src, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if v, ok := src["topic"].(string); ok && v != "" {
			out[v] = true
		}
	}
}

// carriedWithoutDeclaration names the topic shapes a plane deliberately
// writes with no discovery config referencing them, keyed by the topic's tail
// below the configured base (the base is free-form operator config, so the
// key cannot carry it).
//
// It is an allow-list, not a switch: [planeRoundTrip] FAILS on any other
// carried-but-undeclared topic. Keeping the list this short is the point —
// it is empty today, across all five planes: its one entry, the daemon's
// `bridge/health` snapshot, was folded into the instance document
// `<base>/info` by ADR 0083, which is an announce topic every runner gets
// for free (see [bridgeAnnounceTails]). A `"info"` entry would be wrong — that
// tail also matches the per-device `…/info` items, which are declared.
//
// Finding **F11** was that this direction of the comparison was a `t.Logf`.
// A plane writing into a topic no entity references is silent in every other
// direction too: the broker accepts the publish, Home Assistant never
// subscribes, and nothing anywhere says so. It is this daemon's local form of
// the shared library's `ErrNoComponentStateTopic` hazard. The reason it was a
// log line and not an assertion was that nobody had counted how many topics
// were in that state; the answer, measured across every plane runner, is one.
//
// An entry that stops being carried fails
// [TestCarriedWithoutDeclarationExemptionsAreAllStillCarried], so the list
// cannot rot into a blanket exemption the way an unchecked exemption list
// does.
var carriedWithoutDeclaration = map[string]string{}

// carriedWithoutDeclarationReason reports whether topic is one of the
// deliberately-undeclared shapes, matching on the tail below the base.
func carriedWithoutDeclarationReason(topic string) (string, bool) {
	for tail, reason := range carriedWithoutDeclaration {
		if topic == tail || strings.HasSuffix(topic, "/"+tail) {
			return reason, true
		}
	}
	return "", false
}

// planeRoundTrip compares what a plane declared against what it really
// carried, and is the shared body of every `*PlaneTopicsRoundTrip` guard.
//
// Both directions are assertions:
//
//   - A declared topic nobody writes and nobody subscribes is the defect a
//     consumer sees — it creates the entity from the retained config and it
//     stays unavailable forever, or its commands vanish silently.
//   - A carried topic nothing declares is the defect nobody sees, which is
//     why it used to be reported rather than failed on (finding **F11**). It
//     now fails unless the shape is listed in [carriedWithoutDeclaration].
//
// byDesign names the declared topics that are deliberately carried by
// something outside this run; an entry that is no longer needed fails, so
// the list cannot rot into a blanket exemption.
func planeRoundTrip(t *testing.T, label string, declared, published map[string]bool, filters []string, byDesign map[string]string) {
	t.Helper()
	if len(declared) == 0 {
		t.Fatalf("%s: no topics declared; the run produced no discovery payloads and the comparison would be vacuous", label)
	}
	if len(published) == 0 && len(filters) == 0 {
		t.Fatalf("%s: the plane wrote and subscribed nothing; the comparison would be vacuous", label)
	}
	carried := func(topic string) bool {
		if published[topic] {
			return true
		}
		for _, f := range filters {
			if topicMatchesFilter(topic, f) {
				return true
			}
		}
		return false
	}
	for _, topic := range sortedKeys(declared) {
		switch {
		case carried(topic):
			if reason, ok := byDesign[topic]; ok {
				t.Errorf("%s: %q is listed as carried elsewhere (%q) but this run carries it — "+
					"drop the entry so the list keeps meaning what it says", label, topic, reason)
			}
		case byDesign[topic] != "":
			continue
		default:
			t.Errorf("%s: declared but neither published nor subscribed: %q — a consumer creates this entity "+
				"and it either stays unavailable forever (state) or its commands vanish silently (command)", label, topic)
		}
	}
	for _, topic := range sortedKeys(published) {
		if declared[topic] {
			continue
		}
		if _, exempt := carriedWithoutDeclarationReason(topic); exempt {
			continue
		}
		// `<base>/info` describes the instance, not an entity (spec §6), and
		// replaces the `bridge/health` snapshot this list used to exempt.
		if isBridgeAnnounceTopic(topic) && strings.HasSuffix(topic, instanceInfoTail) {
			continue
		}
		t.Errorf("%s: published but not declared: %q — no discovery config names this topic, so no "+
			"entity is ever created for it and nothing anywhere reports that: the broker accepts the "+
			"publish and Home Assistant never subscribes. Either declare it, stop writing it, or add "+
			"its shape to carriedWithoutDeclaration with the reason", label, topic)
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// topicMatchesFilter implements MQTT topic-filter matching (MQTT 3.1.1
// §4.7): `+` matches exactly one level, `#` matches the remainder.
//
// A command topic is "carried" when a real subscription filter matches it,
// which is the only sense in which a daemon can be said to listen on it.
// Comparing against a hand-written copy of the filter instead would make
// the declaration agree with a second copy of itself.
func topicMatchesFilter(topic, filter string) bool {
	tParts := strings.Split(topic, "/")
	fParts := strings.Split(filter, "/")
	for i, f := range fParts {
		if f == "#" {
			// `#` must be the last level and matches the rest, including
			// the parent level itself.
			return i == len(fParts)-1 && i <= len(tParts)
		}
		if i >= len(tParts) {
			return false
		}
		if f != "+" && f != tParts[i] {
			return false
		}
	}
	return len(tParts) == len(fParts)
}
