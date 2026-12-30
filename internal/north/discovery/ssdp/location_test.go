// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ssdp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"
)

// TestIsDescriptionLocation pins which LOCATION is a CCU's device description:
// the fixed path on the responder's own LAN address, nothing else.
func TestIsDescriptionLocation(t *testing.T) {
	t.Parallel()

	const ccu = "192.0.2.29"
	tests := []struct {
		name      string
		location  string
		responder string
		want      bool
	}{
		{"CCU and openccu-lite form", "http://192.0.2.29/upnp/basic_dev.cgi", ccu, true},
		{"responder as an IPv4-mapped address", "http://192.0.2.29/upnp/basic_dev.cgi", "::ffff:192.0.2.29", true},
		{"https", "https://192.0.2.29/upnp/basic_dev.cgi", ccu, true},
		{"IPv6 literal", "http://[2001:db8::29]/upnp/basic_dev.cgi", "2001:db8::29", true},
		{"default port written out", "http://192.0.2.29:80/upnp/basic_dev.cgi", ccu, true},
		{"default https port written out", "https://192.0.2.29:443/upnp/basic_dev.cgi", ccu, true},

		{"another host", "http://192.0.2.30/upnp/basic_dev.cgi", ccu, false},
		{"host name", "http://ccu.example/upnp/basic_dev.cgi", ccu, false},
		{"no host", "http:///upnp/basic_dev.cgi", ccu, false},
		{"another port", "http://192.0.2.29:8080/upnp/basic_dev.cgi", ccu, false},
		{"port of the other scheme", "http://192.0.2.29:443/upnp/basic_dev.cgi", ccu, false},
		{"another scheme", "ftp://192.0.2.29/upnp/basic_dev.cgi", ccu, false},
		{"no scheme", "//192.0.2.29/upnp/basic_dev.cgi", ccu, false},
		{"userinfo", "http://user@192.0.2.29/upnp/basic_dev.cgi", ccu, false},
		{"empty userinfo", "http://@192.0.2.29/upnp/basic_dev.cgi", ccu, false},
		{"another path", "http://192.0.2.29/xml/device_description.xml", ccu, false},
		{"path below the description", "http://192.0.2.29/upnp/basic_dev.cgi/x", ccu, false},
		{"path with a dot segment", "http://192.0.2.29/x/../upnp/basic_dev.cgi", ccu, false},
		{"escaped path", "http://192.0.2.29/upnp%2Fbasic_dev.cgi", ccu, false},
		{"no path", "http://192.0.2.29", ccu, false},
		{"query", "http://192.0.2.29/upnp/basic_dev.cgi?ssdp=response", ccu, false},
		{"empty query", "http://192.0.2.29/upnp/basic_dev.cgi?", ccu, false},
		{"fragment", "http://192.0.2.29/upnp/basic_dev.cgi#x", ccu, false},
		{"empty fragment", "http://192.0.2.29/upnp/basic_dev.cgi#", ccu, false},
		{"unparseable", "://not-a-url", ccu, false},

		{"loopback", "http://127.0.0.1/upnp/basic_dev.cgi", "127.0.0.1", false},
		{"IPv6 loopback", "http://[::1]/upnp/basic_dev.cgi", "::1", false},
		{"unspecified", "http://0.0.0.0/upnp/basic_dev.cgi", "0.0.0.0", false},
		{"multicast", "http://239.255.255.250/upnp/basic_dev.cgi", "239.255.255.250", false},
		{"link-local", "http://169.254.169.254/upnp/basic_dev.cgi", "169.254.169.254", false},
		{"broadcast", "http://255.255.255.255/upnp/basic_dev.cgi", "255.255.255.255", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := isDescriptionLocation(tc.location, netip.MustParseAddr(tc.responder)); got != tc.want {
				t.Errorf("isDescriptionLocation(%q, %s) = %t, want %t", tc.location, tc.responder, got, tc.want)
			}
		})
	}

	if isDescriptionLocation("http://192.0.2.29/upnp/basic_dev.cgi", netip.Addr{}) {
		t.Error("a LOCATION without a known responder must not be a description")
	}
}

// lanStub is the transport of a scan under test: it hands every request to
// handler and counts them, so LAN addresses can be used without a network.
type lanStub struct {
	handler  http.HandlerFunc
	requests atomic.Int32
}

func (s *lanStub) RoundTrip(r *http.Request) (*http.Response, error) {
	s.requests.Add(1)
	w := httptest.NewRecorder()
	s.handler(w, r)
	resp := w.Result()
	resp.Request = r
	return resp, nil
}

// scanWith returns a Discoverer whose searches yield answers and whose
// fetches go to rt. Everything else is what New built.
func scanWith(rt http.RoundTripper, answers ...answer) *Discoverer {
	d := New(time.Minute, nil)
	d.sourceIPs = func() []net.IP { return []net.IP{net.IPv4(192, 0, 2, 1)} }
	d.search = func(context.Context, net.IP) ([]answer, error) { return answers, nil }
	d.http.Transport = rt
	return d
}

func answerFrom(responder, location string) answer {
	return answer{responder: netip.MustParseAddr(responder), location: location}
}

// genuineAnswer is the answer of a CCU at ip.
func genuineAnswer(ip string) answer {
	return answerFrom(ip, "http://"+ip+"/upnp/basic_dev.cgi")
}

// describe writes the description of a CCU.
func describe(w io.Writer, name, serial string) {
	_, _ = fmt.Fprintf(w, `<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><device>`+
		`<friendlyName>OpenCCU - %s</friendlyName><manufacturer>OpenCCU</manufacturer><modelName>OpenCCU</modelName>`+
		`<UDN>uuid:upnp-BasicDevice-1_0-%s</UDN></device></root>`, name, serial)
}

func TestScanFetchesDescriptionOfResponder(t *testing.T) {
	t.Parallel()
	var got atomic.Value
	lan := &lanStub{handler: func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.URL.String())
		describe(w, "Hausanlage", "3014F711A0001F0123456789")
	}}
	d := scanWith(lan, genuineAnswer("192.0.2.29"))

	d.scan(t.Context())

	list := d.List()
	if len(list) != 1 || list[0].Host != "192.0.2.29" || list[0].Name != "Hausanlage" {
		t.Fatalf("List() = %+v, want the CCU at 192.0.2.29", list)
	}
	if want := "http://192.0.2.29/upnp/basic_dev.cgi"; got.Load() != want {
		t.Errorf("requested %v, want %s", got.Load(), want)
	}
}

// TestScanFetchesFromTheResponderOnly pins that a LOCATION is requested only
// where a CCU serves its description: on the responder itself.
func TestScanFetchesFromTheResponderOnly(t *testing.T) {
	t.Parallel()
	tests := map[string]answer{
		"another host":  answerFrom("192.0.2.29", "http://192.0.2.30/upnp/basic_dev.cgi"),
		"loopback":      answerFrom("192.0.2.29", "http://127.0.0.1/upnp/basic_dev.cgi"),
		"loopback both": answerFrom("127.0.0.1", "http://127.0.0.1/upnp/basic_dev.cgi"),
		"another path":  answerFrom("192.0.2.29", "http://192.0.2.29/"),
		"query":         answerFrom("192.0.2.29", "http://192.0.2.29/upnp/basic_dev.cgi?x=1"),
	}
	for name, a := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			lan := &lanStub{handler: func(w http.ResponseWriter, _ *http.Request) { describe(w, "X", "0001ABCDEF") }}
			d := scanWith(lan, a)
			d.scan(t.Context())
			if n := lan.requests.Load(); n != 0 {
				t.Errorf("%d requests for %s, want none", n, a.location)
			}
			if got := d.List(); len(got) != 0 {
				t.Errorf("List() = %+v, want empty", got)
			}
		})
	}
}

// TestFetchDoesNotFollowRedirect drives the client New builds against real
// servers: a 3xx is no description, and its target is not requested.
func TestFetchDoesNotFollowRedirect(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		describe(w, "X", "0001ABCDEF")
	}))
	defer target.Close()
	srv := httptest.NewServer(http.RedirectHandler(target.URL+"/upnp/basic_dev.cgi", http.StatusFound))
	defer srv.Close()

	if ccu, ok := New(time.Minute, nil).fetch(t.Context(), srv.URL+"/upnp/basic_dev.cgi"); ok {
		t.Errorf("fetch = %+v, want no description for a redirect", ccu)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("redirect target got %d requests, want none", n)
	}
}

// TestDescriptionClientUsesNoProxy pins that the environment's proxy is not
// asked for a description: the box is on the local network.
func TestDescriptionClientUsesNoProxy(t *testing.T) {
	t.Parallel()
	tr, ok := New(time.Minute, nil).http.Transport.(*http.Transport)
	if !ok {
		t.Fatal("the description client must own an *http.Transport")
	}
	if tr.Proxy != nil {
		t.Error("Proxy is set, want a direct connection")
	}
}

func TestScanLimitsLocationsPerResponder(t *testing.T) {
	t.Parallel()
	// Several spellings of the one description a responder may name.
	const host = "192.0.2.29"
	prefixes := []string{"http://", "HTTP://", "Http://", "hTTP://", "https://", "HTTPS://"}
	answers := make([]answer, 0, len(prefixes)+1)
	for _, prefix := range prefixes {
		answers = append(answers, answerFrom(host, prefix+host+"/upnp/basic_dev.cgi"))
	}
	answers = append(answers, genuineAnswer("192.0.2.40"))
	lan := &lanStub{handler: func(w http.ResponseWriter, r *http.Request) {
		describe(w, "X", "SER-"+strings.ReplaceAll(r.URL.Hostname(), ".", ""))
	}}
	d := scanWith(lan, answers...)

	d.scan(t.Context())

	if got, want := lan.requests.Load(), int32(maxLocationsPerResponder+1); got != want {
		t.Errorf("%d requests, want %d", got, want)
	}
	if got := d.List(); len(got) != 2 {
		t.Errorf("List() = %+v, want both responders", got)
	}
}

func TestScanLimitsLocationsPerScan(t *testing.T) {
	t.Parallel()
	const responders = 200
	answers := make([]answer, 0, responders)
	for i := range responders {
		answers = append(answers, genuineAnswer(fmt.Sprintf("198.51.100.%d", i+1)))
	}
	lan := &lanStub{handler: func(w http.ResponseWriter, _ *http.Request) { describe(w, "X", "0001ABCDEF") }}
	d := scanWith(lan, answers...)

	d.scan(t.Context())

	if got := lan.requests.Load(); got != maxLocationsPerScan {
		t.Errorf("%d requests, want %d", got, maxLocationsPerScan)
	}
}

// TestScanKeepsBoundedEntries pins the size of the list, and that a CCU that
// answered in the latest scan is never the one that makes room.
func TestScanKeepsBoundedEntries(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		lan := &lanStub{handler: func(w http.ResponseWriter, _ *http.Request) { describe(w, "X", "0001ABCDEF") }}
		d := scanWith(lan)
		const ccu = "192.0.2.29"
		for round := range 4 {
			answers := make([]answer, 0, maxLocationsPerScan+1)
			answers = append(answers, genuineAnswer(ccu))
			for i := range maxLocationsPerScan {
				answers = append(answers, genuineAnswer(fmt.Sprintf("10.0.%d.%d", round, i+1)))
			}
			d.search = func(context.Context, net.IP) ([]answer, error) { return answers, nil }
			d.scan(t.Context())
			time.Sleep(time.Second)
		}

		list := d.List()
		if len(list) != maxEntries {
			t.Errorf("%d entries, want %d", len(list), maxEntries)
		}
		found := false
		for i := range list {
			found = found || list[i].Host == ccu
		}
		if !found {
			t.Errorf("the CCU at %s that answers every scan is not listed", ccu)
		}
	})
}

// TestScanListsEveryHostOfASerial pins that a serial two hosts report is two
// entries, in a stable order.
func TestScanListsEveryHostOfASerial(t *testing.T) {
	t.Parallel()
	lan := &lanStub{handler: func(w http.ResponseWriter, _ *http.Request) { describe(w, "Hausanlage", "0001ABCDEF") }}
	d := scanWith(lan, genuineAnswer("192.0.2.30"), genuineAnswer("192.0.2.29"))

	d.scan(t.Context())
	d.scan(t.Context())

	for range 20 {
		list := d.List()
		if len(list) != 2 {
			t.Fatalf("List() = %+v, want one entry per host", list)
		}
		if list[0].Host != "192.0.2.29" || list[1].Host != "192.0.2.30" {
			t.Fatalf("order = %s, %s, want by host", list[0].Host, list[1].Host)
		}
		if list[0].Serial != list[1].Serial {
			t.Fatalf("serials = %s, %s, want the same", list[0].Serial, list[1].Serial)
		}
	}
}

// blockingTransport never answers; a request ends with its context.
type blockingTransport struct {
	mu            sync.Mutex
	inFlight, max int
}

func (b *blockingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	b.mu.Lock()
	b.inFlight++
	b.max = max(b.max, b.inFlight)
	b.mu.Unlock()
	<-r.Context().Done()
	b.mu.Lock()
	b.inFlight--
	b.mu.Unlock()
	return nil, errors.New("no answer")
}

// TestScanEndsAtFetchDeadline pins the length of a scan whose responders do
// not serve their description, and how many are asked at a time.
func TestScanEndsAtFetchDeadline(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		answers := make([]answer, 0, maxLocationsPerScan)
		for i := range maxLocationsPerScan {
			answers = append(answers, genuineAnswer(fmt.Sprintf("198.51.100.%d", i+1)))
		}
		rt := &blockingTransport{}
		d := scanWith(rt, answers...)

		start := time.Now()
		d.scan(t.Context())

		if got, want := time.Since(start), 30*time.Second; got != want {
			t.Errorf("scan took %v, want %v", got, want)
		}
		if rt.max != 4 {
			t.Errorf("%d fetches at a time, want 4", rt.max)
		}
	})
}

func TestDescriptionTextIsCut(t *testing.T) {
	t.Parallel()
	// One ASCII byte before two-byte runes puts the limit inside a rune.
	long := "x" + strings.Repeat("ü", 400)
	body := `<root><device><friendlyName>` + long + `</friendlyName><manufacturer>OpenCCU` + long +
		`</manufacturer><modelName>` + long + `</modelName><UDN>uuid:a-0001ABCDEF</UDN></device></root>`

	ccu, ok := parseDeviceDescription([]byte(body), "http://192.0.2.29/upnp/basic_dev.cgi")
	if !ok {
		t.Fatal("description not accepted")
	}
	for field, got := range map[string]string{"Name": ccu.Name, "Manufacturer": ccu.Manufacturer, "Model": ccu.Model} {
		if len(got) > maxTextBytes || len(got) < maxTextBytes-1 {
			t.Errorf("%s has %d bytes, want it cut to %d", field, len(got), maxTextBytes)
		}
		if !utf8.ValidString(got) {
			t.Errorf("%s is cut inside a character", field)
		}
	}
}
