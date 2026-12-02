package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"bcc-media-tools/editorial"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/bcc-code/mediabank-bridge/log"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Opening a meeting in the Rough Cut Editor: what the editor needs to know
// about the item, the cuts that already use it (drafts here, and cuts in
// Mediabanken made by this editor or the old one), and continuing one of
// those cuts (plan decisions 8 and 17).

// Values of RoughCutAsset.unsupported.
const (
	unsupportedNoVideo   = "no_video"
	unsupportedFrameRate = "frame_rate"
)

func (r RoughCutAPI) requireMediabanken() error {
	if r.items == nil || r.shapes == nil {
		return connect.NewError(connect.CodeUnavailable, fmt.Errorf("Mediabanken is not configured"))
	}
	return nil
}

func notInMediabanken(err error, vxID string) error {
	if errors.Is(err, errItemNotFound) {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("%s is not in Mediabanken", vxID))
	}
	return connect.NewError(connect.CodeInternal, err)
}

func (r RoughCutAPI) GetRoughCutAsset(ctx context.Context, req *connect.Request[apiv1.GetRoughCutAssetRequest]) (*connect.Response[apiv1.RoughCutAsset], error) {
	if _, err := requireRoughCut(req); err != nil {
		return nil, err
	}
	vxID := req.Msg.GetVXID()
	if err := checkVXID("VXID", vxID); err != nil {
		return nil, err
	}
	if err := r.requireMediabanken(); err != nil {
		return nil, err
	}
	out, err := r.lookupAsset(ctx, vxID, true)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(out), nil
}

// lookupAsset reads what the editor needs to know about an item; chapters
// only when withChapters. Errors are connect errors.
func (r RoughCutAPI) lookupAsset(ctx context.Context, vxID string, withChapters bool) (*apiv1.RoughCutAsset, error) {
	info, err := r.items.ItemInfo(ctx, vxID)
	if err != nil {
		return nil, notInMediabanken(err, vxID)
	}
	out := &apiv1.RoughCutAsset{VXID: vxID, Title: info.Title, IsSequence: info.IsSequence}
	if info.IsSequence {
		return out, nil
	}

	shapes, err := r.shapes.GetShapes(vxID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("read %s: %w", vxID, err))
	}
	src, err := sourceInfoFromShapes(vxID, shapes)
	var frameRate frameRateError
	switch {
	case errors.As(err, &frameRate):
		out.FrameRate = int32(frameRate.rounded())
		out.Unsupported = unsupportedFrameRate
		return out, nil
	case errors.Is(err, errNoVideo):
		out.Unsupported = unsupportedNoVideo
		return out, nil
	case err != nil:
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out.FrameRate = int32(src.FPS)
	out.DurationFrames = src.Duration
	out.StartFrames = startFrames(info.StartTimecode, src.FPS)
	if !roughCutFrameRates[src.FPS] {
		out.Unsupported = unsupportedFrameRate
		return out, nil
	}
	if !withChapters {
		return out, nil
	}
	// Chapters only help; the editor opens without them.
	if subclips, err := r.items.Chapters(ctx, vxID); err != nil {
		log.L.Warn().Err(err).Str("vxid", vxID).Msg("rough cut: could not read chapters")
	} else {
		out.Chapters = roughCutChapters(subclips, src.FPS, out.StartFrames, src.Duration)
	}
	return out, nil
}

// ListMediabankenCuts lists the cuts in Mediabanken that use the item, found
// through the relations Vidispine adds when a sequence is written. Cuts
// deleted since are left out (their relation stays behind), and so are cuts
// that can't be read, so one bad item never keeps the editor from opening.
func (r RoughCutAPI) ListMediabankenCuts(ctx context.Context, req *connect.Request[apiv1.ListMediabankenCutsRequest]) (*connect.Response[apiv1.ListMediabankenCutsResponse], error) {
	if _, err := requireRoughCut(req); err != nil {
		return nil, err
	}
	vxID := req.Msg.GetSourceVxid()
	if vxID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("missing source_vxid"))
	}
	if err := r.requireMediabanken(); err != nil {
		return nil, err
	}
	ids, err := r.items.CutsUsing(ctx, vxID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	type found struct {
		info itemInfo
		err  error
	}
	results := make([]found, len(ids))
	var wg sync.WaitGroup
	limit := make(chan struct{}, 8)
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			info, err := r.items.ItemInfo(ctx, id)
			results[i] = found{info, err}
		}()
	}
	wg.Wait()

	// The draft that saves to each cut (the most recent if several), from
	// one query rather than one per cut.
	draftOf := map[string]string{}
	if len(ids) > 0 {
		drafts, err := r.queries.ListRoughCutsSavedTo(ctx, ids)
		if err != nil {
			return nil, roughCutErr(fmt.Errorf("list rough cuts: %w", err))
		}
		for _, d := range drafts { // newest first
			if _, ok := draftOf[d.SavedVxid]; !ok {
				draftOf[d.SavedVxid] = d.ID
			}
		}
	}

	resp := &apiv1.ListMediabankenCutsResponse{}
	for i, id := range ids {
		res := results[i]
		if errors.Is(res.err, errItemNotFound) {
			continue
		}
		if res.err != nil {
			log.L.Warn().Err(res.err).Str("cut", id).Str("source", vxID).Msg("rough cut: skipping a cut that can't be read")
			continue
		}
		if !res.info.IsSequence {
			continue
		}
		cut := &apiv1.MediabankenCut{
			VXID:       id,
			Title:      res.info.Title,
			CreatedBy:  res.info.User,
			RoughCutId: draftOf[id],
		}
		if !res.info.Created.IsZero() {
			cut.CreatedAt = timestamppb.New(res.info.Created)
		}
		resp.Cuts = append(resp.Cuts, cut)
	}
	sort.SliceStable(resp.Cuts, func(i, j int) bool {
		return resp.Cuts[i].GetCreatedAt().AsTime().After(resp.Cuts[j].GetCreatedAt().AsTime())
	})
	return connect.NewResponse(resp), nil
}

// ContinueMediabankenCut returns the draft that saves to the cut, or creates
// one from the cut's sequence (the video track; audio tracks are rebuilt on
// save). The new draft points at the cut, so Save updates it.
func (r RoughCutAPI) ContinueMediabankenCut(ctx context.Context, req *connect.Request[apiv1.ContinueMediabankenCutRequest]) (*connect.Response[apiv1.RoughCut], error) {
	email, err := requireRoughCut(req)
	if err != nil {
		return nil, err
	}
	vxID := req.Msg.GetVXID()
	if err := checkVXID("VXID", vxID); err != nil {
		return nil, err
	}
	if src := req.Msg.GetSourceVxid(); src != "" {
		if err := checkVXID("source_vxid", src); err != nil {
			return nil, err
		}
	}
	if err := r.requireMediabanken(); err != nil {
		return nil, err
	}
	unlock := r.saving.lock("continue:" + vxID)
	defer unlock()

	// The draft that saves to the cut, if there is one. One deleted between
	// finding and reading it is passed over: then the next, or a new draft.
	for {
		draft, err := r.queries.GetRoughCutBySavedVxid(ctx, vxID)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return nil, roughCutErr(fmt.Errorf("find draft of %s: %w", vxID, err))
		}
		res, err := r.loadRoughCut(ctx, draft.ID)
		if connect.CodeOf(err) != connect.CodeNotFound {
			return res, err
		}
	}

	info, err := r.items.ItemInfo(ctx, vxID)
	if err != nil {
		return nil, notInMediabanken(err, vxID)
	}
	if !info.IsSequence {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("%s is not a cut", vxID))
	}
	doc, err := r.items.ReadSequence(ctx, vxID)
	if err != nil {
		return nil, notInMediabanken(err, vxID)
	}
	lookup := r.sourceLookup()
	clips, err := clipsFromSequence(doc, lookup)
	if err != nil {
		var ce *connect.Error
		if errors.As(err, &ce) {
			// The message keeps the clip number; the code says why.
			return nil, connect.NewError(ce.Code(), fmt.Errorf("can't continue %s: %w", vxID, err))
		}
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("can't continue %s: %w", vxID, err))
	}

	// The intro and outro first: they can be longer than the meeting's
	// clips, and must not be taken for the meeting.
	bookends := r.findBookends(ctx, clips, lookup)

	source := req.Msg.GetSourceVxid()
	if source == "" {
		source = mostUsedSource(bookends.clips)
	}
	if source == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("%s has no clips", vxID))
	}

	id, err := r.createFromCut(ctx, vxID, source, email, info, bookends)
	if err != nil {
		return nil, roughCutErr(err)
	}
	log.L.Info().Str("cut", vxID).Str("draft", id).Int("clips", len(bookends.clips)).
		Str("intro", bookends.intro).Str("outro", bookends.outro).Msg("rough cut: continued a Mediabanken cut")
	return r.loadRoughCut(ctx, id)
}

// cutBookends is a sequence's clips with the intro and outro taken out.
type cutBookends struct {
	intro, outro string
	clips        []seqClip
}

// findBookends: a sequence doesn't say which clip is the intro or outro.
// A first clip that is a whole video from the Intro list becomes the intro,
// and a last one that is a whole video from the Outro list the outro, so a
// cut from the old editor continues as it was made. At least one clip is
// left as a clip. Without the lists every clip stays a clip.
func (r RoughCutAPI) findBookends(ctx context.Context, clips []seqClip, lookup func(string) (sourceInfo, error)) cutBookends {
	out := cutBookends{clips: clips}
	if len(clips) < 2 {
		return out
	}
	rows, err := r.queries.ListIntroOutro(ctx)
	if err != nil {
		log.L.Warn().Err(err).Msg("rough cut: could not read the intro/outro lists")
		return out
	}
	listed := map[string]bool{}
	for _, row := range rows {
		listed[row.Kind+":"+row.Vxid] = true
	}
	// Whole, give or take a frame at each end: the old editor's cuts can be
	// a frame off from rounding between timebases.
	whole := func(c seqClip) bool {
		src, err := lookup(c.VXID)
		return err == nil && c.Timebase == src.FPS && c.In <= 1 && c.Out >= src.Duration-1
	}
	if first := out.clips[0]; listed[introOutroIntro+":"+first.VXID] && whole(first) {
		out.intro = first.VXID
		out.clips = out.clips[1:]
	}
	if len(out.clips) < 2 {
		return out
	}
	if last := out.clips[len(out.clips)-1]; listed[introOutroOutro+":"+last.VXID] && whole(last) {
		out.outro = last.VXID
		out.clips = out.clips[:len(out.clips)-1]
	}
	return out
}

// createFromCut stores a draft that saves back to the cut. saved_by is the
// cut's creator in Mediabanken (a username, not an email: the old editor's
// cuts have no tools record).
func (r RoughCutAPI) createFromCut(ctx context.Context, cutVxid, source, email string, info itemInfo, cut cutBookends) (string, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	qtx := r.queries.WithTx(tx)

	now := time.Now().UnixMilli()
	savedAt := now
	if !info.Created.IsZero() {
		savedAt = info.Created.UnixMilli()
	}
	id := uuid.NewString()
	if err := qtx.CreateRoughCutFromSaved(ctx, editorial.CreateRoughCutFromSavedParams{
		ID:         id,
		Title:      info.Title,
		SourceVxid: source,
		IntroVxid:  cut.intro,
		OutroVxid:  cut.outro,
		CreatedBy:  email,
		CreatedAt:  now,
		UpdatedAt:  now,
		UpdatedBy:  email,
		SavedVxid:  cutVxid,
		SavedBy:    info.User,
		SavedAt:    savedAt,
	}); err != nil {
		return "", fmt.Errorf("create rough cut: %w", err)
	}
	for i, c := range cut.clips {
		if err := qtx.InsertRoughCutSegment(ctx, editorial.InsertRoughCutSegmentParams{
			RoughCutID: id,
			Position:   int64(i),
			Vxid:       c.VXID,
			InSamples:  c.In,
			OutSamples: c.Out,
			Timebase:   c.Timebase,
		}); err != nil {
			return "", fmt.Errorf("insert segment: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit: %w", err)
	}
	return id, nil
}
