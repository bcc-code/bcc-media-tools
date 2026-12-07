package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"bcc-media-tools/editorial"
	"context"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/bcc-code/mediabank-bridge/log"
)

// roughCutDeleter says which drafts the caller may delete: tools admins any
// draft, everyone else only the drafts they started. Permissions are looked
// up once, so a list can ask for every draft. The editor learns it from
// RoughCut.can_delete, so it never repeats the rule.
func roughCutDeleter(email string) func(cut editorial.RoughCut) bool {
	if !canUseRoughCut(email) {
		return func(editorial.RoughCut) bool { return false }
	}
	admin := PermissionsForEmail(email).GetAdmin()
	return func(cut editorial.RoughCut) bool {
		return admin || strings.EqualFold(cut.CreatedBy, email)
	}
}

// DeleteRoughCut deletes a draft from the tools database: its clips and
// sources go with it. Nothing in Mediabanken is touched: a cut saved from
// the draft stays, and ContinueMediabankenCut makes a new draft from it.
// Tabs that have the draft open are told it was deleted.
func (r RoughCutAPI) DeleteRoughCut(ctx context.Context, req *connect.Request[apiv1.DeleteRoughCutRequest]) (*connect.Response[apiv1.Void], error) {
	email, err := requireRoughCut(req)
	if err != nil {
		return nil, err
	}
	id := req.Msg.GetId()
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("missing id"))
	}
	// Not in the middle of a save to Mediabanken, which writes the draft's
	// saved_vxid when it is done.
	unlock := r.saving.lock(id)
	defer unlock()

	cut, err := r.queries.GetRoughCut(ctx, id)
	if err != nil {
		return nil, roughCutErr(err)
	}
	if !roughCutDeleter(email)(cut) {
		return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("only tools admins and whoever started a draft can delete it"))
	}
	n, err := r.queries.DeleteRoughCut(ctx, id)
	if err != nil {
		return nil, roughCutErr(fmt.Errorf("delete rough cut: %w", err))
	}
	if n == 0 {
		return nil, roughCutErr(errRoughCutNotFound)
	}
	ev := log.L.Info().Str("id", id).Str("by", email).Str("saved_vxid", cut.SavedVxid)
	if cut.PendingVxid != "" {
		// An empty item left by a failed save; Mediabanken is never
		// changed from here, so it stays.
		ev = ev.Str("pending_vxid", cut.PendingVxid)
	}
	ev.Msg("rough cut: draft deleted")
	r.hub.deleted(id, email)
	return connect.NewResponse(&apiv1.Void{}), nil
}
