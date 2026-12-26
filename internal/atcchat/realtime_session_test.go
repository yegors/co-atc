package atcchat

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildRealtimeSessionPushToTalk(t *testing.T) {
	data, err := json.Marshal(BuildRealtimeSession(RealtimeSessionParams{
		Model: "gpt-realtime", Instructions: "hi", Voice: "ash",
		InputAudioFormat: "pcm16", OutputAudioFormat: "pcm16",
		MaxOutputTokens: 4096, TurnDetectionType: "none",
	}))
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, want := range []string{
		`"type":"realtime"`, `"turn_detection":null`, `"output_modalities":["audio"]`,
		`"voice":"ash"`, `"max_output_tokens":4096`, `"model":"gpt-realtime"`,
		`{"rate":24000,"type":"audio/pcm"}`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("session %s is missing %s", got, want)
		}
	}
	for _, old := range []string{"temperature", "input_audio_format", `"modalities"`} {
		if strings.Contains(got, old) {
			t.Errorf("session %s contains retired field %s", got, old)
		}
	}
}

func TestBuildRealtimeSessionServerVADWithoutModel(t *testing.T) {
	s := BuildRealtimeSession(RealtimeSessionParams{TurnDetectionType: "server_vad", VADThreshold: 0.3, SilenceDurationMs: 200})
	if _, ok := s["model"]; ok {
		t.Error("model should be omitted when empty")
	}
	td, ok := s["audio"].(map[string]interface{})["input"].(map[string]interface{})["turn_detection"].(map[string]interface{})
	if !ok || td["threshold"] != 0.3 || td["silence_duration_ms"] != 200 {
		t.Errorf("unexpected turn_detection: %v", td)
	}
}
