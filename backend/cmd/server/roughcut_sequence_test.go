package main

import (
	"encoding/xml"
	"os"
	"testing"

	"github.com/bcc-code/bcc-media-flows/services/vidispine/vsapi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The old Cantemo editor's cut VX-519568: one 50 fps clip with 8 channels.
// Building the same clip must give the same document (apart from its id).
func TestBuildSequenceMatchesOldEditor(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/roughcut/sequence-VX-519568.xml")
	require.NoError(t, err)
	var want sequenceDocument
	require.NoError(t, xml.Unmarshal(raw, &want))
	want.ID = ""

	got, err := buildSequence([]seqClip{{VXID: "VX-516952", In: 0, Out: 31906, Timebase: 50, Channels: 8}})
	require.NoError(t, err)
	assert.Equal(t, want.Tracks, got.Tracks)

	// And it survives a round trip through our own XML.
	b, err := marshalSequence(got)
	require.NoError(t, err)
	assert.Contains(t, string(b), `<SequenceDocument xmlns="http://xml.vidispine.com/schema/vidispine">`)
	assert.Contains(t, string(b), `<track><audio>true</audio><segment>`)
	var back sequenceDocument
	require.NoError(t, xml.Unmarshal(b, &back))
	assert.Equal(t, got.Tracks, back.Tracks)
}

// A 50 fps intro and a 25 fps meeting clip: everything is written at 1/50
// (the sandbox cut VX-519696), and the 8-channel intro is left out of audio
// tracks 9-16.
func TestBuildSequenceMixedRatesAndChannels(t *testing.T) {
	doc, err := buildSequence([]seqClip{
		{VXID: "VX-INTRO", In: 0, Out: 500, Timebase: 50, Channels: 8},
		{VXID: "VX-MEET", In: 7500, Out: 9000, Timebase: 25, Channels: 16},
	})
	require.NoError(t, err)
	require.Len(t, doc.Tracks, 17)

	video := doc.Tracks[0]
	assert.False(t, video.Audio)
	require.Len(t, video.Segments, 2)
	meet := video.Segments[1]
	assert.Equal(t, cutPoint(500), meet.In)
	assert.Equal(t, cutPoint(3500), meet.Out)
	assert.Equal(t, cutPoint(15000), meet.SourceIn)
	assert.Equal(t, cutPoint(18000), meet.SourceOut)

	for ch := 1; ch <= 16; ch++ {
		track := doc.Tracks[ch]
		assert.True(t, track.Audio)
		if ch <= 8 {
			require.Len(t, track.Segments, 2, "track %d", ch)
		} else {
			require.Len(t, track.Segments, 1, "track %d", ch)
			assert.Equal(t, "VX-MEET", track.Segments[0].Item)
			// The meeting clip keeps its place in the cut.
			assert.Equal(t, cutPoint(500), track.Segments[0].In)
		}
		for _, s := range track.Segments {
			assert.Equal(t, ch, s.SourceTrack)
		}
	}
}

func TestBuildSequenceRejects(t *testing.T) {
	cases := map[string][]seqClip{
		"no clips":       nil,
		"no item":        {{In: 0, Out: 10, Timebase: 25}},
		"out before in":  {{VXID: "VX-1", In: 10, Out: 10, Timebase: 25}},
		"not whole 1/50": {{VXID: "VX-1", In: 0, Out: 1001, Timebase: 30000}},
		"no timebase":    {{VXID: "VX-1", In: 0, Out: 10}},
	}
	for name, clips := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := buildSequence(clips)
			assert.Error(t, err)
		})
	}
}

func TestSourceInfoFromShapes(t *testing.T) {
	shapes := &vsapi.ShapeResult{Shape: []vsapi.Shape{
		{Tag: []string{"lowres"}},
		{
			Tag: []string{"original"},
			VideoComponent: []vsapi.VideoComponent{{
				RealBaseFrameRate: vsapi.Fraction{Numerator: 25, Denominator: 1},
				TimeBase:          vsapi.Fraction{Numerator: 1, Denominator: 25},
				Duration:          vsapi.Timestamp{Samples: 169256, TimeBase: vsapi.Fraction{Numerator: 1, Denominator: 25}},
			}},
			AudioComponent: []vsapi.AudioComponent{{ChannelCount: 2}, {ChannelCount: 2}, {ChannelCount: 1}},
		},
	}}
	info, err := sourceInfoFromShapes("VX-1", shapes)
	require.NoError(t, err)
	assert.Equal(t, sourceInfo{FPS: 25, Duration: 169256, Channels: 5}, info)

	// Without realBaseFrameRate the frame length is used; duration in
	// another timebase is converted to frames.
	shapes.Shape[1].VideoComponent[0].RealBaseFrameRate = vsapi.Fraction{}
	shapes.Shape[1].VideoComponent[0].TimeBase = vsapi.Fraction{Numerator: 1, Denominator: 50}
	shapes.Shape[1].VideoComponent[0].Duration = vsapi.Timestamp{Samples: 90000, TimeBase: vsapi.Fraction{Numerator: 1, Denominator: 90000}}
	info, err = sourceInfoFromShapes("VX-1", shapes)
	require.NoError(t, err)
	assert.Equal(t, int64(50), info.FPS)
	assert.Equal(t, int64(50), info.Duration)

	// 29.97 is not a whole frame rate.
	shapes.Shape[1].VideoComponent[0].RealBaseFrameRate = vsapi.Fraction{Numerator: 30000, Denominator: 1001}
	_, err = sourceInfoFromShapes("VX-1", shapes)
	assert.Error(t, err)

	_, err = sourceInfoFromShapes("VX-1", &vsapi.ShapeResult{})
	assert.Error(t, err)
}
