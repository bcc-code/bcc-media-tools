package main

import (
	"encoding/xml"
	"fmt"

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
func sourceInfoFromShapes(vxid string, shapes *vsapi.ShapeResult) (sourceInfo, error) {
	if shapes == nil {
		return sourceInfo{}, fmt.Errorf("%s: no shapes", vxid)
	}
	shape := shapes.GetShape(vsapi.ShapeTagOriginal)
	if shape == nil {
		return sourceInfo{}, fmt.Errorf("%s: no original shape", vxid)
	}
	if len(shape.VideoComponent) == 0 {
		return sourceInfo{}, fmt.Errorf("%s: no video", vxid)
	}
	v := shape.VideoComponent[0]

	// realBaseFrameRate is frames per second (25/1); timeBase is the length
	// of one frame (1/25). Either gives the frame rate.
	num, den := v.RealBaseFrameRate.Numerator, v.RealBaseFrameRate.Denominator
	if num == 0 || den == 0 {
		num, den = v.TimeBase.Denominator, v.TimeBase.Numerator
	}
	if num == 0 || den == 0 || num%den != 0 {
		return sourceInfo{}, fmt.Errorf("%s: unsupported frame rate %d/%d", vxid, num, den)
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
