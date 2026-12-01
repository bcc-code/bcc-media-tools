package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"bcc-media-tools/editorial"
	"context"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/bcc-code/mediabank-bridge/log"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// The common intro and outro lists of the Rough Cut Editor (plan decision
// 5): managed in the editor, stored in tools, empty at the start.

const (
	introOutroIntro = "intro"
	introOutroOutro = "outro"
)

// canManageIntroOutro: only tools admins add to and remove from the lists,
// to keep them tidy; everyone who can use the editor picks from them (plan
// decision 6). The editor learns it from ListIntroOutroResponse.can_manage.
func canManageIntroOutro(email string) bool {
	return canUseRoughCut(email) && PermissionsForEmail(email).GetAdmin()
}

func requireIntroOutroAdmin[T any](req *connect.Request[T]) (string, error) {
	email, err := requireRoughCut(req)
	if err != nil {
		return "", err
	}
	if !canManageIntroOutro(email) {
		return "", connect.NewError(connect.CodePermissionDenied, fmt.Errorf("only tools admins can change the intro and outro lists"))
	}
	return email, nil
}

func (r RoughCutAPI) ListIntroOutro(ctx context.Context, req *connect.Request[apiv1.Void]) (*connect.Response[apiv1.ListIntroOutroResponse], error) {
	email, err := requireRoughCut(req)
	if err != nil {
		return nil, err
	}
	rows, err := r.queries.ListIntroOutro(ctx)
	if err != nil {
		return nil, roughCutErr(fmt.Errorf("list intro/outro: %w", err))
	}
	resp := &apiv1.ListIntroOutroResponse{CanManage: canManageIntroOutro(email)}
	for _, row := range rows {
		resp.Entries = append(resp.Entries, introOutroToProto(row))
	}
	return connect.NewResponse(resp), nil
}

// AddIntroOutro adds a video to a list. Only items the editor can cut are
// accepted, so a chosen intro or outro can always be saved.
func (r RoughCutAPI) AddIntroOutro(ctx context.Context, req *connect.Request[apiv1.AddIntroOutroRequest]) (*connect.Response[apiv1.IntroOutro], error) {
	email, err := requireIntroOutroAdmin(req)
	if err != nil {
		return nil, err
	}
	kind := req.Msg.GetKind()
	if kind != introOutroIntro && kind != introOutroOutro {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("kind must be %q or %q", introOutroIntro, introOutroOutro))
	}
	vxID := strings.TrimSpace(req.Msg.GetVXID())
	if vxID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("missing VXID"))
	}
	if err := r.requireMediabanken(); err != nil {
		return nil, err
	}
	asset, err := r.lookupAsset(ctx, vxID, false)
	if err != nil {
		return nil, err
	}
	switch {
	case asset.GetIsSequence():
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s is a cut, not a video", vxID))
	case asset.GetUnsupported() == unsupportedNoVideo:
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s has no video", vxID))
	case asset.GetUnsupported() == unsupportedFrameRate:
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s is %d fps; only 25 and 50 fps can be used", vxID, asset.GetFrameRate()))
	}

	row := editorial.RoughCutIntroOutro{
		ID:             uuid.NewString(),
		Kind:           kind,
		Vxid:           vxID,
		Title:          asset.GetTitle(),
		FrameRate:      int64(asset.GetFrameRate()),
		DurationFrames: asset.GetDurationFrames(),
		AddedBy:        email,
		AddedAt:        time.Now().UnixMilli(),
	}
	n, err := r.queries.AddIntroOutro(ctx, editorial.AddIntroOutroParams(row))
	if err != nil {
		return nil, roughCutErr(fmt.Errorf("add intro/outro: %w", err))
	}
	if n == 0 {
		return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("%s is already in the %s list", vxID, kind))
	}
	log.L.Info().Str("kind", kind).Str("vxid", vxID).Str("by", email).Msg("rough cut: added to the intro/outro list")
	return connect.NewResponse(introOutroToProto(row)), nil
}

// RemoveIntroOutro removes an entry. Drafts that use the video keep it.
func (r RoughCutAPI) RemoveIntroOutro(ctx context.Context, req *connect.Request[apiv1.RemoveIntroOutroRequest]) (*connect.Response[apiv1.Void], error) {
	email, err := requireIntroOutroAdmin(req)
	if err != nil {
		return nil, err
	}
	id := req.Msg.GetId()
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("missing id"))
	}
	n, err := r.queries.RemoveIntroOutro(ctx, id)
	if err != nil {
		return nil, roughCutErr(fmt.Errorf("remove intro/outro: %w", err))
	}
	if n == 0 {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("no intro/outro entry %s", id))
	}
	log.L.Info().Str("id", id).Str("by", email).Msg("rough cut: removed from the intro/outro list")
	return connect.NewResponse(&apiv1.Void{}), nil
}

func introOutroToProto(row editorial.RoughCutIntroOutro) *apiv1.IntroOutro {
	return &apiv1.IntroOutro{
		Id:             row.ID,
		Kind:           row.Kind,
		VXID:           row.Vxid,
		Title:          row.Title,
		FrameRate:      int32(row.FrameRate),
		DurationFrames: row.DurationFrames,
		AddedBy:        row.AddedBy,
		AddedAt:        timestamppb.New(time.UnixMilli(row.AddedAt)),
	}
}
