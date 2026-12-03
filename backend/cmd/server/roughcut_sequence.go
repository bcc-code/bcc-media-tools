package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/bcc-code/bcc-media-flows/services/vidispine/vsapi"
)

// The Rough Cut Editor saves a cut as a Vidispine SequenceDocument, written
// the way Cantemo's own rough cut editor writes one (see
// docs/rough-cut-editor-plan.md §9 and testdata/roughcut/):
//
//   - one video track, plus one audio track per source audio channel;
//   - clips placed back to back;
//   - every timepoint in ONE timebase (roughCutTimebase). Cantemo reads all
//     source positions in the cut's timebase and ignores a segment's own one,
//     so per-clip timebases would show the wrong part of the source.
//
// Everything here is pure; the Vidispine calls live in roughcut_vidispine.go.

// roughCutTimebase is the timebase (samples per second) of every timepoint in
// a saved cut. 1/50 holds 25 and 50 fps frames exactly.
const roughCutTimebase = 50

// roughCutFrameRates are the source frame rates v1 can save: both convert
// exactly to roughCutTimebase. 29.97 does not (plan §8, Known limits).
var roughCutFrameRates = map[int64]bool{25: true, 50: true}

// seqClip is one clip of a cut: a part of a source item.
type seqClip struct {
	VXID string
	// In and Out are positions in the source, in samples at Timebase samples
	// per second.
	In, Out  int64
	Timebase int64
	// Channels is the source's number of audio channels; the clip is written
	// to that many audio tracks.
	Channels int
}

type seqTimeBase struct {
	Numerator   int64 `xml:"numerator"`
	Denominator int64 `xml:"denominator"`
}

type seqTimePoint struct {
	Samples  int64       `xml:"samples"`
	TimeBase seqTimeBase `xml:"timeBase"`
}

type seqSegment struct {
	Item        string       `xml:"item"`
	SourceTrack int          `xml:"sourceTrack"`
	In          seqTimePoint `xml:"in"`
	Out         seqTimePoint `xml:"out"`
	SourceIn    seqTimePoint `xml:"sourceIn"`
	SourceOut   seqTimePoint `xml:"sourceOut"`
}

// seqTrack writes <audio> before the segments, as Vidispine does.
type seqTrack struct {
	Audio    bool         `xml:"audio,omitempty"`
	Segments []seqSegment `xml:"segment"`
}

// sequenceDocument is our own copy of the SequenceDocument: vsapi's has no
// namespace and puts <audio> after the segments.
type sequenceDocument struct {
	XMLName xml.Name   `xml:"http://xml.vidispine.com/schema/vidispine SequenceDocument"`
	ID      string     `xml:"id,omitempty"`
	Tracks  []seqTrack `xml:"track"`
}

func cutPoint(samples int64) seqTimePoint {
	return seqTimePoint{Samples: samples, TimeBase: seqTimeBase{Numerator: 1, Denominator: roughCutTimebase}}
}

// toCutSamples converts samples at timebase samples per second to the cut's
// timebase, refusing values that are not whole samples there.
func toCutSamples(samples, timebase int64) (int64, error) {
	if timebase <= 0 {
		return 0, fmt.Errorf("invalid timebase %d", timebase)
	}
	if (samples*roughCutTimebase)%timebase != 0 {
		return 0, fmt.Errorf("%d@%d is not a whole 1/%d sample", samples, timebase, roughCutTimebase)
	}
	return samples * roughCutTimebase / timebase, nil
}

// buildSequence lays the clips out back to back in one video track and one
// audio track per channel, up to the largest channel count. A clip with fewer
// channels is left out of the higher audio tracks; Vidispine accepts the gaps.
func buildSequence(clips []seqClip) (*sequenceDocument, error) {
	if len(clips) == 0 {
		return nil, fmt.Errorf("the cut has no clips")
	}

	type placed struct {
		clip                   seqClip
		in, out, srcIn, srcOut int64
	}
	var all []placed
	var pos int64
	audioTracks := 0
	for i, c := range clips {
		if c.VXID == "" {
			return nil, fmt.Errorf("clip %d: no item", i+1)
		}
		if c.In < 0 || c.Out <= c.In {
			return nil, fmt.Errorf("clip %d (%s): out must be after in", i+1, c.VXID)
		}
		srcIn, err := toCutSamples(c.In, c.Timebase)
		if err != nil {
			return nil, fmt.Errorf("clip %d (%s): %w", i+1, c.VXID, err)
		}
		srcOut, err := toCutSamples(c.Out, c.Timebase)
		if err != nil {
			return nil, fmt.Errorf("clip %d (%s): %w", i+1, c.VXID, err)
		}
		length := srcOut - srcIn
		all = append(all, placed{clip: c, in: pos, out: pos + length, srcIn: srcIn, srcOut: srcOut})
		pos += length
		audioTracks = max(audioTracks, c.Channels)
	}

	segment := func(p placed, sourceTrack int) seqSegment {
		return seqSegment{
			Item:        p.clip.VXID,
			SourceTrack: sourceTrack,
			In:          cutPoint(p.in),
			Out:         cutPoint(p.out),
			SourceIn:    cutPoint(p.srcIn),
			SourceOut:   cutPoint(p.srcOut),
		}
	}

	doc := &sequenceDocument{}
	video := seqTrack{}
	for _, p := range all {
		video.Segments = append(video.Segments, segment(p, 1))
	}
	doc.Tracks = append(doc.Tracks, video)
	for ch := 1; ch <= audioTracks; ch++ {
		track := seqTrack{Audio: true}
		for _, p := range all {
			if ch <= p.clip.Channels {
				track.Segments = append(track.Segments, segment(p, ch))
			}
		}
		doc.Tracks = append(doc.Tracks, track)
	}
	return doc, nil
}

func marshalSequence(doc *sequenceDocument) ([]byte, error) {
	b, err := xml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), b...), nil
}

// sourceInfo is what saving needs to know about a source item.
type sourceInfo struct {
	// FPS is the video frame rate, a whole number of frames per second.
	FPS int64
	// Duration is the length of the video in frames at FPS.
	Duration int64
	// Channels is the total number of audio channels over all audio streams
	// (16 mono streams = 16; 4 stereo streams = 8).
	Channels int
}

// sourceInfoFromShapes reads frame rate, duration and audio channels from the
// item's original shape, the one the export pipeline renders from.
// errNoVideo: the item has no original video to cut (an image, an audio
// file, a placeholder still waiting for its file, …).
var errNoVideo = errors.New("no video")

// frameRateError: the video's frame rate can't be used: unknown, not a whole
// number of frames per second (e.g. 29.97 = 30000/1001), or not 25 or 50
// (roughCutFrameRates). Its message is the one the editor shows for all of
// them.
type frameRateError struct {
	vxid     string
	num, den int
}

func (e frameRateError) Error() string {
	if e.num <= 0 || e.den <= 0 {
		return fmt.Sprintf("%s: the frame rate is unknown; only 25 and 50 fps videos can be used", e.vxid)
	}
	fps := strconv.FormatFloat(float64(e.num)/float64(e.den), 'f', 2, 64)
	fps = strings.TrimSuffix(strings.TrimRight(fps, "0"), ".")
	return fmt.Sprintf("%s is %s fps; only 25 and 50 fps videos can be used", e.vxid, fps)
}

// rounded is the nearest whole frame rate, for messages; 0 when unknown.
func (e frameRateError) rounded() int64 {
	if e.num <= 0 || e.den <= 0 {
		return 0
	}
	return int64(math.Round(float64(e.num) / float64(e.den)))
}

func sourceInfoFromShapes(vxid string, shapes *vsapi.ShapeResult) (sourceInfo, error) {
	if shapes == nil {
		return sourceInfo{}, fmt.Errorf("%s: %w (no shapes)", vxid, errNoVideo)
	}
	shape := shapes.GetShape(vsapi.ShapeTagOriginal)
	if shape == nil {
		return sourceInfo{}, fmt.Errorf("%s: %w (no original shape)", vxid, errNoVideo)
	}
	if len(shape.VideoComponent) == 0 {
		return sourceInfo{}, fmt.Errorf("%s: %w", vxid, errNoVideo)
	}
	v := shape.VideoComponent[0]

	// realBaseFrameRate is frames per second (25/1); timeBase is the length
	// of one frame (1/25). Either gives the frame rate.
	num, den := v.RealBaseFrameRate.Numerator, v.RealBaseFrameRate.Denominator
	if num == 0 || den == 0 {
		num, den = v.TimeBase.Denominator, v.TimeBase.Numerator
	}
	if num == 0 || den == 0 || num%den != 0 {
		return sourceInfo{}, frameRateError{vxid: vxid, num: num, den: den}
	}
	info := sourceInfo{FPS: int64(num / den)}

	// duration is samples at its own timeBase (seconds = samples * n / d).
	d := v.Duration
	if d.TimeBase.Denominator > 0 {
		info.Duration = int64(d.Samples) * int64(d.TimeBase.Numerator) * info.FPS / int64(d.TimeBase.Denominator)
	}

	for _, a := range shape.AudioComponent {
		info.Channels += a.ChannelCount
	}
	return info, nil
}

// clipsFromSequence reads a saved cut back into clips, for continuing it in
// the editor (plan decision 17). Only the video track is read: the audio
// tracks repeat its clips per channel and are rebuilt on save. Clips are put
// in timeline order (by their position in the cut); gaps between clips are
// closed, as the editor's cut has none. Each clip comes back in its source's
// frame rate (source gives it), so cut points stay on frames, and must end
// within its source, so the draft can be saved again. Intro and outro come
// back as ordinary clips: a sequence doesn't say which clip was the intro.
func clipsFromSequence(doc *sequenceDocument, source func(vxID string) (sourceInfo, error)) ([]seqClip, error) {
	if doc == nil {
		return nil, nil
	}
	var video *seqTrack
	for i := range doc.Tracks {
		if !doc.Tracks[i].Audio {
			video = &doc.Tracks[i]
			break
		}
	}
	if video == nil {
		return nil, nil
	}
	segs := append([]seqSegment(nil), video.Segments...)
	sort.SliceStable(segs, func(i, j int) bool { return timeBefore(segs[i].In, segs[j].In) })

	clips := make([]seqClip, 0, len(segs))
	for i, s := range segs {
		if s.Item == "" {
			return nil, fmt.Errorf("clip %d: no item", i+1)
		}
		src, err := source(s.Item)
		if err != nil {
			return nil, fmt.Errorf("clip %d: %w", i+1, err)
		}
		in, err := toSourceFrames(s.SourceIn, src.FPS)
		if err != nil {
			return nil, fmt.Errorf("clip %d (%s) start: %w", i+1, s.Item, err)
		}
		out, err := toSourceFrames(s.SourceOut, src.FPS)
		if err != nil {
			return nil, fmt.Errorf("clip %d (%s) end: %w", i+1, s.Item, err)
		}
		if in < 0 || out <= in {
			return nil, fmt.Errorf("clip %d (%s): out must be after in", i+1, s.Item)
		}
		if src.Duration > 0 && out > src.Duration {
			return nil, fmt.Errorf("clip %d ends after the end of %s (frame %d of %d)", i+1, s.Item, out, src.Duration)
		}
		clips = append(clips, seqClip{VXID: s.Item, In: in, Out: out, Timebase: src.FPS})
	}
	return clips, nil
}

// timeBefore reports whether a is earlier than b; the two may have different
// timebases (seconds = samples * numerator / denominator).
func timeBefore(a, b seqTimePoint) bool {
	an, ad := a.TimeBase.Numerator, a.TimeBase.Denominator
	bn, bd := b.TimeBase.Numerator, b.TimeBase.Denominator
	if an <= 0 || ad <= 0 || bn <= 0 || bd <= 0 {
		return false
	}
	return a.Samples*an*bd < b.Samples*bn*ad
}

// toSourceFrames converts a timepoint to frames at fps, refusing points that
// are not on a frame.
func toSourceFrames(tp seqTimePoint, fps int64) (int64, error) {
	num, den := tp.TimeBase.Numerator, tp.TimeBase.Denominator
	if num <= 0 || den <= 0 || fps <= 0 {
		return 0, fmt.Errorf("invalid timebase %d/%d", num, den)
	}
	x := tp.Samples * num * fps
	if x%den != 0 {
		return 0, fmt.Errorf("%d@%d/%d is not on a frame at %d fps", tp.Samples, num, den, fps)
	}
	return x / den, nil
}

// mostUsedSource returns the item with the most time in the clips (the
// first of equals): for a cut opened by itself, that is the meeting.
func mostUsedSource(clips []seqClip) string {
	best, bestSecs := "", 0.0
	secs := map[string]float64{}
	for _, c := range clips {
		if c.Timebase > 0 {
			secs[c.VXID] += float64(c.Out-c.In) / float64(c.Timebase)
		}
	}
	for _, c := range clips {
		if s := secs[c.VXID]; s > bestSecs {
			best, bestSecs = c.VXID, s
		}
	}
	return best
}

// startFrames converts Vidispine's startTimeCode ("900000@50", "@PAL",
// "@NTSC") to frames at fps; 0 when it is missing or not understood.
func startFrames(tc string, fps int64) int64 {
	samples, num, den, ok := parseTimepoint(tc)
	if !ok || fps <= 0 {
		return 0
	}
	return samples * num * fps / den
}

// framesBetween is the time from Vidispine time position from to to (as
// startFrames takes, or "123456789@1000000"), in frames at fps rounded to
// the nearest frame (negative when to is earlier). Measured between the two
// points, not frame by frame, so a start timecode between frames doesn't move
// what follows it by a frame. A from that isn't understood counts as 0; ok is
// false when to isn't understood.
func framesBetween(from, to string, fps int64) (int64, bool) {
	t, ok := timepointSeconds(to)
	if !ok || fps <= 0 {
		return 0, false
	}
	if f, ok := timepointSeconds(from); ok {
		t.Sub(t, f)
	}
	x := t.Mul(t, new(big.Rat).SetInt64(fps))
	// Round half up: floor(x + 1/2).
	x.Add(x, big.NewRat(1, 2))
	q := new(big.Int).Div(x.Num(), x.Denom()) // floors for a positive denominator
	return q.Int64(), true
}

// timepointSeconds is a Vidispine time position in exact seconds.
func timepointSeconds(tc string) (*big.Rat, bool) {
	samples, num, den, ok := parseTimepoint(tc)
	if !ok {
		return nil, false
	}
	return new(big.Rat).SetFrac(big.NewInt(samples*num), big.NewInt(den)), true
}

// parseTimepoint splits a Vidispine time position into samples of num/den
// seconds each.
func parseTimepoint(tc string) (samples, num, den int64, ok bool) {
	samplesStr, base, found := strings.Cut(strings.TrimSpace(tc), "@")
	if !found {
		return 0, 0, 0, false
	}
	samples, err := strconv.ParseInt(samplesStr, 10, 64)
	if err != nil || samples < 0 {
		return 0, 0, 0, false
	}
	switch base {
	case "PAL":
		num, den = 1, 25
	case "NTSC":
		num, den = 1001, 30000
	default:
		d, err := strconv.ParseInt(base, 10, 64)
		if err != nil || d <= 0 {
			return 0, 0, 0, false
		}
		num, den = 1, d
	}
	return samples, num, den, true
}
