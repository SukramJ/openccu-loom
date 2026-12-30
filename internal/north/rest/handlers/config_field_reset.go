// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/configstore"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// ResetConfigField reverts a single config field to its default by
// removing just that leaf from the owning section's persisted JSON
// (pruning now-empty parent objects, and dropping the whole section row
// when nothing is left). The overlay then re-fills the field from the
// built-in default, so its source flips back to "default" while the
// rest of the section keeps its overrides. This is the per-field
// counterpart to DeleteConfigSection's whole-section reset.
func ResetConfigField(svc ConfigAdminService, rec audit.Recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svc == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "Config service unavailable", ""))
			return
		}
		path := strings.TrimSpace(chi.URLParam(r, "path"))
		section := owningSection(path)
		if section == "" {
			problem.Write(w, http.StatusBadRequest,
				problem.New(problem.TypeValidation, r, "Unknown config field", path))
			return
		}

		row, err := svc.GetSection(r.Context(), section)
		if errors.Is(err, sqlite.ErrSectionNotFound) {
			// No override stored → already at default. Idempotent success.
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err != nil {
			writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "Section read failed", err)
			return
		}

		rel := strings.TrimPrefix(strings.TrimPrefix(path, string(section)), ".")
		actor := identityFromCtx(r.Context())

		// path == section → whole-section reset (same as DELETE section).
		if rel == "" {
			if derr := svc.DeleteSection(r.Context(), section); derr != nil && !errors.Is(derr, sqlite.ErrSectionNotFound) {
				if writeLastLoginRefusal(w, r, derr) {
					return
				}
				writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "Section delete failed", derr)
				return
			}
			recordFieldReset(r.Context(), rec, actor, path)
			w.WriteHeader(http.StatusNoContent)
			return
		}

		var obj map[string]any
		if len(row.ValueJSON) > 0 {
			if uerr := json.Unmarshal(row.ValueJSON, &obj); uerr != nil {
				writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "Stored section is not an object", uerr)
				return
			}
		}
		if obj == nil || !deleteLeaf(obj, strings.Split(rel, ".")) {
			// Field was not present in the override → already default.
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if len(obj) == 0 {
			if derr := svc.DeleteSection(r.Context(), section); derr != nil && !errors.Is(derr, sqlite.ErrSectionNotFound) {
				if writeLastLoginRefusal(w, r, derr) {
					return
				}
				writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "Section delete failed", derr)
				return
			}
		} else {
			next, merr := json.Marshal(obj)
			if merr != nil {
				writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "Section encode failed", merr)
				return
			}
			if _, perr := svc.PutSection(r.Context(), section, next, actor); perr != nil {
				if writeLastLoginRefusal(w, r, perr) {
					return
				}
				writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "Section write failed", perr)
				return
			}
		}
		recordFieldReset(r.Context(), rec, actor, path)
		w.WriteHeader(http.StatusNoContent)
	}
}

func recordFieldReset(ctx context.Context, rec audit.Recorder, actor, path string) {
	if rec == nil {
		return
	}
	audit.RecordFrom(ctx, rec, audit.Entry{
		User:   actor,
		Action: audit.ActionConfigSectionUpdate,
		Note:   "field reset: " + path,
	})
}

// owningSection returns the longest known section that is a prefix of
// the dotted field path (so "north.rest.auth.oidc.client_secret" maps to
// the "north.rest.auth.oidc" section rather than "north.rest"). Empty
// when no section owns the path.
func owningSection(path string) configstore.Section {
	if path == "" {
		return ""
	}
	var best configstore.Section
	for _, s := range configstore.AllSections() {
		ss := string(s)
		if path == ss || strings.HasPrefix(path, ss+".") {
			if len(ss) > len(string(best)) {
				best = s
			}
		}
	}
	return best
}

// deleteLeaf removes the leaf reached by parts from a decoded JSON
// object, pruning parent objects left empty by the deletion. Returns
// true when a value was actually removed.
func deleteLeaf(obj map[string]any, parts []string) bool {
	if len(parts) == 0 {
		return false
	}
	if len(parts) == 1 {
		if _, ok := obj[parts[0]]; !ok {
			return false
		}
		delete(obj, parts[0])
		return true
	}
	child, ok := obj[parts[0]].(map[string]any)
	if !ok {
		return false
	}
	deleted := deleteLeaf(child, parts[1:])
	if deleted && len(child) == 0 {
		delete(obj, parts[0])
	}
	return deleted
}
