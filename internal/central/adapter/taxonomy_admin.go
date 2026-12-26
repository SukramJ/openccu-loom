// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"fmt"
	"strconv"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/model/taxonomy"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// TaxonomyAdmin edits the taxonomy nodes of a central. A system whose
// taxonomies nest (openccu-lite) edits them through its own node admin; a
// CCU's rooms and functions are flat and edited through its room and
// function scripts, so a node below a parent, a move, and any enum but
// rooms and functions are refused there with the tree feature.
type TaxonomyAdmin struct {
	rooms *RoomFunctionAdminDomain
	audit audit.Recorder
}

// NewTaxonomyAdmin wires the domain over the central registry.
func NewTaxonomyAdmin(r *central.Registry) *TaxonomyAdmin {
	return &TaxonomyAdmin{rooms: NewRoomFunctionAdminDomain(r)}
}

// SetAuditRecorder wires the audit sink. A node change records here, so
// REST and WebSocket callers leave the same entry.
// Returns the receiver so call sites can chain.
func (a *TaxonomyAdmin) SetAuditRecorder(rec audit.Recorder) *TaxonomyAdmin {
	a.audit = rec
	return a
}

// record writes the entry of one node change, once it succeeded. The
// central is the resolved one: a caller of a single-central daemon names none.
func (a *TaxonomyAdmin) record(ctx context.Context, centralName, op, enum, path string) {
	if u, err := a.rooms.resolve(centralName); err == nil {
		centralName = u.Name()
	}
	audit.RecordFrom(ctx, a.audit, audit.Entry{
		Action: audit.ActionRoomFunction, Central: centralName,
		Note: audit.SourceNote(ctx, "taxonomy."+op+" "+enum+"/"+path),
	})
}

// CreateNode adds a node named name below parent (a path inside the enum,
// "" for the root) and returns its path.
func (a *TaxonomyAdmin) CreateNode(ctx context.Context, centralName, enum, parent, name string) (string, error) {
	path, err := a.createNode(ctx, centralName, enum, parent, name)
	if err == nil {
		a.record(ctx, centralName, "create", enum, path+" "+strconv.Quote(name))
	}
	return path, err
}

func (a *TaxonomyAdmin) createNode(ctx context.Context, centralName, enum, parent, name string) (string, error) {
	u, err := a.rooms.resolve(centralName)
	if err != nil {
		return "", err
	}
	e := taxonomy.EnumID(enum)
	if admin, ok := u.HubModel.TaxonomyAdminRemote(); ok {
		ref, err := admin.CreateNode(ctx, e, taxonomy.Path(parent), name)
		return string(ref.Path), err
	}
	if err := flatOnly(u, e, parent != ""); err != nil {
		return "", err
	}
	var id int
	if e == taxonomy.EnumRoom {
		id, err = u.HubModel.CreateRoomRemote(ctx, name)
	} else {
		id, err = u.HubModel.CreateFunctionRemote(ctx, name)
	}
	if err != nil {
		return "", err
	}
	return strconv.Itoa(id), nil
}

// UpdateNode renames the node at path when name is set, and moves it below
// parent ("" for the root) at position when parent is set.
func (a *TaxonomyAdmin) UpdateNode(ctx context.Context, centralName, enum, path string, name, parent *string, position *int) error {
	renamed, err := a.updateNode(ctx, centralName, enum, path, name, parent, position)
	switch {
	case err == nil:
		a.record(ctx, centralName, "update", enum, path)
	case renamed:
		// The name reached the system before the move failed.
		a.record(ctx, centralName, "update", enum, path+" (partial: renamed, not moved)")
	}
	return err
}

// updateNode is UpdateNode without the entry; renamed reports a rename that
// landed before a later step failed.
func (a *TaxonomyAdmin) updateNode(
	ctx context.Context, centralName, enum, path string, name, parent *string, position *int,
) (renamed bool, err error) {
	u, err := a.rooms.resolve(centralName)
	if err != nil {
		return false, err
	}
	r := taxonomy.Ref{Enum: taxonomy.EnumID(enum), Path: taxonomy.Path(path)}
	if admin, ok := u.HubModel.TaxonomyAdminRemote(); ok {
		if name != nil {
			if err := admin.RenameNode(ctx, r, *name); err != nil {
				return false, err
			}
			renamed = true
		}
		if parent != nil || position != nil {
			to := taxonomy.Path("")
			if parent != nil {
				to = taxonomy.Path(*parent)
			} else if p, ok := r.Parent(); ok {
				to = p.Path
			}
			return renamed, admin.MoveNode(ctx, r, to, position)
		}
		return renamed, nil
	}
	if err := flatOnly(u, r.Enum, parent != nil || position != nil); err != nil {
		return false, err
	}
	if name == nil {
		return false, nil
	}
	current, err := flatNodeName(u, r)
	if err != nil {
		return false, err
	}
	if r.Enum == taxonomy.EnumRoom {
		return false, u.HubModel.RenameRoomRemote(ctx, current, *name)
	}
	return false, u.HubModel.RenameFunctionRemote(ctx, current, *name)
}

// DeleteNode removes the node at path; the addresses assigned to it keep
// existing and lose the assignment.
func (a *TaxonomyAdmin) DeleteNode(ctx context.Context, centralName, enum, path string) error {
	if err := a.deleteNode(ctx, centralName, enum, path); err != nil {
		return err
	}
	a.record(ctx, centralName, "delete", enum, path)
	return nil
}

func (a *TaxonomyAdmin) deleteNode(ctx context.Context, centralName, enum, path string) error {
	u, err := a.rooms.resolve(centralName)
	if err != nil {
		return err
	}
	r := taxonomy.Ref{Enum: taxonomy.EnumID(enum), Path: taxonomy.Path(path)}
	if admin, ok := u.HubModel.TaxonomyAdminRemote(); ok {
		return admin.DeleteNode(ctx, r)
	}
	if err := flatOnly(u, r.Enum, false); err != nil {
		return err
	}
	current, err := flatNodeName(u, r)
	if err != nil {
		return err
	}
	if r.Enum == taxonomy.EnumRoom {
		return u.HubModel.DeleteRoomRemote(ctx, current)
	}
	return u.HubModel.DeleteFunctionRemote(ctx, current)
}

// flatOnly refuses what a flat taxonomy cannot do: nest or move a node
// (the tree feature, which a CCU does not offer), or edit an enum other
// than rooms and functions.
func flatOnly(u *central.Unit, e taxonomy.EnumID, nests bool) error {
	if nests {
		if err := u.Features().Require(u.Name(), hmenum.FeatureTaxonomyTree, hub.ErrNoRoomMutator); err != nil {
			return err
		}
	}
	if e != taxonomy.EnumRoom && e != taxonomy.EnumFunction {
		return fmt.Errorf("%w: central %s has no enum %q", hmerr.ErrValidation, u.Name(), e)
	}
	return nil
}

// flatNodeName resolves a flat node's current display name, which the
// CCU's room and function scripts are keyed by.
func flatNodeName(u *central.Unit, r taxonomy.Ref) (string, error) {
	var tax *taxonomy.Taxonomy
	if u.DeviceDetails != nil {
		tax = u.DeviceDetails.Taxonomy()
	}
	n, ok := tax.Node(r)
	if !ok {
		if r.Enum == taxonomy.EnumRoom {
			return "", fmt.Errorf("%w: %s", hub.ErrRoomNotFound, r)
		}
		return "", fmt.Errorf("%w: %s", hub.ErrFunctionNotFound, r)
	}
	return n.Name, nil
}
