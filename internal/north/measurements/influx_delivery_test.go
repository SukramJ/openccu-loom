// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package measurements

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestInfluxRedirectIsAFailure pins that samples are not counted as written
// because the page behind a redirect answers.
func TestInfluxRedirectIsAFailure(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.Handle("/api/v2/write", http.RedirectHandler("/page", http.StatusFound))
	mux.HandleFunc("/page", func(http.ResponseWriter, *http.Request) {})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	e := NewInfluxExporter(InfluxConfig{Endpoint: srv.URL, FlushInterval: time.Hour, Logger: slog.New(slog.DiscardHandler)})
	e.Export(Sample{CentralName: "ccu", InterfaceID: "i", ChannelAddress: "A:1", Parameter: "P", TS: time.Unix(1, 0)})
	if err := e.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m := e.Metrics(); m.Exported != 0 || m.Failures != 1 || m.Dropped != 1 {
		t.Errorf("metrics = %+v, want one failure and nothing exported", m)
	}
}

// TestASampleIsOneLine pins that a name which line protocol cannot carry costs
// its own sample and does not add or damage another one.
func TestASampleIsOneLine(t *testing.T) {
	t.Parallel()
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	e := NewInfluxExporter(InfluxConfig{Endpoint: srv.URL, FlushInterval: time.Hour, Logger: slog.New(slog.DiscardHandler)})
	good := Sample{CentralName: "ccu", InterfaceID: "i", ChannelAddress: "A:1", Parameter: "P", Value: 1, TS: time.Unix(1, 0)}
	const forged = "x value=1 1\nother,central=b"
	for _, set := range []func(*Sample){
		func(s *Sample) { s.CentralName = forged },
		func(s *Sample) { s.InterfaceID = forged },
		func(s *Sample) { s.ChannelAddress = forged },
		func(s *Sample) { s.Parameter = forged },
		func(s *Sample) { s.Parameter = "P\r" },
		func(s *Sample) { s.Parameter = `P\` },
		func(*Sample) {},
	} {
		s := good
		set(&s)
		e.Export(s)
	}
	if err := e.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want := "openccu_loom,central=ccu,interface_id=i,channel=A:1,parameter=P value=1 1000000000\n"; string(body) != want {
		t.Errorf("written:\n%swant:\n%s", body, want)
	}
	if m := e.Metrics(); m.Exported != 1 || m.Dropped != 6 {
		t.Errorf("metrics = %+v, want 1 exported and 6 dropped", m)
	}
}
