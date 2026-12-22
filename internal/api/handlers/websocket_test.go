package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewAgentHub(t *testing.T) {
	gin.SetMode(gin.TestMode)

	hub := NewAgentHub()

	require.NotNil(t, hub)
	assert.NotNil(t, hub.clients)
	assert.NotNil(t, hub.tenants)
	assert.NotNil(t, hub.register)
	assert.NotNil(t, hub.unregister)
	assert.NotNil(t, hub.broadcast)
	assert.NotNil(t, hub.done)
}

func TestAgentHub_GetOnlineUsers_Empty(t *testing.T) {
	gin.SetMode(gin.TestMode)

	hub := NewAgentHub()
	users := hub.GetOnlineUsers("tenant-1")

	assert.Empty(t, users)
}

func TestAgentHub_SendToUser_NoClient(t *testing.T) {
	gin.SetMode(gin.TestMode)

	hub := NewAgentHub()

	// Should not panic when sending to a non-existent user
	msg := &WSMessage{
		Type:    WSEventNewMessage,
		Payload: map[string]string{"test": "data"},
	}
	hub.SendToUser("nonexistent-user", msg)
	// No panic = success
}

func TestWSMessage_Types(t *testing.T) {
	assert.Equal(t, "new_message", WSEventNewMessage)
	assert.Equal(t, "message_updated", WSEventMessageUpdated)
	assert.Equal(t, "conversation_updated", WSEventConversationUpdated)
	assert.Equal(t, "conversation_created", WSEventConversationCreated)
	assert.Equal(t, "typing", WSEventTyping)
	assert.Equal(t, "presence", WSEventPresence)
	assert.Equal(t, "error", WSEventError)
	assert.Equal(t, "connected", WSEventConnected)
}

func TestNewWebSocketHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)

	hub := NewAgentHub()
	handler := NewWebSocketHandler(hub)

	require.NotNil(t, handler)
	assert.Equal(t, hub, handler.hub)
}

func TestWebSocketHandler_UsesContextIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)

	hub := NewAgentHub()
	go hub.Run()

	h := NewWebSocketHandler(hub)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.UserIDKey, "user-1")
		c.Set(middleware.TenantIDKey, "tenant-1")
		c.Set(middleware.UserEmailKey, "agent@test.org")
		c.Next()
	})
	r.GET("/ws", h.HandleConnection)

	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws?token=ignored", nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusSwitchingProtocols, resp.StatusCode)
	defer conn.Close()

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))

	var msg WSMessage
	require.NoError(t, conn.ReadJSON(&msg))
	require.Equal(t, WSEventConnected, msg.Type)

	payload, ok := msg.Payload.(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "user-1", payload["user_id"])
	require.Equal(t, "tenant-1", payload["tenant_id"])
}

func TestWebSocketHandler_RequiresContextIdentity(t *testing.T) {
	gin.SetMode(gin.TestMode)

	h := NewWebSocketHandler(NewAgentHub())

	r := gin.New()
	r.GET("/ws", h.HandleConnection)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ws?token=x", nil))

	require.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestWebSocketHandler_RejectsAPIKeyRole(t *testing.T) {
	gin.SetMode(gin.TestMode)

	h := NewWebSocketHandler(NewAgentHub())

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(middleware.UserIDKey, "apikey:key-1")
		c.Set(middleware.TenantIDKey, "tenant-1")
		c.Set(middleware.UserRoleKey, middleware.APIKeyRole)
		c.Next()
	})
	r.GET("/ws", h.HandleConnection)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ws", nil))

	require.Equal(t, http.StatusUnauthorized, w.Code)
}
