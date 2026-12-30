// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rest

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

// Server is a small wrapper around [*http.Server] with a blocking
// Start plus a Shutdown that honors the supplied context.
type Server struct {
	srv    *http.Server
	logger *slog.Logger
	listen string
	// addr captures the bound listener address (after Start picks the
	// real port when listen was `:0`). atomic so Addr() can race-safely
	// observe the assignment from a different goroutine.
	addr atomic.Value
	// tls is non-nil when the listener serves HTTPS. The certificate is
	// resolved per-handshake through the reloader so it can rotate
	// without a restart.
	tls *CertReloader
	// plainPeers are the addresses served without TLS on an HTTPS listener;
	// nil for none. See [Server.ServePlainTo].
	plainPeers *net.IPNet
}

// ServePlainTo makes an HTTPS listener speak plain HTTP with the peers in
// network. It is for the Supervisor of Home Assistant, which reaches the web
// interface over http only, on the network inside the host: the sidebar would
// be gone, and with it the login of whoever has no account of their own.
func (s *Server) ServePlainTo(network *net.IPNet) { s.plainPeers = network }

// mixedListener wraps every connection in TLS except those of plain.
type mixedListener struct {
	net.Listener
	config *tls.Config
	plain  *net.IPNet
}

// Accept implements [net.Listener].
func (l mixedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if a, ok := c.RemoteAddr().(*net.TCPAddr); ok && l.plain.Contains(a.IP) {
		return c, nil
	}
	return tls.Server(c, l.config), nil
}

// EnableTLS switches the listener to HTTPS, resolving the certificate
// through r on every handshake. Call before Start.
func (s *Server) EnableTLS(r *CertReloader) {
	s.tls = r
	s.srv.TLSConfig = r.TLSConfig()
}

// NewServer constructs a Server bound to listen. handler is typically
// the router from [NewRouter], but any [http.Handler] works.
func NewServer(listen string, handler http.Handler, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		listen: listen,
		logger: logger,
		srv: &http.Server{
			Addr:              listen,
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout:       120 * time.Second,
		},
	}
}

// Start listens on the configured address and blocks until the
// server is shut down. Returns [http.ErrServerClosed] on a clean
// shutdown.
func (s *Server) Start() error {
	lc := net.ListenConfig{}
	ln, err := lc.Listen(context.Background(), "tcp", s.listen)
	if err != nil {
		return err
	}
	bound := ln.Addr().String()
	s.addr.Store(bound)
	s.srv.Addr = bound
	if s.tls != nil {
		s.logger.Info("rest.listen", slog.String("addr", bound), slog.String("scheme", "https"))
		if s.plainPeers != nil {
			// ServeTLS adds these itself; Serve offers HTTP/2 only when they
			// are in the server's own configuration.
			s.srv.TLSConfig.NextProtos = []string{"h2", "http/1.1"}
			if err := s.srv.Serve(mixedListener{Listener: ln, config: s.srv.TLSConfig, plain: s.plainPeers}); !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		}
		// Cert + key are supplied through TLSConfig.GetCertificate, so
		// the file arguments stay empty.
		if err := s.srv.ServeTLS(ln, "", ""); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
	s.logger.Info("rest.listen", slog.String("addr", bound), slog.String("scheme", "http"))
	if err := s.srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Addr returns the bound address after Start has assigned it. Useful
// when ":0" was passed as listen. Returns the configured listen string
// before Start completes.
func (s *Server) Addr() string {
	if v, ok := s.addr.Load().(string); ok && v != "" {
		return v
	}
	return s.listen
}

// RegisterOnShutdown registers fn to run when Shutdown begins, before the
// server waits for open requests to finish (http.Server.RegisterOnShutdown).
// A long-lived response — an event stream — that ends only on its own
// signal registers that signal here; otherwise Shutdown waits for it until
// its context expires.
func (s *Server) RegisterOnShutdown(fn func()) {
	s.srv.RegisterOnShutdown(fn)
}

// Shutdown gracefully stops the server.
func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info("rest.shutdown")
	return s.srv.Shutdown(ctx)
}
