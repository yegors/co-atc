package atcchat

// RealtimeSessionParams holds the settings shared by session creation and session.update.
type RealtimeSessionParams struct {
	Model             string // omitted when empty (the model cannot be changed by session.update)
	Instructions      string
	Voice             string
	InputAudioFormat  string
	OutputAudioFormat string
	MaxOutputTokens   int
	TurnDetectionType string
	VADThreshold      float64
	SilenceDurationMs int
}

// realtimeAudioFormat maps the configured format name to the OpenAI Realtime API format object.
func realtimeAudioFormat(name string) map[string]interface{} {
	switch name {
	case "g711_ulaw":
		return map[string]interface{}{"type": "audio/pcmu"}
	case "g711_alaw":
		return map[string]interface{}{"type": "audio/pcma"}
	default: // pcm16; the API only supports 24 kHz for PCM
		return map[string]interface{}{"type": "audio/pcm", "rate": 24000}
	}
}

// BuildRealtimeSession builds a session object for the OpenAI Realtime API.
func BuildRealtimeSession(p RealtimeSessionParams) map[string]interface{} {
	input := map[string]interface{}{
		"format":        realtimeAudioFormat(p.InputAudioFormat),
		"transcription": map[string]interface{}{"model": "whisper-1"},
		// An explicit null disables turn detection (push-to-talk).
		"turn_detection": nil,
	}

	if p.TurnDetectionType != "" && p.TurnDetectionType != "none" {
		turnDetection := map[string]interface{}{
			"type":               p.TurnDetectionType,
			"create_response":    true,
			"interrupt_response": true,
		}
		// These settings only exist for server_vad.
		if p.TurnDetectionType == "server_vad" {
			turnDetection["prefix_padding_ms"] = 300
			if p.VADThreshold > 0 {
				turnDetection["threshold"] = p.VADThreshold
			}
			if p.SilenceDurationMs > 0 {
				turnDetection["silence_duration_ms"] = p.SilenceDurationMs
			}
		}
		input["turn_detection"] = turnDetection
	}

	output := map[string]interface{}{"format": realtimeAudioFormat(p.OutputAudioFormat)}
	if p.Voice != "" {
		output["voice"] = p.Voice
	}

	session := map[string]interface{}{
		"type":              "realtime",
		"instructions":      p.Instructions,
		"output_modalities": []string{"audio"},
		"audio":             map[string]interface{}{"input": input, "output": output},
	}
	if p.Model != "" {
		session["model"] = p.Model
	}
	if p.MaxOutputTokens > 0 {
		session["max_output_tokens"] = p.MaxOutputTokens
	}
	return session
}
