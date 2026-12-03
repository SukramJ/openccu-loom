// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package adapter

// checkRegaPath is the CCU's own readiness endpoint. The OCCU WebUI boot
// page (the "CCU is not yet ready" splash) polls this exact CGI in a JS
// loop and only proceeds once the body is the literal "OK".
// It is part of the OCCU package, so it works uniformly across eQ-3
// CCU2/CCU3, OpenCCU and OpenCCU — the only manufacturer-sanctioned,
// SSH-free, cross-variant "system fully started" signal.
const checkRegaPath = "/ise/checkrega.cgi"

// checkRegaReadyBody is the exact body the CGI returns once ReGaHss is up
// and serving. A 200 with any other body (or a connection error while
// lighttpd is still coming up) means "still booting".
const checkRegaReadyBody = "OK"
