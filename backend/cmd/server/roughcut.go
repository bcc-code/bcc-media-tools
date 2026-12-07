package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"bcc-media-tools/editorial"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/bcc-code/bcc-media-flows/services/vidispine/vsapi"
	"github.com/bcc-code/mediabank-bridge/log"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// RoughCutAPI backs the Rough Cut Editor (docs/rough-cut-editor-plan.md):
// drafts are stored in the tools database (the editorial SQLite db) and
// written to Mediabanken as a Vidispine sequence on request.
type RoughCutAPI struct {
	db      *sql.DB
	queries *editorial.Queries
	// shapes gives a source's frame rate, length and audio channels.
	shapes shapeReader
	// writer writes cuts to Mediabanken.
	writer sequenceWriter
	// users maps a login email to a Cantemo username; nil in tests that
	// don't need it (cantemoUsername).
	users cantemoUsers
	// items reads items and existing cuts in Mediabanken.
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

// canUseRoughCut: who may use the Rough Cut Editor, its RPCs and its preview
// and thumbnail routes. The editor reads with the service account, so this
// is full read access to every asset in Mediabanken: hence its own
// permission rather than everyone logged in (plan decision 6, revised).
func canUseRoughCut(email string) bool {
	return email != "" && PermissionsForEmail(email).CanRoughCut()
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

// errInternal is what the browser is told when something failed on the
// server: Vidispine's answers and SQL errors stay in the server log.
var errInternal = errors.New("something went wrong on the server; the details are in its log")

// internalErr logs err and returns CodeInternal without its text.
func internalErr(err error) error {
	log.L.Error().Err(err).Msg("rough cut")
	return connect.NewError(connect.CodeInternal, errInternal)
}

func roughCutErr(err error) error {
	if isNotFound(err) {
		return connect.NewError(connect.CodeNotFound, errRoughCutNotFound)
	}
	return internalErr(err)
}

func (r RoughCutAPI) CreateRoughCut(ctx context.Context, req *connect.Request[apiv1.CreateRoughCutRequest]) (*connect.Response[apiv1.RoughCut], error) {
	email, err := requireRoughCut(req)
	if err != nil {
		return nil, err
	}
	if err := checkVXID("source_vxid", req.Msg.GetSourceVxid()); err != nil {
		return nil, err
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
	// A draft never saved with its panel (new, or continued from a cut) has
	// no rows: just the meeting.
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
	if err := validateDraft(msg); err != nil {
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

// vxidErr says what is wrong with a VXID field named name: nil when it is a
// VXID, or empty and not required.
func vxidErr(name, v string, required bool) error {
	switch {
	case v == "" && required:
		return fmt.Errorf("missing %s", name)
	case v != "" && !vxidPattern.MatchString(v):
		return fmt.Errorf("%s: %q is not a VXID", name, v)
	}
	return nil
}

// checkVXID refuses a missing or malformed VXID with INVALID_ARGUMENT, so
// no draft is stored with a VXID its autosave would then refuse (a meeting
// opened as "vx-123", say), and nothing malformed is sent to Vidispine.
func checkVXID(name, v string) error {
	if err := vxidErr(name, v, true); err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	return nil
}

// validateSources checks the Sources list sent with a draft: at most
// maxRoughCutSources entries, each a VXID (empty entries are dropped later).
func validateSources(sources []*apiv1.RoughCutSource) error {
	if len(sources) > maxRoughCutSources {
		return fmt.Errorf("too many sources (%d, at most %d)", len(sources), maxRoughCutSources)
	}
	for i, s := range sources {
		if err := vxidErr(fmt.Sprintf("source %d", i+1), s.GetVxid(), false); err != nil {
			return err
		}
	}
	return nil
}

// maxRoughCutSegments caps the clips in a draft: a cut has tens of clips in
// practice; the cap keeps a bad client from storing (and every autosave and
// open tab from rewriting and re-reading) hundreds of thousands.
const maxRoughCutSegments = 2000

// validateDraft checks what SaveRoughCut stores: the clips, the intro and
// outro ("" for none) and the Sources list.
func validateDraft(msg *apiv1.SaveRoughCutRequest) error {
	if n := len(msg.GetSegments()); n > maxRoughCutSegments {
		return fmt.Errorf("too many clips (%d, at most %d)", n, maxRoughCutSegments)
	}
	for i, s := range msg.GetSegments() {
		if err := validateSegment(s); err != nil {
			return fmt.Errorf("segment %d: %w", i+1, err)
		}
	}
	if err := vxidErr("intro", msg.GetIntroVxid(), false); err != nil {
		return err
	}
	if err := vxidErr("outro", msg.GetOutroVxid(), false); err != nil {
		return err
	}
	return validateSources(msg.GetSources())
}

func validateSegment(s *apiv1.RoughCutSegment) error {
	if err := vxidErr("VXID", s.GetVXID(), true); err != nil {
		return err
	}
	if !roughCutFrameRates[int64(s.GetTimebase())] {
		return fmt.Errorf("timebase %d: only 25 and 50 fps can be used", s.GetTimebase())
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
	if !req.Msg.GetAsNew() && cut.SavedVxid != "" {
		if err := r.mayOverwrite(ctx, cut, email); err != nil {
			return nil, err
		}
	}

	doc, err := r.sequenceFor(ctx, cut, segs)
	if err != nil {
		return nil, err
	}
	body, err := marshalSequence(doc)
	if err != nil {
		return nil, internalErr(fmt.Errorf("build sequence: %w", err))
	}

	title := cut.Title
	if title == "" {
		title = "Rough cut of " + cut.SourceVxid
	}

	var target string
	// A new item is the draft's own cut (decision 21); saving over the cut
	// it saves to keeps whose that is.
	savedHere := cut.SavedHere
	if req.Msg.GetAsNew() || cut.SavedVxid == "" {
		target, err = r.newItem(ctx, cut, title, email)
		if err != nil {
			return nil, err
		}
		savedHere = 1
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
		SavedHere: savedHere,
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
			return "", internalErr(err)
		}
		// Deleted in Mediabanken meanwhile: create a fresh one.
	}
	target, err := r.createItem(ctx, title, email)
	if err != nil {
		return "", internalErr(err)
	}
	if _, err := r.queries.SetRoughCutPendingVxid(ctx, editorial.SetRoughCutPendingVxidParams{PendingVxid: target, ID: cut.ID}); err != nil {
		return "", roughCutErr(fmt.Errorf("record new item %s: %w", target, err))
	}
	return target, nil
}

// mayOverwrite says whether the caller may save over the cut the draft saves
// to (plan decision 21). A cut made by saving this draft is the draft's:
// whoever works on the draft may save over it (drafts are shared, decision
// 18), also when Cantemo shows the service account as its creator (RunAs
// refused). A cut the draft was continued from was made elsewhere: only its
// creator in Mediabanken (its Cantemo user) and tools admins may save over
// it; everyone else saves it as new, so a cut can't be replaced by someone
// who only found it. PERMISSION_DENIED otherwise; a cut deleted in
// Mediabanken is FAILED_PRECONDITION, as when writing it.
func (r RoughCutAPI) mayOverwrite(ctx context.Context, cut editorial.RoughCut, email string) error {
	if cut.SavedHere != 0 || PermissionsForEmail(email).GetAdmin() {
		return nil
	}
	info, err := r.items.ItemInfo(ctx, cut.SavedVxid)
	if err != nil {
		return mediabankenErr(err, cut.SavedVxid)
	}
	creator := info.User
	if creator != "" && strings.EqualFold(r.cantemoUsername(ctx, email), creator) {
		return nil
	}
	who := "whoever made it"
	if creator != "" {
		who = creator
	}
	return connect.NewError(connect.CodePermissionDenied,
		fmt.Errorf("only %s or a tools admin can save over %s; save it as new", who, cut.SavedVxid))
}

// roughCutCutGone is the reason (a google.protobuf.StringValue error detail)
// on the FAILED_PRECONDITION of a save whose cut was deleted in Mediabanken.
// The same code also says the cut can't be saved as it is (a clip past the
// end of its source, a frame rate, no clips), where Save as new doesn't help
// either, so the editor tells the two apart by this.
const roughCutCutGone = "cut_gone"

func mediabankenErr(err error, vxID string) error {
	if errors.Is(err, errItemNotFound) {
		gone := connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the saved cut %s is no longer in Mediabanken; use Save as new", vxID))
		if d, err := connect.NewErrorDetail(wrapperspb.String(roughCutCutGone)); err == nil {
			gone.AddDetail(d)
		}
		return gone
	}
	return internalErr(err)
}

// createItem creates the sequence item as the person saving, so Cantemo shows
// them as its creator. If they can't be matched to one Cantemo user, or
// Vidispine refuses RunAs, the service account creates it; saved_by in the
// tools database still records who saved.
func (r RoughCutAPI) createItem(ctx context.Context, title, email string) (string, error) {
	runAs := r.cantemoUsername(ctx, email)
	vxID, err := r.writer.CreateSequenceItem(ctx, title, runAs)
	if runAs != "" && errors.Is(err, errRunAsRefused) {
		log.L.Warn().Err(err).Msg("rough cut: RunAs refused; saving as the service account")
		vxID, err = r.writer.CreateSequenceItem(ctx, title, "")
	}
	return vxID, err
}

// cantemoUsername is the caller's Cantemo (= Vidispine) username, for
// creating a cut as them (RunAs) and telling whether they made one; "" when
// they match no one Cantemo user or the lookup fails (logged): the cut is
// then created by the service account, and only tools admins save over a cut
// made elsewhere.
func (r RoughCutAPI) cantemoUsername(ctx context.Context, email string) string {
	if r.users == nil {
		return ""
	}
	username, ok, err := r.users.UsernameByEmail(ctx, email)
	if err != nil {
		log.L.Warn().Err(err).Msg("rough cut: Cantemo user lookup failed")
		return ""
	}
	if !ok {
		return ""
	}
	return username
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

// errReadSource: reading a source's shapes failed (Vidispine), as opposed to
// a source that can't be cut.
var errReadSource = errors.New("can't read the video")

// readSource reads a source's frame rate, length and audio channels and
// checks that v1 can cut it (plan §8, Known limits). Errors: errReadSource,
// errNoVideo, or frameRateError, which comes with the info when the rate is
// a whole number of frames per second.
func (r RoughCutAPI) readSource(vxID string) (sourceInfo, error) {
	shapes, err := r.shapes.GetShapes(vxID)
	if err != nil {
		return sourceInfo{}, fmt.Errorf("read %s: %w: %w", vxID, errReadSource, err)
	}
	i, err := sourceInfoFromShapes(vxID, shapes)
	if err != nil {
		return sourceInfo{}, err
	}
	if !roughCutFrameRates[i.FPS] {
		return i, frameRateError{vxid: vxID, num: int(i.FPS), den: 1}
	}
	return i, nil
}

// sourceLookup returns a reader of source info for one request: it caches
// per item, and its errors are connect errors (a source that can't be cut
// is FAILED_PRECONDITION).
func (r RoughCutAPI) sourceLookup() func(vxID string) (sourceInfo, error) {
	infos := map[string]sourceInfo{}
	return func(vxID string) (sourceInfo, error) {
		if i, ok := infos[vxID]; ok {
			return i, nil
		}
		i, err := r.readSource(vxID)
		if errors.Is(err, errReadSource) {
			return sourceInfo{}, internalErr(err)
		}
		if err != nil {
			return sourceInfo{}, connect.NewError(connect.CodeFailedPrecondition, err)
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
