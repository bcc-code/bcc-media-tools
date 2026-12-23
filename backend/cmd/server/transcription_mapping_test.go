package main

import (
	"encoding/json"
	"testing"

	"github.com/bcc-code/bcc-media-flows/services/transcribe"
	"github.com/stretchr/testify/require"
)

// Opening a transcription in the editor and saving it must not change it. Transcripts
// from the transcriber have no confidence, and must not come back with a confidence of 0.
func TestTranscriptionSurvivesTheEditor(t *testing.T) {
	doc := `{"text":"Hei","segments":[
		{"id":0,"seek":1,"start":0.5,"end":2,"text":"Hei","tokens":[1,2],"temperature":0.1,"avg_logprob":-0.2,"compression_ratio":1.1,"no_speech_prob":0.3,"confidence":0.9,
		 "words":[{"text":"Hei","start":0.5,"end":2,"confidence":0.8}]},
		{"id":1,"seek":0,"start":2,"end":3,"text":"du","tokens":[],"temperature":0,"avg_logprob":0,"compression_ratio":0,"no_speech_prob":0,
		 "words":[{"text":"du","start":2,"end":3}]}]}`
	var in transcribe.Transcription
	require.NoError(t, json.Unmarshal([]byte(doc), &in))

	out, err := json.Marshal(mapApiTranscriptionToModel(mapTranscriptionToAPI(&in)))
	require.NoError(t, err)
	require.JSONEq(t, doc, string(out))
}
