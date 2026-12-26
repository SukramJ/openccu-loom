// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

// checkRegaPath is the CCU's own readiness endpoint. The WebUI's "not yet
// ready" error page polls it and opens the start page once the body is "OK"
// (OpenCCU-Base src/webui/www/error/error-503.html:58-80). The CGI runs a
// one-line ReGa script and prints its output
// (src/webui/www/ise/checkrega.cgi). It needs neither a login nor SSH.
const checkRegaPath = "/ise/checkrega.cgi"

// checkRegaReadyBody is the exact body the CGI returns once ReGaHss is up
// and serving. A 200 with any other body (or a connection error while
// lighttpd is still coming up) means "still booting".
const checkRegaReadyBody = "OK"
