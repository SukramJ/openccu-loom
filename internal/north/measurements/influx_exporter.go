// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package measurements

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/SukramJ/openccu-loom/internal/httpx"
)

// DefaultInfluxMeasurement is the line-protocol measurement name used
// when the config does not override it.
const DefaultInfluxMeasurement = "openccu_loom"

// InfluxConfig configures an [InfluxExporter]. Endpoint, Org, Bucket and
// Token are required for a working exporter; the rest default.
type InfluxConfig struct {
	Endpoint    string // base URL, e.g. http://influx:8086
	Org         string
	Bucket      string
	Token       string // write token (a secret; sourced from env per ADR 0027)
	Measurement string // line-protocol measurement; default openccu_loom

	FlushInterval time.Duration // default DefaultFlushInterval
	MaxBuffer     int           // default DefaultMaxBuffer
	HTTPClient    *http.Client  // default: 10s timeout
	Logger        *slog.Logger
}

// InfluxExporter forwards recorded samples to an InfluxDB v2 endpoint via
// line protocol over HTTP — standard library only, no client dependency
// (same lean-binary reasoning as the OTLP exporter, ADR 0037). It buffers
// internally and flushes on an interval; Export never blocks and drops
// the oldest sample on overflow so a slow collector cannot stall the bus.
type InfluxExporter struct {
	writeURL    string
	token       string
	measurement string
	client      *http.Client
	logger      *slog.Logger
	maxBuffer   int

	mu  sync.Mutex
	buf []Sample

	cancel context.CancelFunc
	done   chan struct{}

	exported atomic.Int64
	dropped  atomic.Int64
	failures atomic.Int64
}

// NewInfluxExporter builds an exporter and starts its background flush
// loop. Call Shutdown to stop it and flush the tail.
func NewInfluxExporter(cfg InfluxConfig) *InfluxExporter {
	measurement := cfg.Measurement
	if measurement == "" {
		measurement = DefaultInfluxMeasurement
	}
	flush := cfg.FlushInterval
	if flush <= 0 {
		flush = DefaultFlushInterval
	}
	maxBuf := cfg.MaxBuffer
	if maxBuf <= 0 {
		maxBuf = DefaultMaxBuffer
	}
	client := cfg.HTTPClient
	if client == nil {
		client = httpx.NewClient(10 * time.Second)
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	q := url.Values{}
	q.Set("org", cfg.Org)
	q.Set("bucket", cfg.Bucket)
	q.Set("precision", "ns")
	writeURL := strings.TrimRight(cfg.Endpoint, "/") + "/api/v2/write?" + q.Encode()

	ctx, cancel := context.WithCancel(context.Background())
	e := &InfluxExporter{
		writeURL:    writeURL,
		token:       cfg.Token,
		measurement: measurement,
		client:      httpx.WithoutRedirects(client),
		logger:      logger,
		maxBuffer:   maxBuf,
		cancel:      cancel,
		done:        make(chan struct{}),
	}
	go e.loop(ctx, flush)
	return e
}

// Export buffers a sample, dropping the oldest on overflow. Non-blocking.
// A sample whose tags have no form in line protocol is dropped and counted.
func (e *InfluxExporter) Export(s Sample) {
	if !validTag(s.CentralName) || !validTag(s.InterfaceID) || !validTag(s.ChannelAddress) || !validTag(s.Parameter) {
		e.dropped.Add(1)
		return
	}
	e.mu.Lock()
	if len(e.buf) >= e.maxBuffer {
		copy(e.buf, e.buf[1:])
		e.buf = e.buf[:len(e.buf)-1]
		e.dropped.Add(1)
	}
	e.buf = append(e.buf, s)
	e.mu.Unlock()
}

// Shutdown stops the loop and flushes the tail, bounded by ctx.
func (e *InfluxExporter) Shutdown(ctx context.Context) error {
	e.cancel()
	select {
	case <-e.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// InfluxMetrics is a snapshot of the exporter's counters.
type InfluxMetrics struct {
	Exported int64
	Dropped  int64
	Failures int64
}

// Metrics returns the cumulative counters since start.
func (e *InfluxExporter) Metrics() InfluxMetrics {
	if e == nil {
		return InfluxMetrics{}
	}
	return InfluxMetrics{
		Exported: e.exported.Load(),
		Dropped:  e.dropped.Load(),
		Failures: e.failures.Load(),
	}
}

func (e *InfluxExporter) loop(ctx context.Context, flush time.Duration) {
	defer close(e.done)
	ticker := time.NewTicker(flush)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			// Final flush on a fresh, bounded context — the loop ctx is
			// already cancelled, but the tail must still be written.
			flushCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			e.flush(flushCtx) //nolint:contextcheck // shutdown flush must not inherit the cancelled loop ctx
			cancel()
			return
		case <-ticker.C:
			e.flush(ctx)
		}
	}
}

func (e *InfluxExporter) drain() []Sample {
	e.mu.Lock()
	if len(e.buf) == 0 {
		e.mu.Unlock()
		return nil
	}
	out := e.buf
	e.buf = make([]Sample, 0, len(out))
	e.mu.Unlock()
	return out
}

// requeue puts a failed batch back in front of the samples that arrived while
// the flush was in flight, so a transient outage retries on the next tick
// instead of losing everything buffered since the last successful write. The
// combined buffer stays bounded by maxBuffer; on overflow the oldest samples
// are dropped and counted — bounded, metered loss, never a silent one.
func (e *InfluxExporter) requeue(batch []Sample) {
	if len(batch) == 0 {
		return
	}
	e.mu.Lock()
	combined := make([]Sample, 0, len(batch)+len(e.buf))
	combined = append(combined, batch...)
	combined = append(combined, e.buf...)
	if over := len(combined) - e.maxBuffer; over > 0 {
		combined = combined[over:]
		e.dropped.Add(int64(over))
	}
	e.buf = combined
	e.mu.Unlock()
}

// retryableStatus reports whether an Influx write may succeed on a later
// attempt with the same body. A rejected payload or a rejected token never
// will, so those batches are dropped rather than requeued — keeping them would
// wedge the buffer full of poison and push live samples out of it.
func retryableStatus(code int) bool {
	return code == http.StatusTooManyRequests || code >= 500
}

func (e *InfluxExporter) flush(ctx context.Context) {
	batch := e.drain()
	if len(batch) == 0 {
		return
	}
	body := e.lineProtocol(batch)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.writeURL, strings.NewReader(body))
	if err != nil {
		e.failures.Add(1)
		e.logger.Warn("measurements.export.request_err", slog.String("err", httpx.WithoutURL(err).Error()))
		return
	}
	req.Header.Set("Authorization", "Token "+e.token)
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	resp, err := e.client.Do(req)
	if err != nil {
		e.failures.Add(1)
		e.requeue(batch)
		e.logger.Warn("measurements.export.post_err",
			slog.Int("samples", len(batch)), slog.String("err", httpx.WithoutURL(err).Error()))
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		e.failures.Add(1)
		retryable := retryableStatus(resp.StatusCode)
		if retryable {
			e.requeue(batch)
		} else {
			e.dropped.Add(int64(len(batch)))
		}
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		e.logger.Warn("measurements.export.bad_status",
			slog.Int("status", resp.StatusCode),
			slog.Int("samples", len(batch)),
			slog.Bool("requeued", retryable),
			slog.String("body", string(snippet)))
		return
	}
	// Drain the body so the connection can be reused.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	e.exported.Add(int64(len(batch)))
}

// MeasurementName is the line-protocol measurement every sample is
// written under.
func (e *InfluxExporter) MeasurementName() string { return e.measurement }

// lineProtocol renders a batch as InfluxDB line protocol, one line per
// sample: <measurement>,<tags> value=<v> <ts_ns>.
func (e *InfluxExporter) lineProtocol(batch []Sample) string {
	var b strings.Builder
	for i := range batch {
		s := &batch[i]
		b.WriteString(escapeMeasurement(e.measurement))
		b.WriteString(",central=")
		b.WriteString(escapeTag(s.CentralName))
		b.WriteString(",interface_id=")
		b.WriteString(escapeTag(s.InterfaceID))
		b.WriteString(",channel=")
		b.WriteString(escapeTag(s.ChannelAddress))
		b.WriteString(",parameter=")
		b.WriteString(escapeTag(s.Parameter))
		b.WriteString(" value=")
		b.WriteString(strconv.FormatFloat(s.Value, 'g', -1, 64))
		b.WriteByte(' ')
		b.WriteString(strconv.FormatInt(s.TS.UnixNano(), 10))
		b.WriteByte('\n')
	}
	return b.String()
}

// validTag reports whether line protocol can carry s as a tag value. A line
// break ends the line, and what follows would be read as a sample of its own; a
// backslash at the end escapes the separator behind it. Neither can be escaped.
func validTag(s string) bool {
	return !strings.ContainsFunc(s, unicode.IsControl) && !strings.HasSuffix(s, `\`)
}

// tagEscaper escapes the characters that are significant in line-protocol
// tag keys/values: comma, space and equals.
var tagEscaper = strings.NewReplacer(",", `\,`, " ", `\ `, "=", `\=`)

// measurementEscaper escapes comma and space in the measurement name.
var measurementEscaper = strings.NewReplacer(",", `\,`, " ", `\ `)

func escapeTag(s string) string         { return tagEscaper.Replace(s) }
func escapeMeasurement(s string) string { return measurementEscaper.Replace(s) }

// compile-time assertion that InfluxExporter satisfies the seam.
var _ Exporter = (*InfluxExporter)(nil)
