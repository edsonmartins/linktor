package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/adapters/whatsapp"
	"github.com/msgfy/linktor/internal/callsignal"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/msgfy/linktor/pkg/plugin"
	"go.uber.org/zap"
)

// DefaultListParams returns default pagination parameters
func DefaultListParams() *repository.ListParams {
	return &repository.ListParams{
		Page:     1,
		PageSize: 100,
		SortBy:   "created_at",
		SortDir:  "desc",
	}
}

// CreateChannelInput represents input for creating a channel
type CreateChannelInput struct {
	TenantID    string
	Type        string
	Name        string
	Identifier  string
	Environment string // "" defaults to production; immutable after creation
	Config      map[string]string
	Credentials map[string]string
	WebhookURL  string
}

// UpdateChannelInput represents input for updating a channel
type UpdateChannelInput struct {
	Name       *string
	Identifier *string
	// Environment is accepted only so a mismatching value can be rejected
	// explicitly instead of silently ignored: a channel's environment is
	// immutable after creation. nil or the current value is a no-op.
	Environment *string
	Config      map[string]string
	Credentials map[string]string
	WebhookURL  *string
}

// ConnectResult represents the result of connecting a channel
type ConnectResult struct {
	Channel   *entity.Channel `json:"channel"`
	QRCode    string          `json:"qr_code,omitempty"`
	ExpiresIn int             `json:"expires_in,omitempty"`
	PairCode  string          `json:"pair_code,omitempty"`
	// PasskeyRequired is true when the WhatsApp account is passkey-locked
	// ("Shortcake") and cannot be linked by QR: the account owner must sign
	// PasskeyChallenge in their browser (Linktor passkey extension) and the
	// assertion is submitted via SubmitPasskeyResponse.
	PasskeyRequired  bool            `json:"passkey_required,omitempty"`
	PasskeyChallenge json.RawMessage `json:"passkey_challenge,omitempty"`
}

// ChannelLifecycleHooks lets composition roots react to channel lifecycle changes
// without coupling the channel service to transport-specific handlers.
type ChannelLifecycleHooks struct {
	OnConnected    func(ctx context.Context, channel *entity.Channel)
	OnDisconnected func(ctx context.Context, channel *entity.Channel)
	OnUpdated      func(ctx context.Context, channel *entity.Channel)
	OnDeleted      func(ctx context.Context, channel *entity.Channel)
}

// ChannelService handles channel operations
type ChannelService struct {
	repo     repository.ChannelRepository
	registry *plugin.Registry
	producer nats.Publisher
	hooks    ChannelLifecycleHooks
	// enabledTypes is an optional allowlist of channel types this deployment may
	// create/connect. nil means "no restriction" (all types allowed) — used by
	// tests and deployments that ship every channel. Homologation sets it to the
	// subset of channels that passed acceptance so out-of-scope adapters (which
	// still have open bugs) cannot be activated. See SetEnabledChannelTypes.
	enabledTypes map[entity.ChannelType]bool
	// obs records channel connection lifecycle activity (connect/disconnect/
	// logout/connect-failure) to the observability log store for the admin log
	// viewer. Optional; nil disables lifecycle logging. See SetObservability.
	obs *ObservabilityService
	// loginEpochs numbers the login attempts per channel so a superseded monitor
	// cannot demote a channel a newer pairing already connected.
	loginMu     sync.Mutex
	loginEpochs map[string]uint64
	// connectPreparers run on Connect, before a non-WhatsApp channel is marked
	// connected, to do what "connected" means for that provider (e.g. register
	// the Telegram webhook). See SetConnectPreparer.
	connectPreparers map[entity.ChannelType]ConnectPreparer
	// calls registra as chamadas que a sessão WhatsApp embutida vê (o mesmo
	// registro do bridge). Optional; nil ignora chamadas. See SetCallTracker.
	calls *callsignal.Tracker
	// rehost move a mídia inline (base64) da sessão WhatsApp embutida para o
	// object store antes de publicar. Optional. See SetRehost.
	rehost func(context.Context, *nats.InboundMessage)
	// avatar guarda o ritmo por canal e o cliente HTTP da foto do contato.
	// Ver GetContactAvatar.
	avatar contactAvatarState
}

// SetCallTracker registra o registro de chamadas. É lido a cada sinal, então
// vale também para sessões conectadas antes da chamada.
func (s *ChannelService) SetCallTracker(t *callsignal.Tracker) {
	s.calls = t
}

const (
	// maxInlineBytes é quanto anexo em base64 ainda cabe numa mensagem NATS (o
	// broker aceita 1 MB por padrão), como no e-mail e no gateway.
	maxInlineBytes = 600 << 10
	// rehostTimeout limita a espera pelo object store: a sessão do WhatsApp
	// entrega as mensagens em ordem, e um store lento prenderia as seguintes.
	rehostTimeout = 30 * time.Second
)

// SetRehost registra o passo que move a mídia recebida pela sessão WhatsApp
// embutida para o object store antes da publicação. Sem ele a mídia viaja
// inteira na mensagem NATS, e um arquivo perto de 800 KB já estoura o limite.
func (s *ChannelService) SetRehost(fn func(context.Context, *nats.InboundMessage)) {
	s.rehost = fn
}

// ConnectPreparer readies a channel with its provider on Connect. It may set
// Config/Credentials on the channel (e.g. a generated webhook secret); they are
// persisted before the channel is marked connected. An error fails the connect
// and is shown to the user, so it must not carry secrets.
type ConnectPreparer func(ctx context.Context, channel *entity.Channel) error

// SetConnectPreparer registers the preparer for a channel type.
func (s *ChannelService) SetConnectPreparer(t entity.ChannelType, fn ConnectPreparer) {
	if s.connectPreparers == nil {
		s.connectPreparers = map[entity.ChannelType]ConnectPreparer{}
	}
	s.connectPreparers[t] = fn
}

// NewChannelService creates a new channel service
func NewChannelService(repo repository.ChannelRepository, registry *plugin.Registry, producer nats.Publisher) *ChannelService {
	return &ChannelService{
		repo:     repo,
		registry: registry,
		producer: producer,
	}
}

// SetLifecycleHooks configures callbacks for channel lifecycle changes.
func (s *ChannelService) SetLifecycleHooks(hooks ChannelLifecycleHooks) {
	s.hooks = hooks
}

// SetObservability attaches the observability service used to record channel
// connection lifecycle events (connect, disconnect, logout, connect failures)
// to the admin log viewer. Optional; if never set, lifecycle logging is off.
func (s *ChannelService) SetObservability(obs *ObservabilityService) {
	s.obs = obs
}

// logLifecycle records a channel connection lifecycle event. Nil-safe: it is a
// no-op when no observability service is configured. Writes are best-effort and
// must not affect the connect/disconnect outcome.
func (s *ChannelService) logLifecycle(ctx context.Context, level entity.LogLevel, tenantID, channelID, message string) {
	if s.obs == nil {
		return
	}
	var chanPtr *string
	if channelID != "" {
		chanPtr = &channelID
	}
	switch level {
	case entity.LogLevelError:
		_ = s.obs.LogError(ctx, tenantID, chanPtr, entity.LogSourceChannel, message, nil)
	case entity.LogLevelWarn:
		_ = s.obs.LogWarn(ctx, tenantID, chanPtr, entity.LogSourceChannel, message, nil)
	default:
		_ = s.obs.LogInfo(ctx, tenantID, chanPtr, entity.LogSourceChannel, message, nil)
	}
}

// reasonSuffix appends a non-empty connection reason in parentheses for the
// lifecycle log message, or nothing when the reason is empty.
func reasonSuffix(reason string) string {
	if reason == "" {
		return ""
	}
	return " (" + reason + ")"
}

// SetEnabledChannelTypes restricts which channel types may be created or
// connected. Passing an empty slice clears the restriction (all types allowed).
// Unknown/misspelled type strings are ignored so a typo cannot silently disable
// a channel that should be enabled.
func (s *ChannelService) SetEnabledChannelTypes(types []entity.ChannelType) {
	if len(types) == 0 {
		s.enabledTypes = nil
		return
	}
	set := make(map[entity.ChannelType]bool, len(types))
	for _, t := range types {
		set[t] = true
	}
	s.enabledTypes = set
}

// checkChannelTypeEnabled returns an error if the given type is not allowed by
// the configured allowlist. When no allowlist is set, everything is allowed.
func (s *ChannelService) checkChannelTypeEnabled(t entity.ChannelType) error {
	if s.enabledTypes == nil || s.enabledTypes[t] {
		return nil
	}
	return errors.New(errors.ErrCodeValidation,
		fmt.Sprintf("channel type %q is not enabled for this deployment", t))
}

// List returns all channels for a tenant
func (s *ChannelService) List(ctx context.Context, tenantID string) ([]*entity.Channel, error) {
	if s.repo == nil {
		return nil, errors.New(errors.ErrCodeInternal, "channel repository not initialized")
	}
	// Use default pagination params
	params := repository.NewListParams()
	params.Page = 1
	params.PageSize = 100
	params.SortBy = "created_at"
	params.SortDir = "desc"

	channels, _, err := s.repo.FindByTenant(ctx, tenantID, params)
	return channels, err
}

// Create creates a new channel
func (s *ChannelService) Create(ctx context.Context, input *CreateChannelInput) (*entity.Channel, error) {
	if err := s.checkChannelTypeEnabled(entity.ChannelType(input.Type)); err != nil {
		return nil, err
	}
	environment, ok := entity.ParseChannelEnvironment(input.Environment)
	if !ok {
		return nil, errors.New(errors.ErrCodeValidation,
			fmt.Sprintf("invalid channel environment %q (must be %q or %q)",
				input.Environment, entity.ChannelEnvironmentProduction, entity.ChannelEnvironmentSandbox)).
			WithDetails(environmentBindingDetails)
	}
	if err := validateChannelEnvironmentBinding(environment, entity.ChannelType(input.Type), input.Config, input.Credentials); err != nil {
		return nil, err
	}
	now := time.Now()
	channel := &entity.Channel{
		ID:               uuid.New().String(),
		TenantID:         input.TenantID,
		Type:             entity.ChannelType(input.Type),
		Name:             input.Name,
		Identifier:       input.Identifier,
		Enabled:          true, // Enabled by default
		ConnectionStatus: entity.ConnectionStatusDisconnected,
		Environment:      environment,
		Config:           input.Config,
		Credentials:      input.Credentials,
		WebhookURL:       input.WebhookURL,
		CreatedAt:        now,
		UpdatedAt:        now,
	}

	if err := s.repo.Create(ctx, channel); err != nil {
		return nil, err
	}

	return channel, nil
}

// GetByID returns a channel by ID
func (s *ChannelService) GetByID(ctx context.Context, id string) (*entity.Channel, error) {
	return s.repo.FindByID(ctx, id)
}

// GetByTenantAndID returns a channel only if it belongs to the tenant.
// Returns a not-found error (never the other tenant's data) on mismatch so
// callers cannot distinguish "does not exist" from "belongs to someone else".
func (s *ChannelService) GetByTenantAndID(ctx context.Context, tenantID, id string) (*entity.Channel, error) {
	channel, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if channel.TenantID != tenantID {
		return nil, errors.New(errors.ErrCodeChannelNotFound, "channel not found")
	}
	return channel, nil
}

// UpdateForTenant updates a channel only if it belongs to the tenant.
func (s *ChannelService) UpdateForTenant(ctx context.Context, tenantID, id string, input *UpdateChannelInput) (*entity.Channel, error) {
	if _, err := s.GetByTenantAndID(ctx, tenantID, id); err != nil {
		return nil, err
	}
	return s.Update(ctx, id, input)
}

// DeleteForTenant deletes a channel only if it belongs to the tenant.
func (s *ChannelService) DeleteForTenant(ctx context.Context, tenantID, id string) error {
	if _, err := s.GetByTenantAndID(ctx, tenantID, id); err != nil {
		return err
	}
	return s.Delete(ctx, id)
}

// UpdateEnabledForTenant toggles enabled only if the channel belongs to the tenant.
func (s *ChannelService) UpdateEnabledForTenant(ctx context.Context, tenantID, id string, enabled bool) (*entity.Channel, error) {
	if _, err := s.GetByTenantAndID(ctx, tenantID, id); err != nil {
		return nil, err
	}
	return s.UpdateEnabled(ctx, id, enabled)
}

// UpdateStatusForTenant updates status only if the channel belongs to the tenant.
func (s *ChannelService) UpdateStatusForTenant(ctx context.Context, tenantID, id, status string) (*entity.Channel, error) {
	if _, err := s.GetByTenantAndID(ctx, tenantID, id); err != nil {
		return nil, err
	}
	return s.UpdateStatus(ctx, id, status)
}

// ConnectForTenant connects a channel only if it belongs to the tenant.
func (s *ChannelService) ConnectForTenant(ctx context.Context, tenantID, id string) (*ConnectResult, error) {
	if _, err := s.GetByTenantAndID(ctx, tenantID, id); err != nil {
		return nil, err
	}
	return s.Connect(ctx, id)
}

// DisconnectForTenant disconnects a channel only if it belongs to the tenant.
func (s *ChannelService) DisconnectForTenant(ctx context.Context, tenantID, id string) error {
	if _, err := s.GetByTenantAndID(ctx, tenantID, id); err != nil {
		return err
	}
	return s.Disconnect(ctx, id)
}

// RequestPairCodeForTenant requests a pairing code only if the channel belongs to the tenant.
func (s *ChannelService) RequestPairCodeForTenant(ctx context.Context, tenantID, id, phoneNumber string) (*ConnectResult, error) {
	if _, err := s.GetByTenantAndID(ctx, tenantID, id); err != nil {
		return nil, err
	}
	return s.RequestPairCode(ctx, id, phoneNumber)
}

// Update updates a channel
func (s *ChannelService) Update(ctx context.Context, id string, input *UpdateChannelInput) (*entity.Channel, error) {
	channel, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}

	// Environment is immutable after creation (INV-016). A request carrying a
	// different value is rejected loudly rather than silently ignored; the
	// repository additionally omits the column from its UPDATE as a backstop.
	if input.Environment != nil && *input.Environment != "" &&
		*input.Environment != string(channel.Environment) {
		return nil, errors.New(errors.ErrCodeValidation,
			fmt.Sprintf("channel environment is immutable (channel is %q)", channel.Environment)).
			WithDetails(environmentBindingDetails)
	}

	if input.Name != nil {
		channel.Name = *input.Name
	}
	if input.Identifier != nil {
		channel.Identifier = *input.Identifier
	}
	if input.Config != nil {
		// Non-secret keys are replaced wholesale, but sensitive keys follow the
		// same merge rule as Credentials: the API redacts them on read, so an
		// edit form never re-displays them — a blank or redacted incoming secret
		// means "keep the stored one" rather than wipe it.
		merged := make(map[string]string, len(input.Config))
		for k, v := range input.Config {
			// Um formulário aberto antes de uma chave deixar de ser secreta
			// ainda ecoa o marcador; gravá-lo literalmente apagaria o valor.
			if v == entity.RedactedSecret {
				if existing, ok := channel.Config[k]; ok {
					merged[k] = existing
				}
				continue
			}
			merged[k] = v
		}
		for k := range entity.SensitiveConfigKeys {
			incoming, present := merged[k]
			if present && incoming != "" && incoming != entity.RedactedSecret {
				continue // caller supplied a real new secret
			}
			if existing, ok := channel.Config[k]; ok && existing != "" {
				merged[k] = existing // preserve the stored secret
			} else {
				delete(merged, k) // nothing stored and nothing usable incoming
			}
		}
		channel.Config = merged
	}
	if input.Credentials != nil {
		// Merge, not replace: an edit form does not re-display existing secrets,
		// so a blank incoming value means "keep the stored one" rather than wipe
		// it. Non-empty values overwrite; new keys are added.
		if channel.Credentials == nil {
			channel.Credentials = map[string]string{}
		}
		for k, v := range input.Credentials {
			if v == "" {
				continue
			}
			channel.Credentials[k] = v
		}
	}
	if input.WebhookURL != nil {
		channel.WebhookURL = *input.WebhookURL
	}

	// Re-validate the environment/credential binding over the post-merge state
	// so an update cannot cross environments (e.g. swapping a sandbox channel's
	// phone_number_id to a production number, or attaching sandbox-declared
	// credentials to a production channel).
	if err := validateChannelEnvironmentBinding(channel.Environment, channel.Type, channel.Config, channel.Credentials); err != nil {
		return nil, err
	}

	channel.UpdatedAt = time.Now()

	if err := s.repo.Update(ctx, channel); err != nil {
		return nil, err
	}

	s.notifyChannelUpdated(ctx, channel)
	return channel, nil
}

// ReencryptCredentials re-saves every channel of a tenant so its credentials
// are re-encrypted with the current primary key. Used after a key rotation:
// channels are loaded (decrypted via the primary or a previous key) and written
// back (encrypted with the primary key). Returns how many channels were rewritten.
func (s *ChannelService) ReencryptCredentials(ctx context.Context, tenantID string) (int, error) {
	channels, _, err := s.repo.FindByTenant(ctx, tenantID, nil)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, channel := range channels {
		if err := s.repo.Update(ctx, channel); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// Delete deletes a channel
func (s *ChannelService) Delete(ctx context.Context, id string) error {
	// Load first so lifecycle hooks (e.g. outbound sender-cache invalidation)
	// receive the channel identity. If the lookup fails, fall back to a plain
	// delete to preserve the repository's idempotent semantics.
	channel, lookupErr := s.repo.FindByID(ctx, id)
	if err := s.repo.Delete(ctx, id); err != nil {
		return err
	}
	if lookupErr == nil && s.hooks.OnDeleted != nil {
		s.hooks.OnDeleted(ctx, channel)
	}
	return nil
}

// whatsappAdapterConfig monta o mapa que o adapter do WhatsApp recebe.
//
// Copiar a config do canal inteira, em vez de escolher chaves à mão, é o que
// faz as opções da tela valerem. O Initialize do adapter lê ignore_status,
// ignore_groups, always_online, auto_read_messages, reject_call, proxy_* e
// outras — mas o mapa era montado com channel_id, database_path e device_name,
// e só. Nenhuma das demais chegava até lá: marcar "ignorar status" no painel
// gravava no banco e não mudava nada, e stories continuavam entrando como
// mensagem.
func whatsappAdapterConfig(channel *entity.Channel) map[string]string {
	config := make(map[string]string, len(channel.Config)+2)
	for key, value := range channel.Config {
		config[key] = value
	}
	// Derivados daqui, e não do que estiver gravado no canal: o caminho da
	// sessão é do servidor, não do usuário.
	config["channel_id"] = channel.ID
	config["database_path"] = fmt.Sprintf("storages/whatsapp_%s.db", channel.ID)
	return config
}

// UpdateEnabled updates the channel enabled state
func (s *ChannelService) UpdateEnabled(ctx context.Context, id string, enabled bool) (*entity.Channel, error) {
	channel, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if err := s.repo.UpdateEnabled(ctx, id, enabled); err != nil {
		return nil, err
	}

	channel.Enabled = enabled
	channel.UpdatedAt = time.Now()
	// Quem mantém processo vivo por canal (o polling IMAP, por exemplo) precisa
	// saber: sem o aviso, desabilitar não parava a leitura da caixa.
	s.notifyChannelUpdated(ctx, channel)
	return channel, nil
}

// UpdateStatus updates channel status (handles both enabled and connection_status for backwards compatibility)
func (s *ChannelService) UpdateStatus(ctx context.Context, id string, status string) (*entity.Channel, error) {
	// Map string status to enabled state (for backwards compatibility with frontend)
	switch status {
	case "active":
		return s.UpdateEnabled(ctx, id, true)
	case "inactive":
		return s.UpdateEnabled(ctx, id, false)
	default:
		return nil, errors.New(errors.ErrCodeValidation, "invalid status: use 'active' or 'inactive'")
	}
}

// Connect connects a channel
func (s *ChannelService) Connect(ctx context.Context, id string) (*ConnectResult, error) {
	logger.Info("Connect called",
		zap.String("channel_id", id))

	channel, err := s.repo.FindByID(ctx, id)
	if err != nil {
		logger.Error("Failed to find channel", zap.String("channel_id", id), zap.Error(err))
		return nil, err
	}

	if err := s.checkChannelTypeEnabled(channel.Type); err != nil {
		return nil, err
	}

	logger.Info("Channel found",
		zap.String("channel_id", channel.ID),
		zap.String("channel_type", string(channel.Type)),
		zap.String("expected_whatsapp", string(entity.ChannelTypeWhatsApp)),
		zap.String("expected_unofficial", string(entity.ChannelTypeWhatsAppUnofficial)))

	// Handle WhatsApp Unofficial - requires QR code authentication
	if channel.Type == entity.ChannelTypeWhatsApp || channel.Type == entity.ChannelTypeWhatsAppUnofficial {
		logger.Info("Routing to WhatsApp unofficial handler")
		return s.connectWhatsAppUnofficial(ctx, channel)
	}

	logger.Info("Using default connect handler (not WhatsApp)")
	if prepare := s.connectPreparers[channel.Type]; prepare != nil {
		if err := prepare(ctx, channel); err != nil {
			s.logLifecycle(ctx, entity.LogLevelError, channel.TenantID, channel.ID, "Falha ao conectar o canal: "+err.Error())
			return nil, errors.New(errors.ErrCodeValidation, "failed to connect channel: "+err.Error())
		}
		if err := s.repo.Update(ctx, channel); err != nil {
			return nil, err
		}
	}
	// Mark as connected
	channel.ConnectionStatus = entity.ConnectionStatusConnected
	channel.UpdatedAt = time.Now()

	if err := s.repo.UpdateConnectionStatus(ctx, channel.ID, entity.ConnectionStatusConnected); err != nil {
		return nil, err
	}

	s.notifyChannelConnected(ctx, channel)
	return &ConnectResult{
		Channel: channel,
	}, nil
}

// connectWhatsAppUnofficial handles WhatsApp unofficial connection with QR code
func (s *ChannelService) connectWhatsAppUnofficial(ctx context.Context, channel *entity.Channel) (*ConnectResult, error) {
	logger.Info("Connecting WhatsApp channel",
		zap.String("channel_id", channel.ID),
		zap.String("tenant_id", channel.TenantID))

	// Reuse the live session when there is one. `IsLoggedIn` alone is NOT enough: it only means the
	// device is paired (credentials in the store). A paired adapter whose socket dropped — after a
	// restart, a network blip, or a companion being cycled by WhatsApp — would be reported as
	// "already connected", get its status written back as connected, and go on receiving nothing,
	// with reconnect attempts short-circuiting here forever. So: pair + live socket = reuse;
	// pair without socket = reconnect it (no QR needed, the session is stored).
	if s.registry != nil {
		if existingAdapter, err := s.registry.GetAdapterByChannelID(channel.ID); err == nil {
			waAdapter, ok := existingAdapter.(*whatsapp.Adapter)
			if ok && waAdapter.IsLoggedIn() {
				if waAdapter.IsConnected() {
					logger.Info("WhatsApp channel already connected via registry",
						zap.String("channel_id", channel.ID))
					s.logLifecycle(ctx, entity.LogLevelInfo, channel.TenantID, channel.ID, "Canal WhatsApp já conectado (sessão ativa)")
					return s.markChannelConnected(ctx, channel), nil
				}

				logger.Warn("WhatsApp session paired but socket is down; reconnecting",
					zap.String("channel_id", channel.ID))
				s.logLifecycle(ctx, entity.LogLevelWarn, channel.TenantID, channel.ID,
					"Sessão pareada mas desconectada — reconectando")
				if err := waAdapter.Connect(ctx); err != nil || !waAdapter.IsConnected() {
					// Could not revive it: fall through and start a fresh pairing (QR).
					logger.Warn("could not reconnect the stored WhatsApp session; falling back to pairing",
						zap.String("channel_id", channel.ID))
					s.updateChannelConnectionStatus(channel.ID, entity.ConnectionStatusDisconnected)
				} else if !waAdapter.WaitAuthenticated(ctx, whatsappAuthTimeout) {
					// Socket opened but WhatsApp did not accept the session (e.g. 405
					// client outdated). A new pairing would not help while the device
					// is still paired, so report the failure instead of "connected".
					if waAdapter.IsLoggedIn() {
						return nil, s.whatsappAuthFailed(ctx, channel)
					}
					s.updateChannelConnectionStatus(channel.ID, entity.ConnectionStatusDisconnected)
				} else {
					logger.Info("WhatsApp session reconnected without a new pairing",
						zap.String("channel_id", channel.ID))
					s.logLifecycle(ctx, entity.LogLevelInfo, channel.TenantID, channel.ID, "Sessão WhatsApp reconectada")
					return s.markChannelConnected(ctx, channel), nil
				}
			}
		}
	}

	// Create new adapter instance
	adapter := whatsapp.NewAdapter()

	// Configure adapter
	config := whatsappAdapterConfig(channel)

	// Initialize adapter
	if err := adapter.Initialize(config); err != nil {
		logger.Error("Failed to initialize WhatsApp adapter",
			zap.String("channel_id", channel.ID),
			zap.Error(err))
		s.logLifecycle(ctx, entity.LogLevelError, channel.TenantID, channel.ID, "Falha ao inicializar o adapter do WhatsApp: "+err.Error())
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to initialize WhatsApp adapter")
	}

	// Use a background context for WhatsApp connection to keep it alive
	// beyond the HTTP request lifecycle
	bgCtx := context.Background()

	// Connect to WhatsApp servers using background context
	if err := adapter.Connect(bgCtx); err != nil {
		logger.Error("Failed to connect WhatsApp adapter",
			zap.String("channel_id", channel.ID),
			zap.Error(err))
		s.logLifecycle(ctx, entity.LogLevelError, channel.TenantID, channel.ID, "Falha ao conectar aos servidores do WhatsApp: "+err.Error())
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to connect WhatsApp adapter")
	}

	// Set up message handler to publish inbound messages to NATS
	s.setupWhatsAppHandlers(adapter, channel)

	// Check if already logged in (has stored session)
	isLoggedIn := adapter.IsLoggedIn()
	logger.Info("Checking WhatsApp login status",
		zap.String("channel_id", channel.ID),
		zap.Bool("is_logged_in", isLoggedIn))

	if isLoggedIn {
		// Store adapter in registry for future use — also when authentication
		// fails below, so automatic reconnects (and the status handler) keep it.
		if s.registry != nil {
			s.registry.RegisterChannelAdapter(channel.ID, adapter)
		}
		if !adapter.WaitAuthenticated(ctx, whatsappAuthTimeout) {
			return nil, s.whatsappAuthFailed(ctx, channel)
		}

		logger.Info("WhatsApp channel reconnected with stored session",
			zap.String("channel_id", channel.ID))
		s.logLifecycle(ctx, entity.LogLevelInfo, channel.TenantID, channel.ID, "Canal WhatsApp reconectado com sessão armazenada")
		channel.ConnectionStatus = entity.ConnectionStatusConnected
		channel.UpdatedAt = time.Now()
		s.repo.UpdateConnectionStatus(ctx, channel.ID, entity.ConnectionStatusConnected)

		s.notifyChannelConnected(ctx, channel)
		return &ConnectResult{
			Channel: channel,
		}, nil
	}

	// Start QR code login process using background context
	// This ensures the connection stays alive after the HTTP request completes
	logger.Info("Starting WhatsApp QR code login",
		zap.String("channel_id", channel.ID))
	qrChan, err := adapter.Login(bgCtx)
	if err != nil {
		logger.Error("Failed to start WhatsApp login",
			zap.String("channel_id", channel.ID),
			zap.Error(err))
		s.logLifecycle(ctx, entity.LogLevelError, channel.TenantID, channel.ID, "Falha ao iniciar o login do WhatsApp: "+err.Error())
		adapter.Disconnect(bgCtx)
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to start WhatsApp login")
	}

	// Wait for first QR code with timeout
	select {
	case qrEvent, ok := <-qrChan:
		if !ok {
			logger.Error("QR code channel closed unexpectedly",
				zap.String("channel_id", channel.ID))
			s.logLifecycle(ctx, entity.LogLevelError, channel.TenantID, channel.ID, "Canal do QR code fechou inesperadamente durante o login")
			return nil, errors.New(errors.ErrCodeInternal, "QR code channel closed unexpectedly")
		}

		// Passkey-locked account ("Shortcake"): there is no QR to show. Surface the
		// WebAuthn challenge so the owner can sign it in their browser (Linktor
		// passkey extension); the assertion comes back via SubmitPasskeyResponse.
		if qrEvent.PasskeyChallenge != nil {
			challengeJSON, err := json.Marshal(qrEvent.PasskeyChallenge)
			if err != nil {
				adapter.Disconnect(bgCtx)
				return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal passkey challenge")
			}
			logger.Info("WhatsApp account requires passkey linking",
				zap.String("channel_id", channel.ID))
			s.logLifecycle(ctx, entity.LogLevelInfo, channel.TenantID, channel.ID, "Conta exige passkey — aguardando assinatura do dono no navegador")

			channel.ConnectionStatus = entity.ConnectionStatusConnecting
			channel.UpdatedAt = time.Now()
			s.repo.UpdateConnectionStatus(ctx, channel.ID, entity.ConnectionStatusConnecting)
			if s.registry != nil {
				s.registry.RegisterChannelAdapter(channel.ID, adapter)
			}
			go s.monitorWhatsAppLoginStatus(channel.ID, adapter, qrChan)

			return &ConnectResult{
				Channel:          channel,
				PasskeyRequired:  true,
				PasskeyChallenge: challengeJSON,
			}, nil
		}

		logger.Info("QR code generated for WhatsApp login",
			zap.String("channel_id", channel.ID),
			zap.Time("expires_at", qrEvent.ExpiresAt))
		s.logLifecycle(ctx, entity.LogLevelInfo, channel.TenantID, channel.ID, "QR code gerado — aguardando leitura no aplicativo do WhatsApp")

		// Update channel status to connecting
		channel.ConnectionStatus = entity.ConnectionStatusConnecting
		channel.UpdatedAt = time.Now()
		s.repo.UpdateConnectionStatus(ctx, channel.ID, entity.ConnectionStatusConnecting)

		// Store adapter in registry for future QR code refresh and connection handling
		if s.registry != nil {
			s.registry.RegisterChannelAdapter(channel.ID, adapter)
		}

		// Start goroutine to monitor login success and update channel status
		go s.monitorWhatsAppLoginStatus(channel.ID, adapter, qrChan)

		// Calculate expiry time in seconds
		expiresIn := int(time.Until(qrEvent.ExpiresAt).Seconds())
		if expiresIn < 0 {
			expiresIn = 60 // Default 60 seconds if already expired
		}

		return &ConnectResult{
			Channel:   channel,
			QRCode:    qrEvent.Code,
			ExpiresIn: expiresIn,
		}, nil

	case <-time.After(30 * time.Second):
		logger.Warn("Timeout waiting for WhatsApp QR code",
			zap.String("channel_id", channel.ID))
		s.logLifecycle(ctx, entity.LogLevelWarn, channel.TenantID, channel.ID, "Tempo esgotado aguardando o QR code do WhatsApp")
		adapter.Disconnect(bgCtx)
		return nil, errors.New(errors.ErrCodeTimeout, "timeout waiting for QR code")

	case <-ctx.Done():
		logger.Warn("Context cancelled during WhatsApp connection",
			zap.String("channel_id", channel.ID))
		// Don't disconnect - the background context keeps the connection alive
		// Just return the error for this request
		return nil, ctx.Err()
	}
}

// DeviceContact is one entry of a paired device's address book.
//
// Phone empty means the number is unknown: WhatsApp addressed the contact only
// by LID and the LID→PN mapping is not in the device store. It is a real
// outcome, not a missing field — a caller matching these against its own
// records must keep "no phone" apart from "no match", or a resolution failure
// reads as the contact simply not being theirs.
type DeviceContact struct {
	JID          string `json:"jid"`
	Phone        string `json:"phone,omitempty"`
	FullName     string `json:"fullName,omitempty"`
	PushName     string `json:"pushName,omitempty"`
	BusinessName string `json:"businessName,omitempty"`
}

// ListDeviceContacts returns the address book of the device paired to a
// WhatsApp channel.
//
// On a company handset the saved contacts are corporate data, and they are
// where the number that actually gets answered tends to live when the CRM is
// stale. Reading them out is also what stops that knowledge from leaving with
// whoever carries the phone.
//
// Requires a live session: the address book lives in the whatsmeow store of the
// running client, and a channel that is not connected has nothing to read.
func (s *ChannelService) ListDeviceContacts(
	ctx context.Context, tenantID, channelID string,
) ([]DeviceContact, error) {

	channel, err := s.repo.FindByID(ctx, channelID)
	if err != nil {
		return nil, err
	}
	if channel == nil || channel.TenantID != tenantID {
		return nil, errors.New(errors.ErrCodeNotFound, "channel not found")
	}
	if s.registry == nil {
		return nil, errors.New(errors.ErrCodeInternal, "channel registry not configured")
	}

	pluginAdapter, err := s.registry.GetAdapterByChannelID(channelID)
	if err != nil || pluginAdapter == nil {
		return nil, errors.New(errors.ErrCodeConflict,
			"no live WhatsApp session for this channel; start the connection again")
	}
	waAdapter, ok := pluginAdapter.(*whatsapp.Adapter)
	if !ok {
		return nil, errors.New(errors.ErrCodeConflict, "channel is not a WhatsApp session")
	}

	stored, err := waAdapter.GetAllContacts(ctx)
	if err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to read device contacts")
	}

	contacts := make([]DeviceContact, 0, len(stored))
	withoutPhone := 0
	for _, c := range stored {
		if c.Phone == "" {
			withoutPhone++
		}
		contacts = append(contacts, DeviceContact{
			JID:          c.JID.String(),
			Phone:        c.Phone,
			FullName:     c.FullName,
			PushName:     c.PushName,
			BusinessName: c.BusinessName,
		})
	}

	// How much of the address book is LID-only is the number that decides
	// whether an import can be trusted. Logging it here means nobody has to
	// discover it by finding half the contacts unmatched downstream.
	logger.Info("Read device address book",
		zap.String("channel_id", channelID),
		zap.Int("contacts", len(contacts)),
		zap.Int("without_phone", withoutPhone))

	return contacts, nil
}

// SubmitPasskeyResponse completes passkey-based linking for a WhatsApp channel.
// It forwards the WebAuthn assertion (the owner signed the challenge from
// ConnectResult.PasskeyChallenge in their browser via the Linktor passkey
// extension) to the live whatsmeow session registered for this channel. On
// success the normal connection handler flips the channel to connected.
func (s *ChannelService) SubmitPasskeyResponse(ctx context.Context, tenantID, channelID string, assertion []byte) error {
	channel, err := s.repo.FindByID(ctx, channelID)
	if err != nil {
		return err
	}
	if channel == nil || channel.TenantID != tenantID {
		return errors.New(errors.ErrCodeNotFound, "channel not found")
	}
	if s.registry == nil {
		return errors.New(errors.ErrCodeInternal, "channel registry not configured")
	}
	pluginAdapter, err := s.registry.GetAdapterByChannelID(channelID)
	if err != nil || pluginAdapter == nil {
		return errors.New(errors.ErrCodeConflict, "no live WhatsApp session for this channel; start the connection again")
	}
	waAdapter, ok := pluginAdapter.(*whatsapp.Adapter)
	if !ok {
		return errors.New(errors.ErrCodeConflict, "channel is not a WhatsApp session")
	}
	if err := waAdapter.SubmitPasskeyResponse(ctx, assertion); err != nil {
		s.logLifecycle(ctx, entity.LogLevelError, channel.TenantID, channel.ID, "Falha ao enviar a assinatura de passkey: "+err.Error())
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to submit passkey response")
	}
	s.logLifecycle(ctx, entity.LogLevelInfo, channel.TenantID, channel.ID, "Assinatura de passkey enviada — concluindo o vínculo")
	return nil
}

// monitorWhatsAppLoginStatus monitors the QR channel for login success
// and updates the channel status accordingly
func (s *ChannelService) monitorWhatsAppLoginStatus(channelID string, adapter *whatsapp.Adapter, qrChan <-chan whatsapp.QRCodeEvent) {
	// Each connect supersedes the previous attempt. A stale monitor (whose QR expired) must never
	// demote a channel that a newer pairing already brought online — that is what silently knocked
	// a freshly connected channel offline, sending its inbound messages to the DLQ.
	epoch := s.nextLoginEpoch(channelID)

	logger.Info("Started monitoring WhatsApp login status",
		zap.String("channel_id", channelID))

	// Monitor for up to 5 minutes (multiple QR codes may be generated)
	timeout := time.After(5 * time.Minute)

	for {
		select {
		case _, ok := <-qrChan:
			if !ok {
				// Channel closed - check if login was successful
				if adapter.IsLoggedIn() {
					logger.Info("WhatsApp login successful",
						zap.String("channel_id", channelID))
					// A pairing that completed is the newest fact about the channel, whichever
					// attempt it came from (an older QR, or a pair code requested on the adapter
					// registered at the time). Claim the epoch so every attempt still pending
					// becomes superseded — otherwise the last QR shown, never scanned, expires a
					// couple of minutes later and demotes the live session to disconnected.
					s.claimLoginEpoch(channelID)
					// Route sends/reconnects through the session that actually paired, not the
					// unpaired adapter of a later attempt.
					if s.registry != nil {
						s.registry.RegisterChannelAdapter(channelID, adapter)
					}
					// The number is only known after the scan — persist it now.
					s.recordPairedNumber(channelID, adapter)
					s.updateChannelConnectionStatus(channelID, entity.ConnectionStatusConnected)
				} else if s.liveSessionElsewhere(channelID, adapter) {
					logger.Info("WhatsApp login attempt ended, but another session of the channel is live; leaving channel status untouched",
						zap.String("channel_id", channelID))
				} else if s.isCurrentLoginEpoch(channelID, epoch) {
					logger.Warn("WhatsApp login failed or timed out",
						zap.String("channel_id", channelID))
					s.updateChannelConnectionStatus(channelID, entity.ConnectionStatusDisconnected)
				} else {
					logger.Info("Superseded WhatsApp login attempt ended; leaving channel status untouched",
						zap.String("channel_id", channelID))
				}
				return
			}
			// New QR code event - just log it, frontend should poll for updates
			logger.Debug("New QR code event received",
				zap.String("channel_id", channelID))

		case <-timeout:
			if !s.isCurrentLoginEpoch(channelID, epoch) {
				logger.Info("Superseded WhatsApp login monitor timed out; leaving channel status untouched",
					zap.String("channel_id", channelID))
				return
			}
			logger.Warn("WhatsApp login monitoring timed out",
				zap.String("channel_id", channelID))
			if !adapter.IsLoggedIn() && !s.liveSessionElsewhere(channelID, adapter) {
				s.updateChannelConnectionStatus(channelID, entity.ConnectionStatusDisconnected)
				adapter.Disconnect(context.Background())
			}
			return
		}
	}
}

// markChannelConnected persists the connected status, notifies listeners and returns the result
// shared by the "already live" and "reconnected" paths of connectWhatsAppUnofficial.
// whatsappAuthTimeout bounds how long a connect waits for WhatsApp to accept a
// stored session before reporting failure.
const whatsappAuthTimeout = 15 * time.Second

// whatsappAuthFailed marks a paired channel whose session WhatsApp did not
// accept as disconnected, records why in the channel log and returns the error
// for the caller. When the WhatsApp Web client version was refused (405) the
// message says so — that is the case the admin cannot fix by re-pairing.
func (s *ChannelService) whatsappAuthFailed(ctx context.Context, channel *entity.Channel) error {
	msg := "O WhatsApp não confirmou a sessão em 15s — o canal segue tentando reconectar"
	if v := whatsapp.GetVersionStatus(); v.Status == whatsapp.VersionStatusOutdated {
		msg = "O WhatsApp recusou a versão do cliente (" + v.Current + ", erro 405). Não é preciso parear de novo: o Linktor busca a versão nova e reconecta sozinho; se persistir, é preciso atualizar o Linktor. Veja Observabilidade."
	}
	logger.Warn("WhatsApp session not authenticated",
		zap.String("channel_id", channel.ID),
		zap.String("detail", msg))
	s.logLifecycle(ctx, entity.LogLevelError, channel.TenantID, channel.ID, msg)
	channel.ConnectionStatus = entity.ConnectionStatusDisconnected
	channel.UpdatedAt = time.Now()
	s.updateChannelConnectionStatus(channel.ID, entity.ConnectionStatusDisconnected)
	return errors.New(errors.ErrCodeChannelDisconnected, msg)
}

func (s *ChannelService) markChannelConnected(ctx context.Context, channel *entity.Channel) *ConnectResult {
	channel.ConnectionStatus = entity.ConnectionStatusConnected
	channel.UpdatedAt = time.Now()
	s.repo.UpdateConnectionStatus(ctx, channel.ID, entity.ConnectionStatusConnected)
	s.notifyChannelConnected(ctx, channel)
	return &ConnectResult{Channel: channel}
}

// recordPairedNumber stores the WhatsApp number on the channel once pairing completes.
//
// The number is only known after the QR is scanned, so this is the first chance to persist it —
// which is why channels paired by QR used to carry an empty identifier (invisible in the API/UI).
//
// It deliberately does NOT reject a number already used by another channel: WhatsApp multi-device
// allows up to 4 linked devices, so running two channels off the same number is a supported setup
// and both receive the inbound fan-out.
func (s *ChannelService) recordPairedNumber(channelID string, adapter *whatsapp.Adapter) {
	info := adapter.GetDeviceInfo()
	if info == nil {
		return
	}
	number := strings.TrimSpace(info.PhoneNumber)
	if number == "" {
		number = strings.TrimSpace(info.JID)
	}
	if number == "" {
		return
	}

	ctx := context.Background()
	channel, err := s.repo.FindByID(ctx, channelID)
	if err != nil || channel == nil || channel.Identifier == number {
		return
	}
	channel.Identifier = number
	if err := s.repo.Update(ctx, channel); err != nil {
		logger.Warn("could not record the paired number on the channel: "+err.Error(),
			zap.String("channel_id", channelID))
	}
}

// nextLoginEpoch marks the start of a new login attempt for a channel and returns its epoch.
// Each POST /connect supersedes the previous attempt; the epoch lets a monitor tell whether it is
// still the current one before it touches the channel status.
func (s *ChannelService) nextLoginEpoch(channelID string) uint64 {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if s.loginEpochs == nil {
		s.loginEpochs = make(map[string]uint64)
	}
	s.loginEpochs[channelID]++
	return s.loginEpochs[channelID]
}

// claimLoginEpoch records a completed pairing as the newest login event for the channel, making
// every attempt started before it superseded.
func (s *ChannelService) claimLoginEpoch(channelID string) {
	s.nextLoginEpoch(channelID)
}

// liveSessionElsewhere reports whether the channel has a paired, connected WhatsApp session in an
// adapter other than the one whose login attempt just ended. A failed attempt must not demote it.
func (s *ChannelService) liveSessionElsewhere(channelID string, attempt *whatsapp.Adapter) bool {
	if s.registry == nil {
		return false
	}
	registered, err := s.registry.GetAdapterByChannelID(channelID)
	if err != nil || registered == nil {
		return false
	}
	live, ok := registered.(*whatsapp.Adapter)
	if !ok || live == attempt {
		return false
	}
	return live.IsLoggedIn() && live.IsConnected()
}

// isCurrentLoginEpoch reports whether epoch is still the newest login attempt for the channel.
func (s *ChannelService) isCurrentLoginEpoch(channelID string, epoch uint64) bool {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	return s.loginEpochs[channelID] == epoch
}

// GenerateBridgeToken generates (or rotates) the bridge token for a channel
// and stores it encrypted in its credentials. Returns the plaintext token once:
// the bridge agent configures with it and the gateway validates it at connect.
func (s *ChannelService) GenerateBridgeToken(ctx context.Context, tenantID, channelID string) (string, error) {
	if _, err := s.GetByTenantAndID(ctx, tenantID, channelID); err != nil {
		return "", err
	}
	token, err := randomBridgeToken()
	if err != nil {
		return "", err
	}
	channel, err := s.repo.FindByID(ctx, channelID)
	if err != nil {
		return "", err
	}
	if channel.Credentials == nil {
		channel.Credentials = map[string]string{}
	}
	channel.Credentials["bridge_token"] = token
	channel.UpdatedAt = time.Now()
	if err := s.repo.Update(ctx, channel); err != nil {
		return "", err
	}
	return token, nil
}

func randomBridgeToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// UpdateBridgeConnectionStatus reflects a bridge's reported connection state
// onto the channel, reusing the same status/notify path as QR pairing. It is
// called by the gateway WS handler when a bridge connects or disconnects.
func (s *ChannelService) UpdateBridgeConnectionStatus(ctx context.Context, channelID string, status entity.ConnectionStatus) error {
	s.updateChannelConnectionStatus(channelID, status)
	return nil
}

// updateChannelConnectionStatus updates only the connection status in the database
func (s *ChannelService) updateChannelConnectionStatus(channelID string, status entity.ConnectionStatus) {
	ctx := context.Background()
	if err := s.repo.UpdateConnectionStatus(ctx, channelID, status); err != nil {
		logger.Error("Failed to update channel connection status",
			zap.String("channel_id", channelID),
			zap.String("status", string(status)),
			zap.Error(err))
	} else {
		logger.Info("Channel connection status updated",
			zap.String("channel_id", channelID),
			zap.String("connection_status", string(status)))
	}

	channel, err := s.repo.FindByID(ctx, channelID)
	if err != nil {
		logger.Warn("Failed to load channel after connection status update",
			zap.String("channel_id", channelID),
			zap.Error(err))
		return
	}
	channel.ConnectionStatus = status
	if status == entity.ConnectionStatusConnected {
		s.notifyChannelConnected(ctx, channel)
	} else if status == entity.ConnectionStatusDisconnected {
		s.notifyChannelDisconnected(ctx, channel)
	}
}

// publishWhatsAppInbound publica no NATS uma mensagem (ou chamada) recebida
// pela sessão WhatsApp embutida.
func (s *ChannelService) publishWhatsAppInbound(ctx context.Context, channel *entity.Channel, msg *plugin.InboundMessage) error {
	if s.producer == nil {
		logger.Warn("No NATS producer configured, skipping message",
			zap.String("channel_id", channel.ID))
		return nil // No producer configured, skip
	}

	var attachments []nats.AttachmentData
	for _, att := range msg.Attachments {
		attachments = append(attachments, nats.AttachmentData{
			Type:     att.Type,
			URL:      att.URL,
			Filename: att.Filename,
			MimeType: att.MimeType,
			// O tamanho sobrevive mesmo se os bytes forem descartados abaixo.
			SizeBytes: att.SizeBytes,
			Metadata:  att.Metadata,
		})
	}

	// Build inbound message for NATS
	inbound := &nats.InboundMessage{
		ID:          msg.ID,
		TenantID:    channel.TenantID,
		ChannelID:   channel.ID,
		ChannelType: string(channel.Type),
		ExternalID:  msg.ExternalID,
		ContentType: string(msg.ContentType),
		Content:     msg.Content,
		Metadata:    msg.Metadata,
		Attachments: attachments,
		Timestamp:   msg.Timestamp,
	}

	// Add sender info to metadata
	if inbound.Metadata == nil {
		inbound.Metadata = make(map[string]string)
	}
	inbound.Metadata["sender_id"] = msg.SenderID
	inbound.Metadata["sender_name"] = msg.SenderName

	// A mídia chega em base64: fora da mensagem antes de publicar, senão o NATS
	// recusa o payload e a mensagem inteira se perde.
	if s.rehost != nil && len(inbound.Attachments) > 0 {
		rehostCtx, cancel := context.WithTimeout(ctx, rehostTimeout)
		s.rehost(rehostCtx, inbound)
		cancel()
	}
	if dropped := nats.TrimInlineAttachments(inbound.Attachments, maxInlineBytes); len(dropped) > 0 {
		logger.Warn("WhatsApp media too large for the queue and not stored; delivering the message without the bytes",
			zap.String("channel_id", channel.ID),
			zap.String("message_id", msg.ID),
			zap.Int("attachments", len(dropped)))
	}

	// Publish to NATS
	if err := s.producer.PublishInbound(ctx, inbound); err != nil {
		logger.Error("Failed to publish WhatsApp message to NATS",
			zap.String("channel_id", channel.ID),
			zap.String("message_id", msg.ID),
			zap.Error(err))
		return err
	}
	return nil
}

// handleWhatsAppCallSignal entrega um sinal de chamada da sessão embutida ao
// registro de chamadas. A recusa vai pelo whatsmeow, endereçada a quem
// sinalizou.
func (s *ChannelService) handleWhatsAppCallSignal(ctx context.Context, adapter *whatsapp.Adapter, channel *entity.Channel, evt whatsapp.CallSignalEvent) {
	if s.calls == nil {
		return
	}
	if evt.Message == nil {
		s.calls.Signal(evt.CallID, evt.Signal, evt.At)
		return
	}
	err := s.calls.Offer(ctx, callsignal.Offer{
		ChannelID: channel.ID,
		CallID:    evt.CallID,
		Publish: func(ctx context.Context) error {
			return s.publishWhatsAppInbound(ctx, channel, evt.Message)
		},
		Reject: func(ctx context.Context) error {
			err := adapter.RejectCallFrom(ctx, evt.SignaledBy, evt.CallID)
			if stderrors.Is(err, whatsapp.ErrClientNotReady) {
				return fmt.Errorf("%w: %v", callsignal.ErrDeviceOffline, err)
			}
			return err
		},
	})
	if err != nil {
		logger.Warn("WhatsApp call not recorded",
			zap.String("channel_id", channel.ID),
			zap.String("call_id", evt.CallID),
			zap.Error(err))
	}
}

// publishWhatsAppStatus publishes a delivery receipt. The id in it is the
// WhatsApp one, so it goes in ExternalID; MessageID is the Linktor UUID.
func (s *ChannelService) publishWhatsAppStatus(ctx context.Context, channel *entity.Channel, status *plugin.StatusCallback) error {
	logger.Debug("WhatsApp message status update",
		zap.String("channel_id", channel.ID),
		zap.String("message_id", status.MessageID),
		zap.String("status", string(status.Status)))

	if s.producer == nil {
		return nil
	}

	// Build status update for NATS
	statusUpdate := &nats.StatusUpdate{
		ExternalID:  status.ExternalID,
		ChannelType: string(channel.Type),
		Status:      string(status.Status),
		Timestamp:   status.Timestamp,
	}

	if status.ErrorMessage != "" {
		statusUpdate.ErrorMessage = status.ErrorMessage
		logger.Warn("WhatsApp message delivery failed",
			zap.String("channel_id", channel.ID),
			zap.String("message_id", status.MessageID),
			zap.String("error", status.ErrorMessage))
	}

	if err := s.producer.PublishStatusUpdate(ctx, statusUpdate); err != nil {
		logger.Error("Failed to publish status update to NATS",
			zap.String("channel_id", channel.ID),
			zap.String("message_id", status.MessageID),
			zap.Error(err))
		return err
	}
	return nil
}

// setupWhatsAppHandlers configures message and status handlers for WhatsApp adapter
func (s *ChannelService) setupWhatsAppHandlers(adapter *whatsapp.Adapter, channel *entity.Channel) {
	// Set message handler - called when a message is received from WhatsApp
	adapter.SetMessageHandler(func(ctx context.Context, msg *plugin.InboundMessage) error {
		logger.Debug("WhatsApp message received",
			zap.String("channel_id", channel.ID),
			zap.String("message_id", msg.ID),
			zap.String("sender_id", msg.SenderID),
			zap.String("content_type", string(msg.ContentType)))
		return s.publishWhatsAppInbound(ctx, channel, msg)
	})

	// Chamadas: a oferta vira mensagem pelo mesmo caminho das mensagens e o
	// registro compartilhado com o bridge guarda o desfecho e a recusa.
	adapter.SetCallSignalHandler(func(ctx context.Context, evt whatsapp.CallSignalEvent) {
		s.handleWhatsAppCallSignal(ctx, adapter, channel, evt)
	})

	// Set status handler - called when message status updates (delivered, read, etc.)
	adapter.SetStatusHandler(func(ctx context.Context, status *plugin.StatusCallback) error {
		return s.publishWhatsAppStatus(ctx, channel, status)
	})

	// Set connection handler - called when connection state changes (login success, disconnect, etc.)
	adapter.SetConnectionHandler(func(ctx context.Context, connected bool, reason string) error {
		if connected {
			logger.Info("WhatsApp channel connected",
				zap.String("channel_id", channel.ID),
				zap.String("reason", reason))
			s.logLifecycle(ctx, entity.LogLevelInfo, channel.TenantID, channel.ID, "Canal WhatsApp conectado"+reasonSuffix(reason))
		} else {
			logger.Warn("WhatsApp channel disconnected",
				zap.String("channel_id", channel.ID),
				zap.String("reason", reason))
			if reason == whatsapp.ReasonClientOutdated {
				s.logLifecycle(ctx, entity.LogLevelError, channel.TenantID, channel.ID,
					"Canal WhatsApp desconectado: o WhatsApp recusou a versão do cliente ("+whatsapp.GetVersionStatus().Current+", erro 405)")
			} else {
				s.logLifecycle(ctx, entity.LogLevelWarn, channel.TenantID, channel.ID, "Canal WhatsApp desconectado"+reasonSuffix(reason))
			}
		}

		// Update channel connection status in database
		var newStatus entity.ConnectionStatus
		if connected {
			newStatus = entity.ConnectionStatusConnected
		} else {
			newStatus = entity.ConnectionStatusDisconnected
		}

		if err := s.repo.UpdateConnectionStatus(ctx, channel.ID, newStatus); err != nil {
			logger.Error("Failed to update channel connection status",
				zap.String("channel_id", channel.ID),
				zap.Error(err))
			return err
		}
		channel.ConnectionStatus = newStatus
		if connected {
			s.notifyChannelConnected(ctx, channel)
		} else {
			s.notifyChannelDisconnected(ctx, channel)
		}

		// Optionally publish connection event to NATS
		if s.producer != nil {
			event := &nats.Event{
				Type:      "channel.connection",
				TenantID:  channel.TenantID,
				Timestamp: time.Now(),
				Payload: map[string]interface{}{
					"channel_id": channel.ID,
					"connected":  connected,
					"reason":     reason,
				},
			}
			if err := s.producer.PublishEvent(ctx, event); err != nil {
				logger.Error("Failed to publish connection event to NATS",
					zap.String("channel_id", channel.ID),
					zap.Error(err))
				return err
			}
		}

		return nil
	})
}

// Disconnect disconnects a channel
func (s *ChannelService) Disconnect(ctx context.Context, id string) error {
	logger.Info("Disconnecting channel", zap.String("channel_id", id))

	channel, err := s.repo.FindByID(ctx, id)
	if err != nil {
		logger.Error("Failed to find channel for disconnect",
			zap.String("channel_id", id),
			zap.Error(err))
		return err
	}

	// Disconnect adapter from registry if exists
	if s.registry != nil {
		if err := s.registry.DisconnectChannel(ctx, id); err != nil {
			logger.Warn("Failed to disconnect adapter from registry",
				zap.String("channel_id", id),
				zap.Error(err))
		}
	}

	// Update connection status to disconnected
	if err := s.repo.UpdateConnectionStatus(ctx, id, entity.ConnectionStatusDisconnected); err != nil {
		logger.Error("Failed to update channel connection status after disconnect",
			zap.String("channel_id", id),
			zap.Error(err))
		return err
	}

	channel.ConnectionStatus = entity.ConnectionStatusDisconnected
	channel.UpdatedAt = time.Now()

	s.notifyChannelDisconnected(ctx, channel)
	logger.Info("Channel disconnected successfully", zap.String("channel_id", id))
	return nil
}

// whatsAppReconnectTimeout limita quanto tempo o boot espera por UM canal antes
// de seguir para o próximo. Reconexão é melhor-esforço; travar aqui já custou
// uma indisponibilidade completa da API em produção.
const whatsAppReconnectTimeout = 30 * time.Second

// ReconnectWhatsAppChannels reconnects all WhatsApp channels that have stored sessions
// This should be called on server startup to restore connections
func (s *ChannelService) ReconnectWhatsAppChannels(ctx context.Context) (int, error) {
	logger.Info("Starting WhatsApp channels reconnection")

	// Find all WhatsApp channels across all tenants
	channels, err := s.repo.FindByTypes(ctx, []entity.ChannelType{
		entity.ChannelTypeWhatsApp,
		entity.ChannelTypeWhatsAppUnofficial,
	})
	if err != nil {
		logger.Error("Failed to find WhatsApp channels for reconnection", zap.Error(err))
		return 0, err
	}

	logger.Info("Found WhatsApp channels to reconnect", zap.Int("count", len(channels)))

	reconnected := 0
	for _, channel := range channels {
		// Cada canal roda isolado, com prazo próprio. Um canal que trava não
		// pode impedir os seguintes de reconectar: em produção, um único canal
		// com sessão inválida ficou preso num lock dentro do Disconnect e o
		// laço nunca avançou. O goroutine que ficar para trás é abandonado —
		// desperdiça memória, mas não sequestra os demais canais.
		done := make(chan error, 1)
		go func(ch *entity.Channel) {
			done <- s.reconnectWhatsAppChannel(ctx, ch)
		}(channel)

		select {
		case err := <-done:
			if err != nil {
				logger.Warn("Failed to reconnect WhatsApp channel",
					zap.String("channel_id", channel.ID),
					zap.String("tenant_id", channel.TenantID),
					zap.Error(err))
				continue
			}
			reconnected++
		case <-time.After(whatsAppReconnectTimeout):
			logger.Warn("Timeout reconnecting WhatsApp channel, moving on",
				zap.String("channel_id", channel.ID),
				zap.String("tenant_id", channel.TenantID),
				zap.Duration("timeout", whatsAppReconnectTimeout))
		case <-ctx.Done():
			logger.Warn("Reconnection cancelled",
				zap.String("channel_id", channel.ID),
				zap.Error(ctx.Err()))
			return reconnected, nil
		}
	}

	return reconnected, nil
}

// RequestPairCode requests a pair code for WhatsApp authentication (alternative to QR code)
func (s *ChannelService) RequestPairCode(ctx context.Context, id string, phoneNumber string) (*ConnectResult, error) {
	logger.Info("Requesting WhatsApp pair code",
		zap.String("channel_id", id),
		zap.String("phone_number", phoneNumber))

	channel, err := s.repo.FindByID(ctx, id)
	if err != nil {
		logger.Error("Failed to find channel for pair code",
			zap.String("channel_id", id),
			zap.Error(err))
		return nil, err
	}

	// Only WhatsApp unofficial supports pair code
	if channel.Type != entity.ChannelTypeWhatsApp && channel.Type != entity.ChannelTypeWhatsAppUnofficial {
		logger.Warn("Pair code requested for non-WhatsApp channel",
			zap.String("channel_id", id),
			zap.String("channel_type", string(channel.Type)))
		return nil, errors.New(errors.ErrCodeValidation, "pair code is only available for WhatsApp channels")
	}

	// Check if adapter already exists in registry
	if s.registry != nil {
		if existingAdapter, err := s.registry.GetAdapterByChannelID(channel.ID); err == nil {
			waAdapter, ok := existingAdapter.(*whatsapp.Adapter)
			if ok {
				logger.Info("Using existing adapter for pair code",
					zap.String("channel_id", channel.ID))
				// Use existing adapter for pair code
				pairResp, err := waAdapter.LoginWithPairCode(ctx, phoneNumber)
				if err != nil {
					logger.Error("Failed to request pair code with existing adapter",
						zap.String("channel_id", channel.ID),
						zap.Error(err))
					return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to request pair code")
				}

				expiresIn := int(time.Until(pairResp.ExpiresAt).Seconds())
				if expiresIn < 0 {
					expiresIn = 300 // Default 5 minutes if already expired
				}

				logger.Info("Pair code generated successfully",
					zap.String("channel_id", channel.ID),
					zap.Int("expires_in", expiresIn))

				channel.ConnectionStatus = entity.ConnectionStatusConnecting
				channel.UpdatedAt = time.Now()
				s.repo.UpdateConnectionStatus(ctx, channel.ID, entity.ConnectionStatusConnecting)

				return &ConnectResult{
					Channel:   channel,
					PairCode:  pairResp.Code,
					ExpiresIn: expiresIn,
				}, nil
			}
		}
	}

	// Create new adapter instance
	adapter := whatsapp.NewAdapter()

	config := whatsappAdapterConfig(channel)

	// Initialize adapter
	if err := adapter.Initialize(config); err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to initialize WhatsApp adapter")
	}

	// Connect to WhatsApp servers
	if err := adapter.Connect(ctx); err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to connect WhatsApp adapter")
	}

	// Set up message handlers
	s.setupWhatsAppHandlers(adapter, channel)

	// Request pair code
	pairResp, err := adapter.LoginWithPairCode(ctx, phoneNumber)
	if err != nil {
		adapter.Disconnect(ctx)
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to request pair code")
	}

	// Update channel connection status
	channel.ConnectionStatus = entity.ConnectionStatusConnecting
	channel.UpdatedAt = time.Now()
	s.repo.UpdateConnectionStatus(ctx, channel.ID, entity.ConnectionStatusConnecting)

	// Register adapter in registry
	if s.registry != nil {
		s.registry.RegisterChannelAdapter(channel.ID, adapter)
	}

	// Calculate expires in seconds
	expiresIn := int(time.Until(pairResp.ExpiresAt).Seconds())
	if expiresIn < 0 {
		expiresIn = 300 // Default 5 minutes if already expired
	}

	logger.Info("Pair code generated successfully",
		zap.String("channel_id", channel.ID),
		zap.Int("expires_in", expiresIn))

	return &ConnectResult{
		Channel:   channel,
		PairCode:  pairResp.Code,
		ExpiresIn: expiresIn,
	}, nil
}

// reconnectWhatsAppChannel attempts to reconnect a single WhatsApp channel
func (s *ChannelService) reconnectWhatsAppChannel(ctx context.Context, channel *entity.Channel) error {
	logger.Info("Attempting to reconnect WhatsApp channel",
		zap.String("channel_id", channel.ID),
		zap.String("tenant_id", channel.TenantID))

	// Create adapter instance
	adapter := whatsapp.NewAdapter()

	config := whatsappAdapterConfig(channel)

	// Initialize adapter
	if err := adapter.Initialize(config); err != nil {
		logger.Error("Failed to initialize adapter during reconnect",
			zap.String("channel_id", channel.ID),
			zap.Error(err))
		return err
	}

	// Connect to WhatsApp servers
	if err := adapter.Connect(ctx); err != nil {
		logger.Error("Failed to connect adapter during reconnect",
			zap.String("channel_id", channel.ID),
			zap.Error(err))
		return err
	}

	// Set up handlers
	s.setupWhatsAppHandlers(adapter, channel)

	// Check if session is still valid
	if !adapter.IsLoggedIn() {
		// No valid session, disconnect and mark as disconnected
		logger.Info("No valid WhatsApp session found, marking as disconnected",
			zap.String("channel_id", channel.ID))
		adapter.Disconnect(ctx)
		channel.ConnectionStatus = entity.ConnectionStatusDisconnected
		channel.UpdatedAt = time.Now()
		s.repo.UpdateConnectionStatus(ctx, channel.ID, entity.ConnectionStatusDisconnected)
		return nil
	}

	// Register adapter in registry (also when authentication fails below:
	// automatic reconnects keep running and the status handler flips the
	// channel to connected once WhatsApp accepts the session).
	if s.registry != nil {
		s.registry.RegisterChannelAdapter(channel.ID, adapter)
	}
	if !adapter.WaitAuthenticated(ctx, whatsappAuthTimeout) {
		_ = s.whatsappAuthFailed(ctx, channel)
		return nil
	}

	// Session is valid, mark as connected
	logger.Info("WhatsApp channel reconnected successfully with stored session",
		zap.String("channel_id", channel.ID))
	channel.ConnectionStatus = entity.ConnectionStatusConnected
	channel.UpdatedAt = time.Now()
	s.repo.UpdateConnectionStatus(ctx, channel.ID, entity.ConnectionStatusConnected)

	s.notifyChannelConnected(ctx, channel)
	return nil
}

func (s *ChannelService) notifyChannelConnected(ctx context.Context, channel *entity.Channel) {
	if s.hooks.OnConnected != nil {
		s.hooks.OnConnected(ctx, channel)
	}
}

func (s *ChannelService) notifyChannelDisconnected(ctx context.Context, channel *entity.Channel) {
	if s.hooks.OnDisconnected != nil {
		s.hooks.OnDisconnected(ctx, channel)
	}
}

func (s *ChannelService) notifyChannelUpdated(ctx context.Context, channel *entity.Channel) {
	if s.hooks.OnUpdated != nil {
		s.hooks.OnUpdated(ctx, channel)
	}
}
