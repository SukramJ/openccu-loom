// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rest

import (
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

// TestOpenAPIDeclaresEveryStatusCodeTheHandlersEmit pins, for the
// operations whose handlers were found emitting a status their spec entry
// did not list, that assets/openapi.yaml now declares each such code. The
// request validator never checks responses, so a generated client treats
// an undeclared code as impossible and surfaces it as a generic failure.
// Each row names the handler branch that produces the code.
func TestOpenAPIDeclaresEveryStatusCodeTheHandlersEmit(t *testing.T) {
	t.Parallel()
	_, thisFile, _, _ := runtime.Caller(0)
	specPath := filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "assets", "openapi.yaml")
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = false
	doc, err := loader.LoadFromFile(specPath)
	if err != nil {
		t.Fatalf("load spec: %v", err)
	}

	cases := []struct {
		method, path string
		code         int
		branch       string
	}{
		{http.MethodDelete, "/sysvars/{name}", http.StatusBadRequest, "requireMutationHub: central missing or unknown"},
		{http.MethodPut, "/sysvars/{name}", http.StatusBadRequest, "requireMutationHub: central missing or unknown"},
		{http.MethodPost, "/alarm/zones/{id}/acknowledge", http.StatusConflict, "engine.ErrNoIncident"},
		{http.MethodPost, "/alarm/outputs/{id}/test", http.StatusBadRequest, "DecodeJSONStatus on a malformed body"},
		{http.MethodPost, "/alarm/outputs/{id}/test", http.StatusBadGateway, "TestFire upstream failure"},
		{http.MethodPost, "/install-mode/search", http.StatusBadRequest, "DecodeJSONStatus on a malformed body"},
		{http.MethodGet, "/auth/oidc/callback", http.StatusSeeOther, "http.Redirect(..., StatusSeeOther) on success and on error"},
		{http.MethodPost, "/devices/{addr}/channels/{no}/config/import", http.StatusLocked, "enforceEditLock on a MASTER/LINK snapshot"},
		{http.MethodPost, "/system/ccu/{central}/reboot", http.StatusUnprocessableEntity, "backends.ErrUnsupported"},
		{http.MethodPost, "/devices/{addr}/install-mode", http.StatusUnprocessableEntity, "backends.ErrUnsupported"},
		{http.MethodGet, "/sysvars/{name}", http.StatusBadRequest, "requireReadHub: name held by several centrals"},
		{http.MethodGet, "/sysvars/{name}", http.StatusServiceUnavailable, "requireReadHub: no hub wired"},
		{http.MethodPut, "/warnings/{id}/silence", http.StatusRequestEntityTooLarge, "DecodeJSONStatus on an oversized body"},
		{http.MethodPost, "/admin/tls/certificate", http.StatusRequestEntityTooLarge, "form or part above the size limit"},
		{http.MethodPost, "/devices/{addr}/channels/{no}/config/import", http.StatusRequestEntityTooLarge, "DecodeJSONStatus on an oversized body"},
		{http.MethodPost, "/system/update/install", http.StatusRequestEntityTooLarge, "DecodeJSONStatus on an oversized body"},
		{http.MethodGet, "/sbom", http.StatusNotModified, "http.ServeContent on a matching ETag"},
		{http.MethodGet, "/sbom", http.StatusInternalServerError, "damaged archive"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path+" "+strconv.Itoa(tc.code), func(t *testing.T) {
			t.Parallel()
			item := doc.Paths.Find(tc.path)
			if item == nil {
				t.Fatalf("path %s not in spec", tc.path)
			}
			op := item.GetOperation(tc.method)
			if op == nil {
				t.Fatalf("%s %s not in spec", tc.method, tc.path)
			}
			if op.Responses.Status(tc.code) == nil {
				t.Fatalf("%s %s: handler emits %d (%s) but the spec declares only %v",
					tc.method, tc.path, tc.code, tc.branch, declaredCodes(op))
			}
		})
	}
}

// TestOpenAPIDeclaresCentralOnHubObjects pins that every operation on one
// sysvar or program that picks its hub from `?central=` declares the
// parameter, on the operation or on its path.
func TestOpenAPIDeclaresCentralOnHubObjects(t *testing.T) {
	t.Parallel()
	_, thisFile, _, _ := runtime.Caller(0)
	doc, err := openapi3.NewLoader().LoadFromFile(filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "assets", "openapi.yaml"))
	if err != nil {
		t.Fatalf("load spec: %v", err)
	}
	for _, path := range []string{"/sysvars/{name}", "/sysvars/{name}/usage", "/programs/{id}", "/programs/{id}/execute"} {
		item := doc.Paths.Find(path)
		for method, op := range item.Operations() {
			if item.Parameters.GetByInAndName("query", "central") == nil && op.Parameters.GetByInAndName("query", "central") == nil {
				t.Errorf("%s %s does not declare the central query parameter", method, path)
			}
		}
	}
}

func declaredCodes(op *openapi3.Operation) []string {
	codes := make([]string, 0, op.Responses.Len())
	for code := range op.Responses.Map() {
		codes = append(codes, code)
	}
	return codes
}
