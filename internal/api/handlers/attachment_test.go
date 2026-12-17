package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeAttachmentStorage struct {
	uploads int
	data    []byte
}

func (f *fakeAttachmentStorage) Upload(_ context.Context, key string, data []byte, contentType string) (string, error) {
	f.uploads++
	f.data = data
	return "https://cdn.example/" + key, nil
}
func (f *fakeAttachmentStorage) Delete(context.Context, string) error { return nil }
func (f *fakeAttachmentStorage) GetURL(_ context.Context, key string) (string, error) {
	return "https://cdn.example/" + key, nil
}
func (f *fakeAttachmentStorage) Open(context.Context, string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, nil
}

func setupAttachmentHandler(channelType entity.ChannelType) (*AttachmentHandler, *fakeAttachmentStorage, *testutil.MockConversationRepository) {
	store := &fakeAttachmentStorage{}
	convRepo := testutil.NewMockConversationRepository()
	channelRepo := testutil.NewMockChannelRepository()
	convRepo.Conversations["conv-1"] = &entity.Conversation{
		ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", ContactID: "contact-1",
		Status: entity.ConversationStatusOpen,
	}
	channelRepo.Channels["ch-1"] = &entity.Channel{
		ID: "ch-1", TenantID: "tenant-1", Type: channelType,
	}
	return NewAttachmentHandler(store, convRepo, channelRepo), store, convRepo
}

func uploadAttachment(t *testing.T, h *AttachmentHandler, convID, filename, headerContentType string, data []byte) (*httptest.ResponseRecorder, Response) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename)},
		"Content-Type":        {headerContentType},
	})
	require.NoError(t, err)
	_, err = part.Write(data)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: convID}}
	c.Request = httptest.NewRequest(http.MethodPost, "/conversations/"+convID+"/attachments", &body)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	h.Upload(c)

	var resp Response
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return rec, resp
}

func pngBytes(n int) []byte {
	data := []byte("\x89PNG\r\n\x1a\n")
	if n > len(data) {
		data = append(data, bytes.Repeat([]byte("a"), n-len(data))...)
	}
	return data
}

func pdfBytes(n int) []byte {
	data := []byte("%PDF-1.4\n")
	if n > len(data) {
		data = append(data, bytes.Repeat([]byte("a"), n-len(data))...)
	}
	return data
}

func TestAttachmentUpload_ValidImageUsesCapabilityAndStores(t *testing.T) {
	h, store, _ := setupAttachmentHandler(entity.ChannelTypeWhatsApp)
	rec, resp := uploadAttachment(t, h, "conv-1", "foto.png", "image/png", pngBytes(1024))
	require.Equal(t, http.StatusCreated, rec.Code)
	require.True(t, resp.Success)
	assert.Equal(t, 1, store.uploads)
	data, ok := resp.Data.(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "image", data["type"])
	assert.Equal(t, "foto.png", data["filename"])
}

func TestAttachmentUpload_OverChannelLimitReturns413WithMessage(t *testing.T) {
	h, store, _ := setupAttachmentHandler(entity.ChannelTypeWhatsAppOfficial)
	rec, resp := uploadAttachment(t, h, "conv-1", "foto.png", "image/png", pngBytes(5<<20+1))
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	require.False(t, resp.Success)
	require.NotNil(t, resp.Error)
	assert.Contains(t, resp.Error.Message, "foto.png")
	assert.Contains(t, resp.Error.Message, "5 MB")
	assert.Contains(t, resp.Error.Message, "WhatsApp Official")
	assert.Equal(t, 0, store.uploads)
}

func TestAttachmentUpload_UnsupportedMimeReturns400WithMessage(t *testing.T) {
	h, store, _ := setupAttachmentHandler(entity.ChannelTypeTelegram)
	// Conteúdo HTML real; header mente "image/png" — a validação usa o conteúdo.
	html := []byte("<!doctype html><html><body>oi</body></html>")
	rec, resp := uploadAttachment(t, h, "conv-1", "foto.png", "image/png", html)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.NotNil(t, resp.Error)
	assert.Contains(t, resp.Error.Message, "text/html")
	assert.Contains(t, resp.Error.Message, "Telegram")
	assert.Equal(t, 0, store.uploads)
}

func TestAttachmentUpload_AboveOld25MiBCapWithinChannelLimit(t *testing.T) {
	h, store, _ := setupAttachmentHandler(entity.ChannelTypeSlack)
	rec, resp := uploadAttachment(t, h, "conv-1", "grande.pdf", "application/octet-stream", pdfBytes(26<<20))
	require.Equal(t, http.StatusCreated, rec.Code)
	require.True(t, resp.Success)
	assert.Equal(t, 1, store.uploads)
}

func TestAttachmentUpload_RecognizesDOCXFromContent(t *testing.T) {
	const docxMIME = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	var data bytes.Buffer
	z := zip.NewWriter(&data)
	for _, entry := range []struct{ name, xml string }{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Olá</w:t></w:r></w:p></w:body></w:document>`},
	} {
		part, err := z.Create(entry.name)
		require.NoError(t, err)
		_, err = io.WriteString(part, entry.xml)
		require.NoError(t, err)
	}
	require.NoError(t, z.Close())

	h, store, _ := setupAttachmentHandler(entity.ChannelTypeWhatsAppOfficial)
	rec, resp := uploadAttachment(t, h, "conv-1", "relatorio.docx", "application/zip", data.Bytes())
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.IsType(t, map[string]interface{}{}, resp.Data)
	assert.Equal(t, docxMIME, resp.Data.(map[string]interface{})["mime_type"])
	assert.Equal(t, data.Bytes(), store.data)
}

func TestAttachmentUpload_MaxBytesErrorKeepsParsedFilename(t *testing.T) {
	h, store, _ := setupAttachmentHandler(entity.ChannelTypeWhatsAppOfficial)
	rec, resp := uploadAttachment(t, h, "conv-1", "gigante.pdf", "application/pdf",
		pdfBytes(maxUploadBytes+multipartOverheadBytes))
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	require.NotNil(t, resp.Error)
	assert.Contains(t, resp.Error.Message, `"gigante.pdf"`)
	assert.Contains(t, resp.Error.Message, "64 MB")
	assert.Contains(t, resp.Error.Message, "WhatsApp Official")
	assert.Zero(t, store.uploads)
}

func TestAttachmentUpload_OtherTenantConversationIs404(t *testing.T) {
	h, store, convRepo := setupAttachmentHandler(entity.ChannelTypeWhatsApp)
	convRepo.Conversations["conv-1"].TenantID = "tenant-2"
	rec, resp := uploadAttachment(t, h, "conv-1", "foto.png", "image/png", pngBytes(64))
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.False(t, resp.Success)
	assert.Equal(t, 0, store.uploads)
}
