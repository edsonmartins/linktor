/**
 * Type definitions for the Linktor Admin Panel
 * Matches the Go backend API models
 */

// Base types
export interface Timestamps {
  created_at: string
  updated_at: string
}

// Platform + tenant roles (mirrors internal/domain/entity/user.go).
export type UserRole = 'super_admin' | 'owner' | 'admin' | 'supervisor' | 'agent'

// User
export interface User {
  id: string
  email: string
  name: string
  role: 'admin' | 'agent' | 'supervisor'
  avatar_url?: string
  tenant_id: string
  status: 'active' | 'inactive'
  created_at: string
  updated_at: string
}

// Tenant
export type TenantStatus = 'active' | 'suspended' | 'cancelled'

export interface Tenant {
  id: string
  name: string
  slug: string
  plan: 'free' | 'starter' | 'professional' | 'enterprise'
  status: TenantStatus
  settings: Record<string, unknown>
  limits: TenantLimits
  created_at: string
  updated_at: string
}

export interface CreateTenantInput {
  name: string
  slug: string
  settings?: Record<string, string>
}

export interface UpdateTenantInput {
  name?: string
  status?: TenantStatus
  settings?: Record<string, string>
}

export interface TenantOwner {
  id: string
  tenant_id: string
  name: string
  email: string
  role: 'owner'
  status: 'active' | 'inactive' | 'suspended'
  avatar_url?: string | null
  created_at?: string
  updated_at?: string
}

export interface CreateTenantOwnerInput {
  name: string
  email: string
  password: string
}

export interface TenantLimits {
  max_channels: number
  max_users: number
  max_contacts: number
  max_messages_per_month: number
}

// Channel
export type ConnectionStatus = 'connected' | 'disconnected' | 'connecting' | 'error'
export type CoexistenceStatus = 'inactive' | 'active' | 'warning' | 'disconnected'

// Environment of a channel/conversation (INV-018). Always provided by the
// backend — never inferred client-side. Absent/undefined means production
// (legacy rows).
export type ChannelEnvironment = 'production' | 'sandbox'

export interface Channel {
  id: string
  tenant_id: string
  name: string
  type: ChannelType
  enabled: boolean
  connection_status: ConnectionStatus
  environment?: ChannelEnvironment
  config: Record<string, unknown>
  // Chaves de credencial que identificam a conta sem serem segredo (usuário de
  // SMTP/IMAP). O resto de Credentials nunca sai da API — ver
  // entity.IdentityCredentialKeys.
  public_credentials?: Record<string, string>
  webhook_url?: string
  // Saúde do Linktor Bridge (canal whatsapp_remote), inline no GET do canal.
  bridge_health?: Record<string, unknown>
  created_at: string
  updated_at: string
  // WhatsApp Coexistence fields
  is_coexistence?: boolean
  waba_id?: string
  last_echo_at?: string
  coexistence_status?: CoexistenceStatus
}

export type ChannelType =
  | 'whatsapp'
  | 'whatsapp_official'
  | 'whatsapp_remote'
  | 'telegram'
  | 'webchat'
  | 'sms'
  | 'instagram'
  | 'facebook'
  | 'rcs'
  | 'email'
  | 'voice'
  | 'teams'
  | 'slack'
  | 'mattermost'
  | 'direto'

// Voice Provider Types
export type VoiceProvider = 'twilio' | 'vonage' | 'amazon_connect' | 'asterisk' | 'freeswitch'

// Contact
export interface Contact {
  id: string
  tenant_id: string
  name: string
  email?: string
  phone?: string
  avatar_url?: string
  metadata: Record<string, unknown>
  identities: ContactIdentity[]
  tags: string[]
  created_at: string
  updated_at: string
}

export interface ContactIdentity {
  id: string
  contact_id: string
  channel_type: ChannelType
  external_id: string
  metadata?: Record<string, string>
  created_at: string
}

// Conversation
export interface ConversationMessagePreview {
  id: string
  content: string
  content_type: MessageContentType
  sender_type: 'contact' | 'user' | 'system' | 'bot'
  created_at: string
}

export interface Conversation {
  id: string
  tenant_id: string
  channel_id: string
  contact_id: string
  assigned_user_id?: string
  environment?: ChannelEnvironment
  status: ConversationStatus
  priority: 'low' | 'medium' | 'high' | 'urgent'
  subject?: string
  last_message_at?: string
  metadata: Record<string, unknown>
  created_at: string
  updated_at: string
  // Expanded relations
  contact?: Contact
  channel?: Channel
  assigned_user?: User
  /**
   * Última mensagem da conversa, trazida pela listagem para a linha poder
   * mostrar o que foi dito por último. É um recorte — nem anexos nem reações —,
   * por isso não é um Message inteiro.
   */
  last_message?: ConversationMessagePreview
  unread_count?: number
}

export type ConversationStatus =
  | 'open'
  | 'pending'
  | 'resolved'
  | 'snoozed'

// Message
export type MessageSource = 'api' | 'business_app' | 'imported'

export interface Message {
  id: string
  conversation_id: string
  sender_type: 'contact' | 'user' | 'system' | 'bot'
  sender_id?: string
  content_type: MessageContentType
  content: string
  metadata: Record<string, unknown>
  status: MessageStatus
  external_id?: string
  // error_message holds the failure detail (provider rejection text OR the
  // masked guard-block reason). metadata.blocked_by, when present, is the
  // machine-readable guard reason distinguishing a LOCAL block from a provider
  // failure (WP-K) — set by the backend, never inferred client-side.
  error_message?: string
  attachments?: MessageAttachment[]
  created_at: string
  updated_at: string
  // Source tracking for WhatsApp Coexistence
  source?: MessageSource
  is_imported?: boolean
  imported_at?: string
  // Expanded relations
  sender?: User | Contact
  reactions?: Reaction[]
}

export interface Reaction {
  user_id: string
  emoji: string
  timestamp: string
}

export interface EscalationMessage {
  id: string
  sender_type: string
  sender_name?: string
  content: string
  timestamp: string
  is_bot: boolean
}

export interface EscalationCustomer {
  id: string
  name: string
  email?: string
  phone?: string
  avatar_url?: string
  tags?: string[]
  custom_fields?: Record<string, string>
  total_conversations: number
  last_conversation?: string
  is_vip: boolean
}

export interface EscalationContext {
  id: string
  conversation_id: string
  tenant_id: string
  summary: string
  detected_intent?: string
  sentiment?: string
  sentiment_score?: number
  escalation_reason: string
  reason_detail?: string
  priority: 'low' | 'normal' | 'high' | 'urgent'
  suggested_team?: string
  suggested_user_id?: string
  collected_entities?: Record<string, string>
  flow_data?: Record<string, string>
  tags?: string[]
  last_messages: EscalationMessage[]
  message_count: number
  bot_attempts: number
  bot_success_rate: number
  customer?: EscalationCustomer
  channel_type: string
  channel_name?: string
  bot_id?: string
  bot_name?: string
  active_flow_id?: string
  active_flow_name?: string
  flow_node_id?: string
  conversation_started_at: string
  escalated_at: string
  first_response_at?: string
  wait_time_seconds: number
}

export type MessageContentType =
  | 'text'
  | 'image'
  | 'video'
  | 'audio'
  | 'document'
  | 'location'
  | 'contact'
  | 'sticker'
  | 'template'
  | 'call'

export type MessageStatus =
  | 'pending'
  | 'sent'
  | 'delivered'
  | 'read'
  | 'failed'

export interface MessageAttachment {
  id: string
  message_id: string
  type: string
  url: string
  filename?: string
  mime_type?: string
  size_bytes?: number
  thumbnail_url?: string
  metadata?: Record<string, string>
  position: number
  delivery_status?: 'pending' | 'sent' | 'failed'
  delivery_external_id?: string
  delivery_error?: string
  created_at: string
}

// API Response types
export interface PaginatedResponse<T> {
  data: T[]
  pagination: {
    total: number
    page: number
    page_size: number
    pages: number
  }
}

export interface ApiErrorResponse {
  error: string
  message: string
  details?: Record<string, unknown>
}

// ---------------------------------------------------------------------------
// WhatsApp Message Templates
// Mirrors internal/domain/entity/template.go on the backend.
// ---------------------------------------------------------------------------

export type TemplateCategory = 'AUTHENTICATION' | 'MARKETING' | 'UTILITY'

export type TemplateStatus =
  | 'PENDING'
  | 'APPROVED'
  | 'REJECTED'
  | 'PAUSED'
  | 'DISABLED'
  | 'IN_APPEAL'
  | 'PENDING_DELETION'
  | 'DELETED'
  | 'REINSTATED'
  | 'LIMIT_EXCEEDED'
  | 'ARCHIVED'

export type TemplateQuality = 'GREEN' | 'YELLOW' | 'RED' | 'UNKNOWN'

export type TemplateParameterFormat = 'POSITIONAL' | 'NAMED'

export type TemplateComponentType =
  | 'HEADER'
  | 'BODY'
  | 'FOOTER'
  | 'BUTTONS'
  | 'CAROUSEL'
  | 'LIMITED_TIME_OFFER'

export type TemplateHeaderFormat = 'TEXT' | 'IMAGE' | 'VIDEO' | 'DOCUMENT' | 'LOCATION'

export type TemplateButtonType =
  | 'QUICK_REPLY'
  | 'URL'
  | 'PHONE_NUMBER'
  | 'COPY_CODE'
  | 'OTP'
  | 'FLOW'

export interface TemplateExample {
  header_text?: string[]
  body_text?: string[][]
  header_handle?: string[]
}

export interface TemplateOTPApp {
  package_name: string
  signature_hash: string
}

export interface TemplateButton {
  type: TemplateButtonType
  text: string
  url?: string
  phone_number?: string
  flow_id?: string
  flow_action?: string
  example?: string
  otp_type?: string
  autofill_text?: string
  package_name?: string
  signature_hash?: string
  supported_apps?: TemplateOTPApp[]
  zero_tap_terms_accepted?: boolean
}

export interface TemplateLimitedTimeOffer {
  text?: string
  has_expiration: boolean
  expiration_time_ms?: number
}

export interface TemplateCarouselCard {
  components: TemplateComponent[]
}

export interface TemplateComponent {
  type: TemplateComponentType
  format?: TemplateHeaderFormat
  text?: string
  example?: TemplateExample
  buttons?: TemplateButton[]
  cards?: TemplateCarouselCard[]
  limited_time_offer?: TemplateLimitedTimeOffer
}

export interface Template {
  id: string
  tenant_id: string
  channel_id: string
  external_id: string
  name: string
  language: string
  category: TemplateCategory
  sub_category?: string
  parameter_format?: TemplateParameterFormat
  message_send_ttl_seconds?: number
  allow_category_change?: boolean
  status: TemplateStatus
  quality_score: TemplateQuality
  components: TemplateComponent[]
  rejection_reason?: string
  last_synced_at?: string
  created_at: string
  updated_at: string
}

export interface CreateTemplateRequest {
  channel_id: string
  name: string
  language: string
  category: TemplateCategory
  sub_category?: string
  parameter_format?: TemplateParameterFormat
  message_send_ttl_seconds?: number
  allow_category_change?: boolean
  components: TemplateComponent[]
}

export interface EditTemplateRequest {
  category?: TemplateCategory
  components?: TemplateComponent[]
  message_send_ttl_seconds?: number
}

export interface TemplateListFilters {
  channel_id?: string
  category?: TemplateCategory
  sub_category?: string
  language?: string
  status?: TemplateStatus
  quality_score?: TemplateQuality
  name?: string
  content?: string
  since?: number
  until?: number
  page?: number
  page_size?: number
}

// Dashboard Stats
export interface DashboardStats {
  total_conversations: number
  open_conversations: number
  total_messages_today: number
  total_contacts: number
  avg_response_time_seconds: number
  satisfaction_rate: number
}

// WebSocket Events
export interface WSEvent {
  type: string
  payload: unknown
}

export interface WSNewMessageEvent {
  type: 'new_message'
  payload: {
    conversation_id: string
    message: Message
  }
}

export interface WSConversationUpdatedEvent {
  type: 'conversation_updated'
  payload: {
    conversation: Conversation
  }
}

export interface WSTypingEvent {
  type: 'typing'
  payload: {
    conversation_id: string
    user_id: string
    is_typing: boolean
  }
}

// Knowledge Base
export type KnowledgeBaseType = 'faq' | 'documents' | 'website'
export type KnowledgeBaseStatus = 'active' | 'syncing' | 'error'

export interface KnowledgeBase {
  id: string
  tenant_id: string
  name: string
  description: string
  type: KnowledgeBaseType
  status: KnowledgeBaseStatus
  config: {
    language?: string
    auto_sync?: boolean
    sync_interval?: number
  }
  item_count: number
  last_sync_at: string | null
  created_at: string
  updated_at: string
}

export interface KnowledgeItem {
  id: string
  knowledge_base_id: string
  question: string
  answer: string
  keywords: string[]
  source: string
  metadata: Record<string, string>
  has_embedding: boolean
  created_at: string
  updated_at: string
}

export interface KnowledgeSearchResult {
  item: KnowledgeItem
  score: number
}

export interface CreateKnowledgeBaseInput {
  name: string
  description?: string
  type: KnowledgeBaseType
  config?: KnowledgeBase['config']
}

export interface UpdateKnowledgeBaseInput {
  name?: string
  description?: string
  config?: KnowledgeBase['config']
}

export interface CreateKnowledgeItemInput {
  question: string
  answer: string
  keywords?: string[]
  source?: string
  metadata?: Record<string, string>
}

export interface UpdateKnowledgeItemInput {
  question?: string
  answer?: string
  keywords?: string[]
  source?: string
  metadata?: Record<string, string>
}

// Flow (Conversational Decision Trees)
export type FlowTriggerType = 'intent' | 'keyword' | 'manual' | 'welcome'
export type FlowNodeType = 'message' | 'question' | 'condition' | 'action' | 'end' | 'vre'
export type TransitionCondition = 'default' | 'reply_equals' | 'contains' | 'regex'
export type FlowActionType = 'tag' | 'assign' | 'escalate' | 'set_entity' | 'http_call'

// VRE (Visual Response Engine) Template Types
export type VRETemplateId = 'menu_opcoes' | 'card_produto' | 'status_pedido' | 'lista_produtos' | 'confirmacao' | 'cobranca_pix'

export interface VRENodeConfig {
  template_id: VRETemplateId
  data_mapping: Record<string, string>  // Maps flow variables to template data
  caption?: string
  follow_up_text?: string
}

export interface Flow {
  id: string
  tenant_id: string
  bot_id?: string
  name: string
  description?: string
  trigger: FlowTriggerType
  trigger_value?: string
  start_node_id: string
  nodes: FlowNode[]
  is_active: boolean
  priority: number
  created_at: string
  updated_at: string
}

export interface FlowNode {
  id: string
  type: FlowNodeType
  content: string
  quick_replies?: QuickReply[]
  transitions: FlowTransition[]
  actions?: FlowAction[]
  vre_config?: VRENodeConfig  // VRE node configuration
  metadata?: Record<string, unknown>
  // UI positioning for visual editor
  position?: { x: number; y: number }
}

export interface FlowTransition {
  id: string
  to_node_id: string
  condition: TransitionCondition
  value?: string
}

export interface QuickReply {
  id: string
  title: string
  value?: string
}

export interface FlowAction {
  type: FlowActionType
  config: Record<string, unknown>
}

export interface CreateFlowInput {
  name: string
  description?: string
  bot_id?: string
  trigger: FlowTriggerType
  trigger_value?: string
  start_node_id: string
  nodes: FlowNode[]
  priority?: number
}

export interface UpdateFlowInput {
  name?: string
  description?: string
  trigger_value?: string
  start_node_id?: string
  nodes?: FlowNode[]
  priority?: number
}

export interface FlowTestResult {
  node_id: string
  content: string
  quick_replies?: QuickReply[]
  actions_executed?: string[]
  next_node_id?: string
  flow_ended: boolean
}

// Bot
export type BotType = 'customer_service' | 'sales' | 'faq' | 'custom'
export type AIProvider = 'openai' | 'anthropic' | 'ollama' | 'custom' | 'openrouter' | 'opencode-go' | 'opencode-zen'
export type CustomAPIStyle = 'chat_completions' | 'responses'
export type EscalationRuleType = 'low_confidence' | 'sentiment' | 'keyword' | 'intent' | 'user_request'

export type AICredentialPolicy = 'required' | 'optional' | 'none'
export type AICredentialSource = 'ui' | 'env' | 'none'

// AI provider catalog entry. GET /ai/providers returns every field; the
// settings list (GET /settings/ai-providers) omits available, models and
// default_model, so those are optional here.
export interface AIProviderInfo {
  name: AIProvider
  label: string
  available?: boolean
  default_model?: string
  models?: string[]
  credential_policy: AICredentialPolicy
  global_credential: boolean
  configured: boolean
  source: AICredentialSource
  has_stored_token: boolean
}

export interface AIProviderValidateResponse { provider: AIProvider; models: string[] }

export type BotStatus = 'active' | 'inactive' | 'training'

export interface Bot {
  id: string
  tenant_id: string
  name: string
  type: BotType
  provider: AIProvider
  model: string
  config: BotConfig
  status: BotStatus
  // Assigned channel IDs. Backend contract: `channels` (a nil Go slice
  // serializes as null), so consumers guard with optional chaining / `|| []`.
  channels?: string[]
  created_at: string
  updated_at: string
  // Expanded relations
  knowledge_bases?: KnowledgeBase[]
}

export interface BotConfig {
  system_prompt: string
  temperature: number
  max_tokens: number
  context_window: number
  confidence_threshold: number
  welcome_message: string
  fallback_message: string
  working_hours?: WorkingHours
  knowledge_base_ids: string[]
  escalation_rules: EscalationRule[]
  // Provider custom (OpenAI-compatible). custom_api_key volta da API redigido
  // ("__redacted__") ou ausente; em edição, branco preserva o token salvo.
  custom_base_url?: string
  custom_api_key?: string
  // Padrão da API do endpoint custom; ausente/vazio = chat_completions (legado).
  custom_api_style?: CustomAPIStyle
  // Contador não-secreto da credencial salva (backend faz o bump); a edição
  // ecoa de volta no PUT para o backend recusar saves obsoletos (409).
  custom_api_key_revision?: number
  // Credencial própria do bot para o provedor do bot. Volta da API redigida
  // ("__redacted__"); ao gravar, vazio ou redigido preserva o valor salvo.
  provider_api_key?: string
}

export interface WorkingHours {
  enabled: boolean
  timezone: string
  schedule: WeekSchedule
  outside_hours_message: string
}

export interface WeekSchedule {
  monday?: DaySchedule
  tuesday?: DaySchedule
  wednesday?: DaySchedule
  thursday?: DaySchedule
  friday?: DaySchedule
  saturday?: DaySchedule
  sunday?: DaySchedule
}

export interface DaySchedule {
  enabled: boolean
  start: string // "09:00"
  end: string   // "18:00"
}

export interface EscalationRule {
  id: string
  type: EscalationRuleType
  value?: string
  priority: number
  message?: string
}

export interface CreateBotInput {
  name: string
  type: BotType
  provider: AIProvider
  model: string
  custom_base_url?: string
  custom_api_key?: string
  custom_api_style?: CustomAPIStyle
  provider_api_key?: string
  config?: Partial<BotConfig>
}

export interface UpdateBotInput {
  name?: string
  type?: BotType
  provider?: AIProvider
  model?: string
  custom_base_url?: string
  custom_api_key?: string
  custom_api_style?: CustomAPIStyle
  custom_api_key_revision?: number
  // Empty or redacted preserves the stored override; clear_provider_api_key
  // removes it.
  provider_api_key?: string
  clear_provider_api_key?: boolean
  tokenless?: boolean
}

export interface UpdateBotConfigInput {
  system_prompt?: string
  temperature?: number
  max_tokens?: number
  context_window?: number
  confidence_threshold?: number
  welcome_message?: string
  fallback_message?: string
  working_hours?: WorkingHours
  knowledge_base_ids?: string[]
  model?: string
  custom_base_url?: string
  custom_api_key?: string
  custom_api_style?: CustomAPIStyle
  tokenless?: boolean
}

export interface BotTestInput {
  message: string
  conversation_context?: Message[]
}

export interface BotTestResult {
  response: string
  confidence: number
  intent?: string
  entities?: Record<string, string>
  knowledge_used?: KnowledgeItem[]
  should_escalate: boolean
  escalation_reason?: string
}

// Analytics
export type AnalyticsPeriod = 'daily' | 'weekly' | 'monthly'

export interface OverviewAnalytics {
  period: AnalyticsPeriod
  start_date: string
  end_date: string
  total_conversations: number
  resolved_by_bot: number
  escalated_to_human: number
  resolution_rate: number
  avg_first_response_ms: number
  avg_resolution_time_ms: number
  total_bot_messages: number
  avg_confidence: number
  conversations_trend: number
  resolution_trend: number
}

export interface ConversationAnalytics {
  date: string
  total_conversations: number
  resolved_by_bot: number
  escalated: number
  pending: number
}

export interface FlowAnalytics {
  flow_id: string
  flow_name: string
  times_triggered: number
  times_completed: number
  completion_rate: number
  avg_steps_to_end: number
}

export interface EscalationAnalytics {
  reason: string
  count: number
  percentage: number
  avg_time_to_escalation_ms: number
}

export interface ChannelAnalytics {
  channel_id: string
  channel_name: string
  channel_type: string
  total_conversations: number
  resolved_by_bot: number
  resolution_rate: number
}

// Observability
export type LogLevel = 'info' | 'warn' | 'error'
export type LogSource = 'channel' | 'queue' | 'system' | 'webhook'
export type StatsPeriod = 'hour' | 'day' | 'week'

export interface MessageLog {
  id: string
  tenant_id: string
  channel_id?: string
  channel_name?: string
  level: LogLevel
  source: LogSource
  message: string
  metadata?: Record<string, unknown>
  created_at: string
}

export interface LogsResponse {
  logs: MessageLog[]
  total: number
  has_more: boolean
}

export interface ConsumerInfo {
  name: string
  pending: number
  ack_pending: number
  redelivered: number
  last_delivered?: string
}

export interface StreamInfo {
  name: string
  description?: string
  messages: number
  bytes: number
  consumers: ConsumerInfo[]
  first_seq: number
  last_seq: number
  created: string
}

// WhatsApp Web client version health (unofficial channels / whatsmeow)
export interface WhatsAppVersionStatus {
  status: 'ok' | 'behind' | 'outdated' | 'unknown'
  builtin: string
  current: string
  latest?: string
  auto_update: boolean
  last_check_at?: string
  last_check_error?: string
  last_outdated_at?: string
  outdated_count: number
  last_login_at?: string
  last_updated_from?: string
  last_updated_at?: string
}

export interface QueueStats {
  streams: StreamInfo[]
  total_messages: number
  total_pending: number
}

export interface HourlyCount {
  hour: string
  count: number
}

export interface ChannelCount {
  channel_id: string
  channel_name: string
  channel_type: string
  count: number
}

export interface MessageStats {
  total: number
  per_hour: HourlyCount[]
  by_channel: ChannelCount[]
}

export interface ResponseTimeStats {
  avg_ms: number
  p95_ms: number
  p99_ms: number
}

export interface ChannelStats {
  total: number
  connected: number
  disconnected: number
}

export interface ConversationStats {
  active: number
  resolved_today: number
  pending: number
}

export interface SourceErrorCount {
  source: LogSource
  count: number
}

export interface ErrorStats {
  last_hour: number
  last_24h: number
  by_source: SourceErrorCount[]
}

export interface SystemStats {
  messages: MessageStats
  response_time: ResponseTimeStats
  channels: ChannelStats
  conversations: ConversationStats
  errors: ErrorStats
}

export interface ResetConsumerRequest {
  stream: string
  consumer: string
}

// Campaigns
export type CampaignStatus =
  | 'draft'
  | 'scheduled'
  | 'processing'
  | 'completed'
  | 'failed'
  | 'cancelled'

export type RecipientStatus =
  | 'pending'
  | 'queued'
  | 'sent'
  | 'delivered'
  | 'read'
  | 'failed'

export interface Campaign {
  id: string
  tenant_id: string
  channel_id: string
  name: string
  template_name: string
  template_language: string
  status: CampaignStatus
  total_recipients: number
  sent_count: number
  delivered_count: number
  read_count: number
  failed_count: number
  scheduled_at?: string
  started_at?: string
  completed_at?: string
  created_at: string
  updated_at: string
}

export interface CampaignRecipient {
  id: string
  campaign_id: string
  contact_id?: string
  phone: string
  params?: string[]
  status: RecipientStatus
  message_id?: string
  error_reason?: string
  attempts: number
  sent_at?: string
  created_at: string
}

export interface CreateCampaignRequest {
  name: string
  channel_id: string
  template_name: string
  template_language?: string
  recipients: { phone: string; params?: string[] }[]
}

// Tenant operational settings (assignment + SLA)
export type AssignmentStrategy = 'manual' | 'round_robin' | 'load_balanced'

export interface TenantSettings {
  tenant_id: string
  assignment_strategy: AssignmentStrategy
  auto_assign_enabled: boolean
  sla_first_response_minutes: number
  sla_resolution_minutes: number
  auto_close_after_minutes: number
  business_hours?: Record<string, unknown>
  created_at: string
  updated_at: string
}

export interface UpdateSettingsRequest {
  assignment_strategy: AssignmentStrategy
  auto_assign_enabled: boolean
  sla_first_response_minutes: number
  sla_resolution_minutes: number
  auto_close_after_minutes: number
}

// RBAC roles
export interface Permission {
  resource: string
  action: string
}

export interface Role {
  id: string
  tenant_id: string
  name: string
  description?: string
  is_system: boolean
  is_default: boolean
  permissions: Permission[]
  created_at: string
  updated_at: string
}

export interface RoleCatalog {
  resources: string[]
  actions: string[]
}

export interface RoleRequest {
  name: string
  description?: string
  permissions: Permission[]
}

// Canned responses
export interface CannedResponse {
  id: string
  tenant_id: string
  shortcut: string
  title: string
  content: string
  tags: string[]
  usage_count: number
  created_by?: string
  created_at: string
  updated_at: string
}

export interface CannedRequest {
  shortcut: string
  title: string
  content: string
  tags?: string[]
}

// Audit log
export interface AuditLog {
  id: string
  tenant_id: string
  actor_id?: string
  actor_email?: string
  actor_name?: string
  action: string
  resource_type?: string
  resource_id?: string
  changes?: Record<string, unknown>
  ip_address?: string
  user_agent?: string
  created_at: string
}

// Sandbox recipient allowlist entry (INV-017). recipient is always the
// backend-normalized E.164 form.
export interface SandboxAllowlistEntry {
  id: string
  tenant_id: string
  channel_id?: string
  recipient: string
  note?: string
  created_by?: string
  created_at: string
}
