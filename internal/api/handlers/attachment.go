package handlers

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"

	"github.com/gabriel-vasile/mimetype"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/domain/repository"
	storagelib "github.com/msgfy/linktor/internal/infrastructure/storage"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/plugin"
)

// maxUploadBytes is the Linktor-wide ceiling per uploaded file (64 MiB),
// aligned with outbound.FetchMedia. Channel capability limits still apply.
const maxUploadBytes = 64 << 20

// multipartOverheadBytes bounds the multipart envelope around one file.
const multipartOverheadBytes = 1 << 20

// AttachmentHandler handles uploading media that agents attach to outgoing
// messages. The uploaded object is stored in the shared media store and its
// public URL is returned; the client then references it when sending a message.
type AttachmentHandler struct {
	store         storagelib.Client
	conversations repository.ConversationRepository
	channels      repository.ChannelRepository
}

// NewAttachmentHandler creates a new attachment handler. store may be nil when
// no object storage is configured, in which case uploads are rejected.
func NewAttachmentHandler(store storagelib.Client, conversations repository.ConversationRepository, channels repository.ChannelRepository) *AttachmentHandler {
	return &AttachmentHandler{store: store, conversations: conversations, channels: channels}
}

// UploadAttachmentResponse is returned after a successful upload and mirrors the
// fields a subsequent send-message request expects under `attachments`.
type UploadAttachmentResponse struct {
	URL       string `json:"url"`
	Type      string `json:"type"`
	Filename  string `json:"filename"`
	MimeType  string `json:"mime_type"`
	SizeBytes int64  `json:"size_bytes"`
}

// Upload godoc
// @Summary      Upload a message attachment
// @Description  Stores an uploaded file and returns its public URL + metadata for use in a send-message request
// @Tags         messages
// @Accept       multipart/form-data
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Conversation ID"
// @Param        file formData file true "File to upload"
// @Success      201 {object} Response{data=UploadAttachmentResponse}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      413 {object} Response
// @Failure      503 {object} Response
// @Router       /conversations/{id}/attachments [post]
func (h *AttachmentHandler) Upload(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	if h.store == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "attachment storage is not configured"})
		return
	}

	conversationID := c.Param("id")
	if conversationID == "" {
		RespondValidationError(c, "Conversation ID is required", nil)
		return
	}
	conversation, err := h.conversations.FindByID(c.Request.Context(), conversationID)
	if err != nil || conversation == nil || conversation.TenantID != tenantID {
		RespondNotFound(c, "Conversation")
		return
	}
	channel, err := h.channels.FindByID(c.Request.Context(), conversation.ChannelID)
	if err != nil || channel == nil || channel.TenantID != tenantID {
		RespondNotFound(c, "Channel")
		return
	}

	channelName := plugin.ChannelDisplayName(string(channel.Type))

	filename, data, err := readAttachmentUpload(c)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			name := "arquivo"
			if filename != "" {
				name = fmt.Sprintf("%q", filename)
			}
			RespondError(c, apperrors.New(apperrors.ErrCodePayloadTooLarge,
				fmt.Sprintf("%s excede o limite global de 64 MB no canal %s", name, channelName)))
			return
		}
		RespondValidationError(c, "Could not read the uploaded file", nil)
		return
	}
	if int64(len(data)) > maxUploadBytes {
		RespondError(c, apperrors.New(apperrors.ErrCodePayloadTooLarge,
			fmt.Sprintf("%q excede o limite global de 64 MB por arquivo no canal %s", filename, channelName)))
		return
	}

	// O detector do projeto reconhece Office e codecs que o sniff padrão
	// não diferencia. O valor vem exclusivamente do conteúdo.
	mimeType, _, err := mime.ParseMediaType(mimetype.Detect(data).String())
	if err != nil {
		RespondValidationError(c, "Could not detect the uploaded file type", nil)
		return
	}
	attachmentType := storagelib.AttachmentTypeFromMime(mimeType)
	caps := plugin.DeliveryCapabilitiesFor(string(channel.Type))
	if err := plugin.ValidateUpload(caps, string(channel.Type), plugin.AttachmentInput{
		Type:      attachmentType,
		MimeType:  mimeType,
		Filename:  filename,
		SizeBytes: int64(len(data)),
	}); err != nil {
		if attErr, ok := err.(*plugin.AttachmentError); ok && attErr.TooLarge {
			RespondError(c, apperrors.New(apperrors.ErrCodePayloadTooLarge, attErr.Message))
			return
		}
		RespondValidationError(c, err.Error(), nil)
		return
	}

	ext := filepath.Ext(filename)
	key := fmt.Sprintf("attachments/%s/%s%s", tenantID, uuid.New().String(), ext)

	url, err := h.store.Upload(c.Request.Context(), key, data, mimeType)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to store attachment"})
		return
	}

	RespondCreated(c, UploadAttachmentResponse{
		URL:       url,
		Type:      attachmentType,
		Filename:  filename,
		MimeType:  mimeType,
		SizeBytes: int64(len(data)),
	})
}

// Multipart streaming keeps the parsed filename even when the body limit
// interrupts the part. Do not store before the entire envelope is checked.
func readAttachmentUpload(c *gin.Context) (filename string, data []byte, err error) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUploadBytes+multipartOverheadBytes)
	reader, err := c.Request.MultipartReader()
	if err != nil {
		return "", nil, err
	}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return filename, nil, err
		}
		if filename == "" && part.FormName() == "file" && part.FileName() != "" {
			filename = part.FileName()
			data, err = io.ReadAll(part)
			if err != nil {
				return filename, nil, err
			}
		} else if _, err := io.Copy(io.Discard, part); err != nil {
			return filename, nil, err
		}
	}
	if _, err := io.Copy(io.Discard, c.Request.Body); err != nil {
		return filename, nil, err
	}
	if filename == "" {
		return "", nil, errors.New("a file is required")
	}
	return filename, data, nil
}
