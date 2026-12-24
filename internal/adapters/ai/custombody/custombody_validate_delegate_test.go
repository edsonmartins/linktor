package custombody

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateResponses_MediaOnlyAndInvalid(t *testing.T) {
	mediaItem := ResponsesOutputItem{Type: "image_generation_call", Status: "completed", Result: strPtr(validateMediaPNG)}
	require.NoError(t, ValidateResponses(&ResponsesResponse{Status: "completed", Output: []ResponsesOutputItem{mediaItem}}, ""))

	video := ResponsesOutputItem{Type: "message", Content: []ResponsesContentItem{{Type: "video_url", VideoURL: URLValue("https://cdn.example/v.mp4")}}}
	require.NoError(t, ValidateResponses(&ResponsesResponse{Output: []ResponsesOutputItem{video}}, ""))

	zeros := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	undetectable := ResponsesOutputItem{Type: "image_generation_call", Status: "completed", Result: strPtr(zeros)}
	require.ErrorIs(t, ValidateResponses(&ResponsesResponse{Output: []ResponsesOutputItem{undetectable}}, ""), ErrInvalidResponse)

	incomplete := &ResponsesResponse{Status: "incomplete", Output: []ResponsesOutputItem{mediaItem}}
	require.NoError(t, ValidateResponses(incomplete, ""))

	require.ErrorIs(t, ValidateResponses(&ResponsesResponse{Status: "failed", Output: []ResponsesOutputItem{mediaItem}}, ""), ErrResponseFailed)
	errRaw := json.RawMessage(`{"message":"x"}`)
	require.ErrorIs(t, ValidateResponses(&ResponsesResponse{Error: &errRaw, Output: []ResponsesOutputItem{mediaItem}}, ""), ErrResponseFailed)
	nullText := &ResponsesResponse{Output: []ResponsesOutputItem{mediaItem, {Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: nil}}}}}
	require.ErrorIs(t, ValidateResponses(nullText, ""), ErrInvalidResponse)
	leak := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: strPtr("sk-secret")}}}}}
	require.ErrorIs(t, ValidateResponses(leak, "sk-secret"), ErrCredentialLeak)
	require.ErrorIs(t, ValidateResponses(&ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{{Type: "file_citation", URL: URLValue("https://cdn.example/cite")}}}}}, ""), ErrInvalidResponse)
}

func TestValidateResponses_DelegatesToValidateResponsesAndMedia(t *testing.T) {
	mediaItem := ResponsesOutputItem{Type: "image_generation_call", Status: "completed", Result: strPtr(validateMediaPNG)}
	zerosItem := ResponsesOutputItem{Type: "image_generation_call", Status: "completed", Result: strPtr("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")}
	errRaw := json.RawMessage(`{"message":"x"}`)
	cases := []*ResponsesResponse{
		{Status: "completed", Output: []ResponsesOutputItem{mediaItem}},
		{Output: []ResponsesOutputItem{zerosItem}},
		{Status: "failed", Output: []ResponsesOutputItem{mediaItem}},
		{Error: &errRaw},
		{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: strPtr("sk-secret")}}}}},
		{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{{Type: "file_citation", URL: URLValue("https://cdn.example/cite")}}}}},
	}
	for i, resp := range cases {
		_, _, wantErr := ValidateResponsesAndMedia(resp, "sk-secret")
		gotErr := ValidateResponses(resp, "sk-secret")
		if wantErr == nil {
			require.NoError(t, gotErr, "case %d", i)
			continue
		}
		require.ErrorIs(t, gotErr, wantErr, "case %d", i)
	}
}