package custombody

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func strPtr(s string) *string { return &s }

func TestURLValueAndFormatMIME(t *testing.T) {
	var part ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"output_image","image_url":{"url":"https://cdn.example/a.png"}}`), &part))
	require.Equal(t, URLValue("https://cdn.example/a.png"), part.ImageURL)

	require.NoError(t, json.Unmarshal([]byte(`{"type":"input_audio","format":{"type":"audio/wav"}}`), &part))
	require.Equal(t, "audio/wav", part.FormatMIME())

	require.NoError(t, json.Unmarshal([]byte(`{"type":"input_audio","format":"audio/mpeg"}`), &part))
	require.Equal(t, "audio/mpeg", part.FormatMIME())

	var bad ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"output_image","image_url":123}`), &bad))
	require.Equal(t, URLValue(""), bad.ImageURL)

	var badObj ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"output_image","image_url":{"url":123}}`), &badObj))
	require.Equal(t, URLValue(""), badObj.ImageURL)

	var unknownFormat ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"input_audio","format":123}`), &unknownFormat))
	require.Equal(t, "", unknownFormat.FormatMIME())

	var video ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"video_url","video_url":{"url":"https://cdn.example/v.mp4"}}`), &video))
	require.Equal(t, URLValue("https://cdn.example/v.mp4"), video.VideoURL)

	var file ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"input_file","file_url":"https://cdn.example/d.pdf","url":{"url":"https://cdn.example/e.pdf"},"file_data":"data:application/pdf;base64,JVBERi0xLjQ=","data":"JVBERi0xLjQ=","format":"application/pdf","mime_type":"application/pdf","filename":"d.pdf"}`), &file))
	require.Equal(t, URLValue("https://cdn.example/d.pdf"), file.FileURL)
	require.Equal(t, URLValue("https://cdn.example/e.pdf"), file.URL)
	require.Equal(t, "data:application/pdf;base64,JVBERi0xLjQ=", file.FileData)
	require.Equal(t, "JVBERi0xLjQ=", file.Data)
	require.Equal(t, "application/pdf", file.FormatMIME())
	require.Equal(t, "application/pdf", file.MimeType)
	require.Equal(t, "d.pdf", file.Filename)

	var item ResponsesOutputItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"image_generation_call","status":"completed","result":"AAAA"}`), &item))
	require.Equal(t, "completed", item.Status)
	require.NotNil(t, item.Result)
	require.Equal(t, "AAAA", *item.Result)

	var nullResult ResponsesOutputItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"image_generation_call","status":"completed","result":null}`), &nullResult))
	require.Nil(t, nullResult.Result)

	var wrongResult ResponsesOutputItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"image_generation_call","status":"completed","result":123}`), &wrongResult))
	require.Equal(t, "completed", wrongResult.Status)
	require.Nil(t, wrongResult.Result)
}

func TestResponsesUnmarshalJSON_IsolatesParts(t *testing.T) {
	var item ResponsesOutputItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"message","content":[
		{"type":"output_text","text":"ok"},
		{"type":"output_image","image_url":123},
		{"type":"output_image","data":123}
	]}`), &item))
	require.Len(t, item.Content, 3)
	require.NotNil(t, item.Content[0].Text)
	require.Equal(t, "ok", *item.Content[0].Text)
	require.Equal(t, "output_image", item.Content[1].Type)
	require.Equal(t, URLValue(""), item.Content[1].ImageURL)
	require.Equal(t, "output_image", item.Content[2].Type)
	require.Equal(t, "", item.Content[2].Data)

	var badText ResponsesOutputItem
	err := json.Unmarshal([]byte(`{"type":"message","content":[{"type":"output_text","text":123}]}`), &badText)
	require.ErrorIs(t, err, ErrInvalidResponse)

	var resp ResponsesResponse
	require.NoError(t, json.Unmarshal([]byte(`{"status":"completed","output":[
		{"type":"message","content":[{"type":"output_text","text":"ok"}]},
		{"type":"image_generation_call","status":123,"result":"AAAA","content":[{"type":"output_text","text":123}]},
		{"type":"reasoning","content":[{"type":"summary_text","text":123}]}
	]}`), &resp))
	require.Len(t, resp.Output, 3)
	require.Equal(t, "ok", resp.Text())
	require.Equal(t, "message", resp.Output[0].Type)
	require.Equal(t, ResponsesOutputItem{Type: "image_generation_call"}, resp.Output[1])

	var badResp ResponsesResponse
	err = json.Unmarshal([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":123}]}]}`), &badResp)
	require.ErrorIs(t, err, ErrInvalidResponse)
}

func TestResponsesUnmarshalJSON_StatusBeforeContentAndTextIsolation(t *testing.T) {
	// output_text decodes only text: malformed media fields on the same part
	// keep the current decoder behavior (ignored) and never fail the response.
	var item ResponsesOutputItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"message","content":[
		{"type":"output_text","text":"ok","data":123,"filename":123,"mime_type":123,"image_url":123},
		{"type":"output_image","image_url":"https://cdn.example/ok.png"}
	]}`), &item))
	require.Len(t, item.Content, 2)
	require.NotNil(t, item.Content[0].Text)
	require.Equal(t, "ok", *item.Content[0].Text)
	require.Equal(t, "", item.Content[0].Data)
	require.Equal(t, "", item.Content[0].Filename)
	require.Equal(t, "output_image", item.Content[1].Type)
	require.Equal(t, URLValue("https://cdn.example/ok.png"), item.Content[1].ImageURL)

	var badText ResponsesOutputItem
	err := json.Unmarshal([]byte(`{"type":"message","content":[{"type":"output_text","text":123,"image_url":"https://cdn.example/ok.png"}]}`), &badText)
	require.ErrorIs(t, err, ErrInvalidResponse)

	// status is read before content: non-terminal image_generation_call items
	// with malformed content keep their status and never fail the response.
	var resp ResponsesResponse
	require.NoError(t, json.Unmarshal([]byte(`{"status":"completed","output":[
		{"type":"message","content":[{"type":"output_text","text":"ok"}]},
		{"type":"image_generation_call","status":"failed","content":123,"result":"AAAA"},
		{"type":"image_generation_call","status":"in_progress","content":[{"type":"output_text","text":123}]},
		{"type":"image_generation_call","status":"completed","result":"AAAA"}
	]}`), &resp))
	require.Len(t, resp.Output, 4)
	require.Equal(t, "ok", resp.Text())
	require.Equal(t, "failed", resp.Output[1].Status)
	require.Equal(t, "in_progress", resp.Output[2].Status)
	require.Equal(t, "completed", resp.Output[3].Status)
}

func TestResponsesUnmarshalJSON_SkipsPartsWithNoTextOrMedia(t *testing.T) {
	var item ResponsesOutputItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"message","content":[
		{},
		{"type":"summary_text","text":"ignored"},
		{"type":"output_text","text":"ok"},
		{},
		{"type":"output_image","image_url":"https://cdn.example/ok.png"}
	]}`), &item))
	// Empty and non-text/non-media parts are not materialized; parts with
	// content keep their order and exact decoding.
	require.Len(t, item.Content, 2)
	require.Equal(t, "output_text", item.Content[0].Type)
	require.NotNil(t, item.Content[0].Text)
	require.Equal(t, "ok", *item.Content[0].Text)
	require.Equal(t, "output_image", item.Content[1].Type)
	require.Equal(t, URLValue("https://cdn.example/ok.png"), item.Content[1].ImageURL)

	// A body full of tiny empty parts decodes to an empty Content slice.
	const parts = 20000
	var sb strings.Builder
	sb.WriteString(`{"status":"completed","output":[{"type":"message","content":[`)
	for i := 0; i < parts; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{}`)
	}
	sb.WriteString(`]}]}`)
	var resp ResponsesResponse
	require.NoError(t, json.Unmarshal([]byte(sb.String()), &resp))
	require.Empty(t, resp.Output[0].Content)
	// Empty parts never counted as text, so validation still rejects the body.
	require.ErrorIs(t, ValidateResponses(&resp, ""), ErrInvalidResponse)
}
