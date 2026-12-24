package custombody

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/msgfy/linktor/internal/media"
	"github.com/stretchr/testify/require"
)

const validateMediaPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

const validateWAV = "RIFF\x24\x00\x00\x00WAVEfmt data"

func TestValidateResponsesAndMedia_MediaOnlyRecognizable(t *testing.T) {
	resp := &ResponsesResponse{
		Status: "completed",
		Output: []ResponsesOutputItem{{Type: "image_generation_call", Status: "completed", Result: strPtr(validateMediaPNG)}},
	}
	files, discarded, err := ValidateResponsesAndMedia(resp, "")
	require.NoError(t, err)
	require.Empty(t, discarded)
	require.Len(t, files, 1)
	require.Equal(t, "image", files[0].Kind)
	require.Equal(t, "image/png", files[0].MIME)
	require.NotEmpty(t, files[0].Data)
}

func TestValidateResponsesAndMedia_UndetectableRejected(t *testing.T) {
	zeros := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	sole := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "image_generation_call", Status: "completed", Result: strPtr(zeros)}}}
	_, discarded, err := ValidateResponsesAndMedia(sole, "")
	require.ErrorIs(t, err, ErrInvalidResponse)
	require.Len(t, discarded, 1)
	require.Equal(t, "undetectable_mime", discarded[0].Reason)

	withText := &ResponsesResponse{Output: []ResponsesOutputItem{
		{Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: strPtr("ok")}}},
		{Type: "image_generation_call", Status: "completed", Result: strPtr(zeros)},
	}}
	files, discarded, err := ValidateResponsesAndMedia(withText, "")
	require.NoError(t, err)
	require.Empty(t, files)
	require.Len(t, discarded, 1)
	require.Equal(t, "undetectable_mime", discarded[0].Reason)
}

func TestValidateResponsesAndMedia_ContentPartsAndAlternatives(t *testing.T) {
	for _, part := range []ResponsesContentItem{
		{Type: "output_image", ImageURL: URLValue("https://cdn.example/a.png")},
		{Type: "input_image", ImageURL: URLValue("https://cdn.example/a.png")},
		{Type: "output_file", FileURL: URLValue("https://cdn.example/a.pdf")},
		{Type: "output_audio", AudioURL: URLValue("data:audio/wav;base64,UklGRiQAAABXQVZFZm10IGRhdGE=")},
		{Type: "input_file", FileData: "data:application/pdf;base64,JVBERi0xLjQ="},
		{Type: "output_image", ImageURL: URLValue("data:image/png;base64," + validateMediaPNG)},
		{Type: "video_url", VideoURL: URLValue("https://cdn.example/v.mp4")},
	} {
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{part}}}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.NoError(t, err, "part %+v", part)
		require.Empty(t, discarded, "part %+v", part)
		require.Len(t, files, 1)
	}

	alt := ResponsesContentItem{Type: "output_image", ImageURL: URLValue("ftp://bad/x.png"), URL: URLValue("https://cdn.example/ok.png")}
	resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{alt}}}}
	files, _, err := ValidateResponsesAndMedia(resp, "")
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Equal(t, "https://cdn.example/ok.png", files[0].URL)

	vid := ResponsesContentItem{Type: "video_url", VideoURL: URLValue("https://cdn.example/v.mp4")}
	resp = &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{vid}}}}
	files, _, err = ValidateResponsesAndMedia(resp, "")
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Equal(t, "https://cdn.example/v.mp4", files[0].URL)
}

func TestValidateResponsesAndMedia_KeepsFailuresAndCredentialLeak(t *testing.T) {
	mediaItem := ResponsesOutputItem{Type: "image_generation_call", Status: "completed", Result: strPtr(validateMediaPNG)}
	_, _, err := ValidateResponsesAndMedia(&ResponsesResponse{Status: "failed", Output: []ResponsesOutputItem{mediaItem}}, "")
	require.ErrorIs(t, err, ErrResponseFailed)
	errRaw := json.RawMessage(`{"message":"x"}`)
	_, _, err = ValidateResponsesAndMedia(&ResponsesResponse{Error: &errRaw, Output: []ResponsesOutputItem{mediaItem}}, "")
	require.ErrorIs(t, err, ErrResponseFailed)

	nullText := &ResponsesResponse{Output: []ResponsesOutputItem{mediaItem, {Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: nil}}}}}
	_, _, err = ValidateResponsesAndMedia(nullText, "")
	require.ErrorIs(t, err, ErrInvalidResponse)

	leak := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: strPtr("sk-secret")}}}}}
	_, _, err = ValidateResponsesAndMedia(leak, "sk-secret")
	require.ErrorIs(t, err, ErrCredentialLeak)

	incomplete := &ResponsesResponse{Status: "incomplete", Output: []ResponsesOutputItem{mediaItem}}
	_, _, err = ValidateResponsesAndMedia(incomplete, "")
	require.NoError(t, err)
}

func TestValidateResponsesAndMedia_OutputTextMediaFieldIgnored(t *testing.T) {
	raw := `{"status":"completed","output":[{"type":"message","content":[
		{"type":"output_text","text":"ok","data":123,"filename":123,"mime_type":123,"image_url":123},
		{"type":"output_image","image_url":"https://cdn.example/ok.png"}
	]}]}`
	var resp ResponsesResponse
	require.NoError(t, json.Unmarshal([]byte(raw), &resp))
	files, discarded, err := ValidateResponsesAndMedia(&resp, "")
	require.NoError(t, err)
	require.Equal(t, "ok", resp.Text())
	require.Len(t, files, 1)
	require.Equal(t, "image", files[0].Kind)
	require.Empty(t, discarded)
}

func TestValidateResponsesAndMedia_URLMIMEMetadata(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mimeType string
		wantMIME string
	}{
		{"concrete_normalized", " Image/PNG ", "image/png"},
		{"empty", "", ""},
		{"octet_stream", "application/octet-stream", ""},
		{"blank", "   ", ""},
		{"bare_token", "garbage", ""},
		{"missing_subtype", "image/", ""},
		{"invalid_subtype", "image/p ng", ""},
		{"wildcard", "image/*", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{
				{Type: "output_image", ImageURL: URLValue("https://cdn.example/a.png"), MimeType: tc.mimeType, Format: json.RawMessage(`{"type":"image/png"}`)},
			}}}}
			files, discarded, err := ValidateResponsesAndMedia(resp, "")
			require.NoError(t, err)
			require.Empty(t, discarded)
			require.Len(t, files, 1)
			require.Equal(t, tc.wantMIME, files[0].MIME)
			require.Equal(t, "image/png", files[0].Format)
		})
	}
}

func TestValidateResponsesAndMedia_IgnoresNonCompletedImageGeneration(t *testing.T) {
	t.Run("failed_and_in_progress_only_are_ignored", func(t *testing.T) {
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{
			{Type: "image_generation_call", Status: "failed", Result: strPtr(validateMediaPNG)},
			{Type: "image_generation_call", Status: "in_progress"},
		}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.ErrorIs(t, err, ErrInvalidResponse)
		require.Empty(t, files)
		require.Empty(t, discarded)
	})

	t.Run("ignored_states_with_text_emit_no_issue", func(t *testing.T) {
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{
			{Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: strPtr("ok")}}},
			{Type: "image_generation_call", Status: "failed", Result: strPtr(validateMediaPNG)},
			{Type: "image_generation_call", Status: "in_progress"},
		}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.NoError(t, err)
		require.Empty(t, files)
		require.Empty(t, discarded)
	})

	t.Run("malformed_states_emit_invalid_media_without_consuming_ignored_indices", func(t *testing.T) {
		zeros := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{
			{Type: "image_generation_call", Status: "failed", Result: strPtr(validateMediaPNG)},
			{Type: "image_generation_call", Status: "in_progress"},
			{Type: "image_generation_call", Status: "completed", Result: strPtr("!!not-base64!!")},
			{Type: "image_generation_call"},
			{Type: "image_generation_call", Status: "completed", Result: strPtr(zeros)},
		}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.ErrorIs(t, err, ErrInvalidResponse)
		require.Empty(t, files)
		require.Equal(t, []MediaDiscard{
			{Index: 1, Reason: "invalid_media"},
			{Index: 2, Reason: "invalid_media"},
			{Index: 3, Reason: "undetectable_mime"},
		}, discarded)
	})

	t.Run("malformed_status_via_json_decode_is_invalid_media_and_keeps_valid_siblings", func(t *testing.T) {
		raw := `{"status":"completed","output":[
			{"type":"message","content":[{"type":"output_text","text":"ok"}]},
			{"type":"image_generation_call","status":123,"result":"` + validateMediaPNG + `","content":[{"type":"output_text","text":123}]},
			{"type":"image_generation_call","status":"failed","result":"` + validateMediaPNG + `"},
			{"type":"image_generation_call","status":"completed","result":"` + validateMediaPNG + `"}
		]}`
		var resp ResponsesResponse
		require.NoError(t, json.Unmarshal([]byte(raw), &resp))
		require.Equal(t, "ok", resp.Text())
		require.Equal(t, ResponsesOutputItem{Type: "image_generation_call"}, resp.Output[1])
		files, discarded, err := ValidateResponsesAndMedia(&resp, "")
		require.NoError(t, err)
		require.Len(t, files, 1)
		require.Equal(t, "image/png", files[0].MIME)
		require.Equal(t, []MediaDiscard{{Index: 1, Reason: "invalid_media"}}, discarded)
	})

	t.Run("queued_malformed_output_text_is_invalid_media_and_keeps_valid_text", func(t *testing.T) {
		raw := `{"status":"completed","output":[
			{"type":"message","content":[{"type":"output_text","text":"ok"}]},
			{"type":"image_generation_call","status":"queued","content":[{"type":"output_text","text":123}]}
		]}`
		var resp ResponsesResponse
		require.NoError(t, json.Unmarshal([]byte(raw), &resp))
		require.Equal(t, "ok", resp.Text())
		require.Equal(t, ResponsesOutputItem{Type: "image_generation_call"}, resp.Output[1])
		files, discarded, err := ValidateResponsesAndMedia(&resp, "")
		require.NoError(t, err)
		require.Empty(t, files)
		require.Equal(t, []MediaDiscard{{Index: 1, Reason: "invalid_media"}}, discarded)
	})

	t.Run("failed_and_in_progress_ignore_malformed_content_via_json", func(t *testing.T) {
		zeros := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
		raw := `{"status":"completed","output":[
			{"type":"message","content":[{"type":"output_text","text":"ok"}]},
			{"type":"image_generation_call","status":"failed","content":123,"result":"` + validateMediaPNG + `"},
			{"type":"image_generation_call","status":"in_progress","content":[{"type":"output_text","text":123}]},
			{"type":"image_generation_call","status":"completed","result":"` + validateMediaPNG + `"},
			{"type":"image_generation_call","status":"completed","result":"` + zeros + `"}
		]}`
		var resp ResponsesResponse
		require.NoError(t, json.Unmarshal([]byte(raw), &resp))
		require.Equal(t, "failed", resp.Output[1].Status)
		require.Equal(t, "in_progress", resp.Output[2].Status)
		files, discarded, err := ValidateResponsesAndMedia(&resp, "")
		require.NoError(t, err)
		require.Len(t, files, 1)
		require.Equal(t, "image/png", files[0].MIME)
		require.Equal(t, []MediaDiscard{{Index: 2, Reason: "undetectable_mime"}}, discarded)
	})
}

// TestValidateResponsesAndMedia_MixedResponseCorrectedMonolithT61 locks the
// corrected achado 6 expectation of the monolith T61 response: failed and
// in_progress image_generation_call items emit no attachment and no issue, so
// only the malformed completed result (invalid_media) and the undetectable
// inline bytes (undetectable_mime) are discarded.
func TestValidateResponsesAndMedia_MixedResponseCorrectedMonolithT61(t *testing.T) {
	zeros := base64.StdEncoding.EncodeToString(make([]byte, 24))
	pdf := base64.StdEncoding.EncodeToString([]byte("%PDF-1.4"))
	wav := base64.StdEncoding.EncodeToString([]byte(validateWAV))
	raw := `{"model":"m","status":"completed","output":[
		{"type":"message","content":[
			{"type":"output_text","text":"veja "},
			{"type":"output_image","image_url":"ftp://bad/x","url":"https://cdn.example/resp.png"},
			{"type":"input_file","file_data":"data:application/pdf;base64,` + pdf + `","filename":"r.pdf"},
			{"type":"output_audio","audio_url":"data:audio/wav;base64,` + wav + `"},
			{"type":"video_url","video_url":{"url":"https://cdn.example/v.mp4"}},
			{"type":"output_text","text":"fim","annotations":[{"type":"url_citation","url":"https://cdn.example/citation"}]}
		]},
		{"type":"image_generation_call","status":"completed","result":"` + validateMediaPNG + `"},
		{"type":"image_generation_call","status":"failed","result":"` + validateMediaPNG + `"},
		{"type":"image_generation_call","status":"in_progress"},
		{"type":"image_generation_call","status":"completed","result":"!!not-base64!!"},
		{"type":"message","content":[{"type":"output_image","data":"` + zeros + `"}]}
	]}`
	var resp ResponsesResponse
	require.NoError(t, json.Unmarshal([]byte(raw), &resp))
	require.Equal(t, "veja fim", resp.Text())
	files, discarded, err := ValidateResponsesAndMedia(&resp, "")
	require.NoError(t, err)
	require.Len(t, files, 5)
	require.Equal(t, []MediaDiscard{
		{Index: 6, Reason: "invalid_media"},
		{Index: 7, Reason: "undetectable_mime"},
	}, discarded)
}

func TestValidateResponsesAndMedia_AudioDataURLCap(t *testing.T) {
	const prefix = "data:audio/x-wav;base64," // 24 bytes (multiple of 4)
	payloadLen := media.ResponsesAudioMaxBytes - len(prefix)
	require.Zero(t, payloadLen%4)
	decodedLen := payloadLen / 4 * 3
	decoded := make([]byte, decodedLen)
	copy(decoded, []byte(validateWAV))
	exact := prefix + base64.StdEncoding.EncodeToString(decoded)
	require.Len(t, exact, media.ResponsesAudioMaxBytes)

	t.Run("exact_value_accepted", func(t *testing.T) {
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{
			{Type: "output_audio", AudioURL: URLValue(exact)},
		}}}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.NoError(t, err)
		require.Empty(t, discarded)
		require.Len(t, files, 1)
		require.Equal(t, "audio", files[0].Kind)
		require.Equal(t, "audio/wav", files[0].MIME)
	})

	t.Run("first_value_above_rejected_before_decode", func(t *testing.T) {
		over := exact + "AAAA"
		require.Len(t, over, media.ResponsesAudioMaxBytes+4)
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{
			{Type: "output_audio", AudioURL: URLValue(over)},
		}}}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.ErrorIs(t, err, ErrInvalidResponse)
		require.Empty(t, files)
		require.Len(t, discarded, 1)
		require.Equal(t, "invalid_media", discarded[0].Reason)
	})

	t.Run("oversized_data_url_does_not_hide_valid_alternative", func(t *testing.T) {
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{
			{Type: "output_audio", AudioURL: URLValue(exact + "AAAA"), URL: URLValue("https://cdn.example/a.wav")},
		}}}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.NoError(t, err)
		require.Empty(t, discarded)
		require.Len(t, files, 1)
		require.Equal(t, "https://cdn.example/a.wav", files[0].URL)
	})
}
