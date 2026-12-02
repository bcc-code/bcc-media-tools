package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"bcc-media-tools/editorial"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/bcc-code/bcc-media-flows/services/vidispine/vsapi"
	"github.com/bcc-code/mediabank-bridge/log"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// RoughCutAPI backs the Rough Cut Editor (docs/rough-cut-editor-plan.md):
// drafts are stored in the tools database (the editorial SQLite db) and
// written to Mediabanken as a Vidispine sequence on request.
type RoughCutAPI struct {
	db      *sql.DB
	queries *editorial.Queries
	// shapes gives a source's frame rate, length and audio channels.
	shapes shapeReader
	// writer writes cuts to Mediabanken; nil when Vidispine isn't configured.
	writer sequenceWriter
	// users maps a login email to a Cantemo username for RunAs; may be nil.
	users cantemoUsers
	// items reads items and existing cuts in Mediabanken; nil when
	// Vidispine isn't configured.
	items mediabankenReader
	// saving holds one lock per draft, so a double click on Save can't
	// create two items. Continuing a cut locks "continue:<cut>", so a double
	// click can't create two drafts.
	saving *keyedMutex
	// hub tells open editor tabs who else has a draft open and when it was
	// saved (roughcut_watch.go).
	hub *roughCutHub
}

// shapeReader is the part of vidispine.Client saving needs.
type shapeReader interface {
	GetShapes(itemVXID string) (*vsapi.ShapeResult, error)
}

func NewRoughCutAPI(db *sql.DB, shapes shapeReader, writer sequenceWriter, users cantemoUsers, items mediabankenReader) *RoughCutAPI {
	return &RoughCutAPI{
		db:      db,
		queries: editorial.New(db),
		shapes:  shapes,
		writer:  writer,
		users:   users,
		items:   items,
		saving:  &keyedMutex{locks: map[string]*sync.Mutex{}},
		hub:     newRoughCutHub(),
	}
}

var errRoughCutNotFound = errors.New("rough cut not found")

// canUseRoughCut: v1 is open to everyone logged in to tools (plan decision 6).
// Restricting it later means adding a permission and changing only this.
func canUseRoughCut(email string) bool {
	return email != ""
}

// requireRoughCut authenticates the caller and returns their email.
func requireRoughCut[T any](req *connect.Request[T]) (string, error) {
	email := getEmail(req)
	if email == "" {
		return "", connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("missing email header"))
	}
	if !canUseRoughCut(email) {
		return "", connect.NewError(connect.CodePermissionDenied, fmt.Errorf("not authorized to use the rough cut editor"))
	}
	return email, nil
}

func isNotFound(err error) bool {
	return errors.Is(err, errRoughCutNotFound) || errors.Is(err, sql.ErrNoRows)
}

func roughCutErr(err error) error {
	if isNotFound(err) {
		return connect.NewError(connect.CodeNotFound, errRoughCutNotFound)
	}
	return connect.NewError(connect.CodeInternal, err)
}

func (r RoughCutAPI) CreateRoughCut(ctx context.Context, req *connect.Request[apiv1.CreateRoughCutRequest]) (*connect.Response[apiv1.RoughCut], error) {
	email, err := requireRoughCut(req)
	if err != nil {
		return nil, err
	}
	if req.Msg.GetSourceVxid() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("missing source_vxid"))
	}
	now := time.Now().UnixMilli()
	id := uuid.NewString()
	if err := r.queries.CreateRoughCut(ctx, editorial.CreateRoughCutParams{
		ID:         id,
		Title:      req.Msg.GetTitle(),
		SourceVxid: req.Msg.GetSourceVxid(),
		CreatedBy:  email,
		CreatedAt:  now,
		UpdatedAt:  now,
		UpdatedBy:  email,
	}); err != nil {
		return nil, roughCutErr(fmt.Errorf("create rough cut: %w", err))
	}
	return r.loadRoughCut(ctx, id)
}

func (r RoughCutAPI) GetRoughCut(ctx context.Context, req *connect.Request[apiv1.GetRoughCutRequest]) (*connect.Response[apiv1.RoughCut], error) {
	if _, err := requireRoughCut(req); err != nil {
		return nil, err
	}
	return r.loadRoughCut(ctx, req.Msg.GetId())
}

func (r RoughCutAPI) loadRoughCut(ctx context.Context, id string) (*connect.Response[apiv1.RoughCut], error) {
	draft, err := r.readDraft(ctx, r.queries, id)
	if err != nil {
		return nil, roughCutErr(err)
	}
	return connect.NewResponse(draft), nil
}

// readDraft is the whole draft as the editor gets it: with its clips and the
// videos in its Sources panel (the meeting first).
func (r RoughCutAPI) readDraft(ctx context.Context, q *editorial.Queries, id string) (*apiv1.RoughCut, error) {
	cut, segs, err := r.readRoughCut(ctx, q, id)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListRoughCutSources(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	draft := roughCutToProto(cut, segs)
	sources := make([]*apiv1.RoughCutSource, 0, len(rows))
	for _, s := range rows {
		sources = append(sources, &apiv1.RoughCutSource{Vxid: s.Vxid, KeepGaps: s.KeepGaps != 0})
	}
	// Drafts saved before the Sources panel have no rows: just the meeting.
	draft.Sources = panelSources(cut.SourceVxid, sources)
	return draft, nil
}

// panelSources is the Sources list as stored: the meeting first (added with
// Keep gaps on if missing), then the others in the order given, without
// empty entries or repeats.
func panelSources(meeting string, sources []*apiv1.RoughCutSource) []*apiv1.RoughCutSource {
	out := []*apiv1.RoughCutSource{{Vxid: meeting, KeepGaps: true}}
	seen := map[string]bool{"": true}
	for _, s := range sources {
		v := s.GetVxid()
		if seen[v] {
			continue
		}
		seen[v] = true
		if v == meeting {
			out[0] = &apiv1.RoughCutSource{Vxid: meeting, KeepGaps: s.GetKeepGaps()}
			continue
		}
		out = append(out, &apiv1.RoughCutSource{Vxid: v, KeepGaps: s.GetKeepGaps()})
	}
	return out
}

func (r RoughCutAPI) readRoughCut(ctx context.Context, q *editorial.Queries, id string) (editorial.RoughCut, []editorial.RoughCutSegment, error) {
	cut, err := q.GetRoughCut(ctx, id)
	if err != nil {
		return cut, nil, err
	}
	segs, err := q.ListRoughCutSegments(ctx, id)
	if err != nil {
		return cut, nil, fmt.Errorf("list segments: %w", err)
	}
	return cut, segs, nil
}

func (r RoughCutAPI) ListRoughCuts(ctx context.Context, req *connect.Request[apiv1.ListRoughCutsRequest]) (*connect.Response[apiv1.ListRoughCutsResponse], error) {
	email, err := requireRoughCut(req)
	if err != nil {
		return nil, err
	}
	var cuts []editorial.RoughCut
	if src := req.Msg.GetSourceVxid(); src != "" {
		cuts, err = r.queries.ListRoughCutsForSource(ctx, src)
	} else {
		cuts, err = r.queries.ListRoughCuts(ctx)
	}
	if err != nil {
		return nil, roughCutErr(fmt.Errorf("list rough cuts: %w", err))
	}
	canDelete := roughCutDeleter(email)
	resp := &apiv1.ListRoughCutsResponse{}
	for _, c := range cuts {
		p := roughCutToProto(c, nil)
		p.OpenBy = r.hub.openBy(c.ID)
		p.CanDelete = canDelete(c)
		resp.RoughCuts = append(resp.RoughCuts, p)
	}
	return connect.NewResponse(resp), nil
}

// SaveRoughCut replaces the draft's contents, if the caller saw the current
// version. A stale version fails with ABORTED (saved elsewhere meanwhile).
func (r RoughCutAPI) SaveRoughCut(ctx context.Context, req *connect.Request[apiv1.SaveRoughCutRequest]) (*connect.Response[apiv1.RoughCut], error) {
	email, err := requireRoughCut(req)
	if err != nil {
		return nil, err
	}
	msg := req.Msg
	for i, s := range msg.GetSegments() {
		if err := validateSegment(s); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("segment %d: %w", i+1, err))
		}
	}
	if err := validateSources(msg.GetSources()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, roughCutErr(fmt.Errorf("begin tx: %w", err))
	}
	defer func() { _ = tx.Rollback() }()
	qtx := r.queries.WithTx(tx)

	n, err := qtx.UpdateRoughCut(ctx, editorial.UpdateRoughCutParams{
		Title:     msg.GetTitle(),
		IntroVxid: msg.GetIntroVxid(),
		OutroVxid: msg.GetOutroVxid(),
		UpdatedAt: time.Now().UnixMilli(),
		UpdatedBy: email,
		ID:        msg.GetId(),
		Version:   msg.GetVersion(),
	})
	if err != nil {
		return nil, roughCutErr(fmt.Errorf("update rough cut: %w", err))
	}
	if n == 0 {
		if _, err := qtx.GetRoughCut(ctx, msg.GetId()); err != nil {
			return nil, roughCutErr(err)
		}
		return nil, connect.NewError(connect.CodeAborted, fmt.Errorf("the draft was changed elsewhere; reload it"))
	}
	if err := qtx.DeleteRoughCutSegments(ctx, msg.GetId()); err != nil {
		return nil, roughCutErr(fmt.Errorf("delete segments: %w", err))
	}
	for i, s := range msg.GetSegments() {
		if err := qtx.InsertRoughCutSegment(ctx, editorial.InsertRoughCutSegmentParams{
			RoughCutID: msg.GetId(),
			Position:   int64(i),
			Vxid:       s.GetVXID(),
			InSamples:  s.GetInSamples(),
			OutSamples: s.GetOutSamples(),
			Timebase:   int64(s.GetTimebase()),
			ChapterID:  s.GetChapterId(),
		}); err != nil {
			return nil, roughCutErr(fmt.Errorf("insert segment: %w", err))
		}
	}
	cut, err := qtx.GetRoughCut(ctx, msg.GetId())
	if err != nil {
		return nil, roughCutErr(err)
	}
	if err := qtx.DeleteRoughCutSources(ctx, msg.GetId()); err != nil {
		return nil, roughCutErr(fmt.Errorf("delete sources: %w", err))
	}
	for i, s := range panelSources(cut.SourceVxid, msg.GetSources()) {
		keep := int64(0)
		if s.GetKeepGaps() {
			keep = 1
		}
		if err := qtx.InsertRoughCutSource(ctx, editorial.InsertRoughCutSourceParams{
			RoughCutID: msg.GetId(),
			Position:   int64(i),
			Vxid:       s.GetVxid(),
			KeepGaps:   keep,
		}); err != nil {
			return nil, roughCutErr(fmt.Errorf("insert source: %w", err))
		}
	}
	draft, err := r.readDraft(ctx, qtx, msg.GetId())
	if err != nil {
		return nil, roughCutErr(err)
	}
	if err := tx.Commit(); err != nil {
		return nil, roughCutErr(fmt.Errorf("commit: %w", err))
	}
	r.hub.changed(msg.GetId())
	return connect.NewResponse(draft), nil
}

// maxRoughCutSources caps the Sources panel: a meeting and a few other
// videos in practice; the cap keeps a bad client from storing thousands.
const maxRoughCutSources = 50

// VX- and an id: digits in Mediabanken; letters too in the tests.
var vxidPattern = regexp.MustCompile(`^VX-[0-9A-Za-z]+$`)

// validateSources checks the Sources list sent with a draft: at most
// maxRoughCutSources entries, each a VXID (empty entries are dropped later).
func validateSources(sources []*apiv1.RoughCutSource) error {
	if len(sources) > maxRoughCutSources {
		return fmt.Errorf("too many sources (%d, at most %d)", len(sources), maxRoughCutSources)
	}
	for i, s := range sources {
		if v := s.GetVxid(); v != "" && !vxidPattern.MatchString(v) {
			return fmt.Errorf("source %d: %q is not a VXID", i+1, v)
		}
	}
	return nil
}

func validateSegment(s *apiv1.RoughCutSegment) error {
	if s.GetVXID() == "" {
		return fmt.Errorf("missing VXID")
	}
	if !roughCutFrameRates[int64(s.GetTimebase())] {
		return fmt.Errorf("timebase %d is not supported (25 or 50)", s.GetTimebase())
	}
	if s.GetInSamples() < 0 || s.GetOutSamples() <= s.GetInSamples() {
		return fmt.Errorf("out must be after in")
	}
	return nil
}

// SaveRoughCutToMediabanken writes the draft to Mediabanken as a sequence:
// into the item it was last saved to, or a new item when as_new is set or it
// was never saved. It does not start processing (plan decision 14). The
// caller passes the draft version it shows, so a draft changed since (by a
// late autosave or a colleague) is not saved unseen.
func (r RoughCutAPI) SaveRoughCutToMediabanken(ctx context.Context, req *connect.Request[apiv1.SaveRoughCutToMediabankenRequest]) (*connect.Response[apiv1.SaveRoughCutToMediabankenResponse], error) {
	email, err := requireRoughCut(req)
	if err != nil {
		return nil, err
	}
	if r.writer == nil || r.shapes == nil {
		return nil, connect.NewError(connect.CodeUnavailable, fmt.Errorf("Mediabanken is not configured"))
	}
	id := req.Msg.GetId()
	unlock := r.saving.lock(id)
	defer unlock()

	cut, segs, err := r.readRoughCut(ctx, r.queries, id)
	if err != nil {
		return nil, roughCutErr(err)
	}
	if req.Msg.GetVersion() != cut.Version {
		return nil, connect.NewError(connect.CodeAborted, fmt.Errorf("the draft was changed since it was loaded; reload it before saving"))
	}

	doc, err := r.sequenceFor(ctx, cut, segs)
	if err != nil {
		return nil, err
	}
	body, err := marshalSequence(doc)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("build sequence: %w", err))
	}

	title := cut.Title
	if title == "" {
		title = "Rough cut of " + cut.SourceVxid
	}

	var target string
	if req.Msg.GetAsNew() || cut.SavedVxid == "" {
		target, err = r.newItem(ctx, cut, title, email)
		if err != nil {
			return nil, err
		}
	} else {
		target = cut.SavedVxid
		if err := r.writer.SetSequenceTitle(ctx, target, title); err != nil {
			return nil, mediabankenErr(err, target)
		}
	}

	if err := r.writer.PutSequence(ctx, target, body); err != nil {
		return nil, mediabankenErr(err, target)
	}

	if _, err := r.queries.SetRoughCutSaved(ctx, editorial.SetRoughCutSavedParams{
		SavedVxid: target,
		SavedBy:   email,
		SavedAt:   time.Now().UnixMilli(),
		ID:        id,
	}); err != nil {
		return nil, roughCutErr(fmt.Errorf("record save: %w", err))
	}
	r.hub.changed(id)
	saved, err := r.loadRoughCut(ctx, id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&apiv1.SaveRoughCutToMediabankenResponse{VXID: target, RoughCut: saved.Msg}), nil
}

// newItem returns the item a new save writes to. An item left over from a new
// save whose write failed (pending_vxid) is reused, so retrying doesn't leave
// empty items in Mediabanken. Otherwise a new item is created and recorded as
// pending until its sequence is written; the draft keeps pointing at its last
// good cut until then.
func (r RoughCutAPI) newItem(ctx context.Context, cut editorial.RoughCut, title, email string) (string, error) {
	if cut.PendingVxid != "" {
		err := r.writer.SetSequenceTitle(ctx, cut.PendingVxid, title)
		if err == nil {
			return cut.PendingVxid, nil
		}
		if !errors.Is(err, errItemNotFound) {
			return "", connect.NewError(connect.CodeInternal, err)
		}
		// Deleted in Mediabanken meanwhile: create a fresh one.
	}
	target, err := r.createItem(ctx, title, email)
	if err != nil {
		return "", connect.NewError(connect.CodeInternal, err)
	}
	if _, err := r.queries.SetRoughCutPendingVxid(ctx, editorial.SetRoughCutPendingVxidParams{PendingVxid: target, ID: cut.ID}); err != nil {
		return "", roughCutErr(fmt.Errorf("record new item %s: %w", target, err))
	}
	return target, nil
}

func mediabankenErr(err error, vxID string) error {
	if errors.Is(err, errItemNotFound) {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the saved cut %s is no longer in Mediabanken; use Save as new", vxID))
	}
	return connect.NewError(connect.CodeInternal, err)
}

// createItem creates the sequence item as the person saving, so Cantemo shows
// them as its creator. If they can't be matched to one Cantemo user, or
// Vidispine refuses RunAs, the service account creates it; saved_by in the
// tools database still records who saved.
func (r RoughCutAPI) createItem(ctx context.Context, title, email string) (string, error) {
	runAs := ""
	if r.users != nil {
		username, ok, err := r.users.UsernameByEmail(ctx, email)
		if err != nil {
			log.L.Warn().Err(err).Msg("rough cut: Cantemo user lookup failed; saving as the service account")
		} else if ok {
			runAs = username
		}
	}
	vxID, err := r.writer.CreateSequenceItem(ctx, title, runAs)
	if runAs != "" && errors.Is(err, errRunAsRefused) {
		log.L.Warn().Err(err).Msg("rough cut: RunAs refused; saving as the service account")
		vxID, err = r.writer.CreateSequenceItem(ctx, title, "")
	}
	return vxID, err
}

// sequenceFor builds the cut's SequenceDocument: intro, segments, outro.
// Every source must be 25 or 50 fps (plan §8, Known limits), each clip must be
// in its source's frame rate (so cut points land on frames) and must end
// within the source.
func (r RoughCutAPI) sequenceFor(ctx context.Context, cut editorial.RoughCut, segs []editorial.RoughCutSegment) (*sequenceDocument, error) {
	info := r.sourceLookup()
	whole := func(vxID string) (seqClip, error) {
		i, err := info(vxID)
		if err != nil {
			return seqClip{}, err
		}
		if i.Duration <= 0 {
			return seqClip{}, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("%s has no duration", vxID))
		}
		return seqClip{VXID: vxID, In: 0, Out: i.Duration, Timebase: i.FPS, Channels: i.Channels}, nil
	}

	var clips []seqClip
	if cut.IntroVxid != "" {
		c, err := whole(cut.IntroVxid)
		if err != nil {
			return nil, err
		}
		clips = append(clips, c)
	}
	for n, s := range segs {
		i, err := info(s.Vxid)
		if err != nil {
			return nil, err
		}
		if s.Timebase != i.FPS {
			return nil, connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("clip %d: timebase %d doesn't match %s at %d fps", n+1, s.Timebase, s.Vxid, i.FPS))
		}
		if i.Duration > 0 && s.OutSamples > i.Duration {
			return nil, connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("clip %d ends after the end of %s (frame %d of %d)", n+1, s.Vxid, s.OutSamples, i.Duration))
		}
		clips = append(clips, seqClip{VXID: s.Vxid, In: s.InSamples, Out: s.OutSamples, Timebase: s.Timebase, Channels: i.Channels})
	}
	if cut.OutroVxid != "" {
		c, err := whole(cut.OutroVxid)
		if err != nil {
			return nil, err
		}
		clips = append(clips, c)
	}

	doc, err := buildSequence(clips)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return doc, nil
}

// sourceLookup returns a reader of source info for one request: it caches
// per item and refuses frame rates v1 can't save (plan §8, Known limits).
// Errors are connect errors.
func (r RoughCutAPI) sourceLookup() func(vxID string) (sourceInfo, error) {
	infos := map[string]sourceInfo{}
	return func(vxID string) (sourceInfo, error) {
		if i, ok := infos[vxID]; ok {
			return i, nil
		}
		shapes, err := r.shapes.GetShapes(vxID)
		if err != nil {
			return sourceInfo{}, connect.NewError(connect.CodeInternal, fmt.Errorf("read %s: %w", vxID, err))
		}
		i, err := sourceInfoFromShapes(vxID, shapes)
		if err != nil {
			return sourceInfo{}, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		if !roughCutFrameRates[i.FPS] {
			return sourceInfo{}, connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("%s is %d fps; only 25 and 50 fps videos can be used", vxID, i.FPS))
		}
		infos[vxID] = i
		return i, nil
	}
}

func roughCutToProto(c editorial.RoughCut, segs []editorial.RoughCutSegment) *apiv1.RoughCut {
	out := &apiv1.RoughCut{
		Id:         c.ID,
		Title:      c.Title,
		SourceVxid: c.SourceVxid,
		IntroVxid:  c.IntroVxid,
		OutroVxid:  c.OutroVxid,
		Version:    c.Version,
		CreatedBy:  c.CreatedBy,
		CreatedAt:  timestamppb.New(time.UnixMilli(c.CreatedAt)),
		UpdatedAt:  timestamppb.New(time.UnixMilli(c.UpdatedAt)),
		UpdatedBy:  c.UpdatedBy,
		SavedVxid:  c.SavedVxid,
		SavedBy:    c.SavedBy,
	}
	if c.SavedAt != 0 {
		out.SavedAt = timestamppb.New(time.UnixMilli(c.SavedAt))
	}
	for _, s := range segs {
		out.Segments = append(out.Segments, &apiv1.RoughCutSegment{
			VXID:       s.Vxid,
			InSamples:  s.InSamples,
			OutSamples: s.OutSamples,
			Timebase:   int32(s.Timebase),
			ChapterId:  s.ChapterID,
		})
	}
	return out
}

// keyedMutex hands out one mutex per key. Locks are never removed; there are
// a few drafts a month.
type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func (k *keyedMutex) lock(key string) (unlock func()) {
	k.mu.Lock()
	l, ok := k.locks[key]
	if !ok {
		l = &sync.Mutex{}
		k.locks[key] = l
	}
	k.mu.Unlock()
	l.Lock()
	return l.Unlock
}
