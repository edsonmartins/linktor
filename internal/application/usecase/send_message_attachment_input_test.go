package usecase_test

import (
	"encoding/json"
	"testing"

	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/stretchr/testify/require"
)

func TestAttachmentInput_JSONTags(t *testing.T) {
	b, err := json.Marshal(usecase.AttachmentInput{
		Type: "image", URL: "https://api.test/x.png", Filename: "x.png",
		MimeType: "image/png", SizeBytes: 10, ThumbnailURL: "https://api.test/t.png",
	})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"image","url":"https://api.test/x.png","filename":"x.png","mime_type":"image/png","size_bytes":10,"thumbnail_url":"https://api.test/t.png"}`, string(b))

	b, err = json.Marshal(usecase.AttachmentInput{Type: "image", URL: "https://api.test/x.png"})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"image","url":"https://api.test/x.png"}`, string(b))
}
