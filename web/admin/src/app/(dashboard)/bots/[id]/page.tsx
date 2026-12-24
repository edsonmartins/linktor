'use client'

import { EmptyArt } from '@/components/ui/empty-art'
import { useState, useRef, useEffect, type ReactNode } from 'react'
import { useParams, useRouter } from 'next/navigation'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import {
  ArrowLeft,
  Save,
  Play,
  Pause,
  Trash2,
  Plus,
  X,
  TestTube,
  Send,
  Bot as BotIcon,
  Settings,
  Clock,
  Zap,
  BookOpen,
  Radio,
} from 'lucide-react'
import { Header } from '@/components/layout/header'
import { CustomApiStyleField } from '@/components/custom-api-style-field'
import { ProviderTokenField } from '@/components/provider-token-field'
import { ModelCombobox } from '@/components/model-combobox'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { Input } from '@/components/ui/input'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { Slider } from '@/components/ui/slider'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Switch } from '@/components/ui/switch'
import { useToast } from '@/hooks/use-toast'
import { useTranslations } from 'next-intl'
import { cn } from '@/lib/utils'
import { api, ApiError } from '@/lib/api'
import { queryKeys } from '@/lib/query'
import type {
  Bot,
  BotConfig,
  BotTestInput,
  BotTestResult,
  Channel,
  CustomAPIStyle,
  KnowledgeBase,
  PaginatedResponse,
  EscalationRule,
  EscalationRuleType,
  AIProvider,
  AIProviderInfo,
  AIProviderValidateResponse,
  UpdateBotInput,
} from '@/types'

// Save payload also carries the raw loaded endpoint settings the probe was
// bound to, so the backend rejects a concurrent URL/style change with 409.
type SaveBotInput = UpdateBotInput & {
  original_custom_base_url?: string
  original_custom_api_style?: string
}

const DEFAULT_MAX_OUTPUT_TOKENS = 64000

// Runtime treats zero/absent saved max_tokens as the shared default and sends
// every other value as stored (including negatives). Apply the fallback only
// to the saved value: a draft NaN from clearing the field must stay editable
// instead of jumping to 64000.
function effectiveSavedMaxTokens(saved: number | undefined): number {
  return saved === undefined || saved === 0 ? DEFAULT_MAX_OUTPUT_TOKENS : saved
}

// Raw stored custom endpoint settings captured when a probe succeeds; Save
// compares against and binds to this baseline instead of a later refetch.
type EndpointSnapshot = {
  baseUrlRaw: string
  apiStyleRaw: string
  apiKeyRevision: number
}

// Decode percent-encoding to bytes like Go's url.PathUnescape: any byte is
// valid (no UTF-8 requirement, so `%FF` stays accepted); only malformed
// escapes fail. Bytes map 1:1 to code units U+0000–U+00FF for the `..` check.
const decodePathBytes = (path: string): string | null => {
  let decoded = ''
  for (let i = 0; i < path.length; i += 1) {
    if (path[i] !== '%') {
      decoded += path[i]
      continue
    }
    const hex = path.slice(i + 1, i + 3)
    if (!/^[0-9A-Fa-f]{2}$/.test(hex)) return null
    decoded += String.fromCharCode(parseInt(hex, 16))
    i += 2
  }
  return decoded
}

// Characters Go's url.validEncoded leaves literal in a valid RawPath:
// unreserved (A-Za-z0-9 - . _ ~), reserved path set ($ & + , / : ; = @) and
// the sub-delims/brackets it keeps (! ' ( ) * [ ]); non-ASCII, `?`, space,
// `{}`, `^`, `|`, `"`, `` ` `` and `\` invalidate RawPath.
const RAW_PATH_SAFE = /^[A-Za-z0-9\-._~$&+,/:;=@!'()*\[\]]$/
// Characters Go's escape() leaves literal when escaping a decoded path
// (encodePath mode): unreserved + reserved path set; `!` and the other
// sub-delims/brackets are percent-encoded in that branch.
const DECODED_PATH_SAFE = /^[A-Za-z0-9\-._~$&+,/:;=@]$/
const textEncoder = new TextEncoder()

// Go's URL.EscapedPath uses RawPath only when it is validEncoded (all bytes
// allowed, every `%` a valid escape); otherwise it re-escapes the decoded path.
const isRawPathValidEscaped = (rawPath: string): boolean => {
  for (let i = 0; i < rawPath.length; i += 1) {
    const ch = rawPath[i]
    if (ch === '%') {
      if (!/^[0-9A-Fa-f]{2}$/.test(rawPath.slice(i + 1, i + 3))) return false
      i += 2
      continue
    }
    if (!RAW_PATH_SAFE.test(ch)) return false
  }
  return true
}

// Go url.PathUnescape + escape(encodePath) at byte level: raw non-`%` chars
// contribute their UTF-8 bytes and each `%XX` its byte; allowed ASCII bytes
// stay literal and every other byte is percent-encoded uppercase. Invalid
// escapes return null (Go url.Parse rejects them).
const escapeDecodedPath = (rawPath: string): string | null => {
  let escaped = ''
  const appendByte = (byte: number) => {
    const ch = byte < 0x80 ? String.fromCharCode(byte) : ''
    escaped += ch && DECODED_PATH_SAFE.test(ch)
      ? ch
      : '%' + byte.toString(16).toUpperCase().padStart(2, '0')
  }
  for (let i = 0; i < rawPath.length; ) {
    if (rawPath[i] === '%') {
      const hex = rawPath.slice(i + 1, i + 3)
      if (!/^[0-9A-Fa-f]{2}$/.test(hex)) return null
      appendByte(parseInt(hex, 16))
      i += 3
      continue
    }
    const char = String.fromCodePoint(rawPath.codePointAt(i) as number)
    i += char.length
    for (const byte of textEncoder.encode(char)) appendByte(byte)
  }
  return escaped
}

// Mirror Go's url.URL.EscapedPath: keep a valid RawPath verbatim (preserving
// `%XX`, `!`, `'()*[]`), otherwise escape the decoded path bytes.
const escapePath = (rawPath: string): string | null =>
  isRawPathValidEscaped(rawPath) ? rawPath : escapeDecodedPath(rawPath)

// Mirror of the backend egress.NormalizeBaseURL. The RAW input is validated
// before parsing because the URL parser resolves `..` segments the backend
// rejects. Returns the normalized URL (lowercase scheme, no trailing slash,
// host case and explicit port preserved, path handled by escapePath like Go's
// URL.EscapedPath) or '' when the backend would reject it.
const normalizeBaseUrl = (value: string): string => {
  const raw = value.trim()
  const scheme = /^https?:\/\//i.exec(raw)
  if (!scheme) return ''
  const rest = raw.slice(scheme[0].length)
  if (rest.includes('#') || rest.includes('?')) return ''
  const slash = rest.indexOf('/')
  const authority = slash === -1 ? rest : rest.slice(0, slash)
  if (!authority || authority.includes('@')) return ''
  const rawPath = slash === -1 ? '' : rest.slice(slash)
  // The backend inspects the DECODED path for '..', decoding percent-encoding
  // to bytes without a UTF-8 requirement (Go url.PathUnescape): `%2e%2e` — and
  // `%2F`, which decodes to a separator — must be rejected here, before
  // new URL would normalize the segment away, while `%FF` stays accepted.
  const decodedPath = decodePathBytes(rawPath)
  if (decodedPath === null) return ''
  if (decodedPath.split('/').includes('..')) return ''
  let url: URL
  try {
    url = new URL(raw)
  } catch {
    return ''
  }
  if (!url.hostname) return ''
  // Build from the raw authority and raw path: WHATWG URL lowercases the host,
  // removes default ports (:443/:80) and rewrites dot segments (`.`) that the
  // backend preserves, while the backend preserves host case, port and dots.
  // Sending or comparing the transformed URL would look like a destination
  // change or hide one.
  const escapedPath = escapePath(rawPath)
  if (escapedPath === null) return ''
  const schemeName = scheme[0].slice(0, -3).toLowerCase()
  return schemeName + '://' + authority + escapedPath.replace(/\/+$/, '')
}

function getEscalationRuleTypes(t: ReturnType<typeof useTranslations<'bots.detail'>>): { value: EscalationRuleType; label: string; description: string }[] {
  return [
    { value: 'low_confidence', label: t('escalationTypes.low_confidence'), description: t('escalationTypes.low_confidenceDesc') },
    { value: 'sentiment', label: t('escalationTypes.sentiment'), description: t('escalationTypes.sentimentDesc') },
    { value: 'keyword', label: t('escalationTypes.keyword'), description: t('escalationTypes.keywordDesc') },
    { value: 'intent', label: t('escalationTypes.intent'), description: t('escalationTypes.intentDesc') },
    { value: 'user_request', label: t('escalationTypes.user_request'), description: t('escalationTypes.user_requestDesc') },
  ]
}

function TabScrollContent({ children }: { children: ReactNode }) {
  return (
    <ScrollArea className="h-[calc(100vh-420px)] min-h-[260px] pr-4">
      <div className="space-y-4">
        {children}
      </div>
    </ScrollArea>
  )
}

/**
 * Bot Detail Page
 */
export default function BotDetailPage() {
  const params = useParams()
  const router = useRouter()
  const queryClient = useQueryClient()
  const botId = params.id as string
  const t = useTranslations('bots.detail')
  const tBots = useTranslations('bots')
  const tCommon = useTranslations('common')
  const escalationRuleTypes = getEscalationRuleTypes(t)

  const [activeTab, setActiveTab] = useState('general')
  const [testDialogOpen, setTestDialogOpen] = useState(false)
  const [testMessage, setTestMessage] = useState('')
  const [testResult, setTestResult] = useState<BotTestResult | null>(null)
  const [hasChanges, setHasChanges] = useState(false)
  const { toast } = useToast()
  const [selectedProvider, setSelectedProvider] = useState<AIProvider | null>(null)
  // Write-only token: never prefilled with a saved token (the API only ever
  // returns it redacted); empty means "keep the stored credential". Bound to
  // the provider it was typed for, so a refetch cannot send it to another one.
  const [tokenDraft, setTokenDraft] = useState<{
    provider: AIProvider
    destination: string
    value: string
  } | null>(null)
  const [customTokenless, setCustomTokenless] = useState(false)
  // Pending "remove bot token": the update sends clear_provider_api_key
  // (non-custom) instead of a new key; custom clears via tokenless.
  const [clearProviderToken, setClearProviderToken] = useState(false)
  const [models, setModels] = useState<string[]>([])
  const [modelsLoading, setModelsLoading] = useState(false)
  const [validating, setValidating] = useState(false)
  // null = untouched (the bot's saved model is selected); '' = user cleared
  // it; anything else = a model picked from the list.
  const [selectedModel, setSelectedModel] = useState<string | null>(null)
  const modelsRequestRef = useRef(0)

  // Local state for editing
  const [config, setConfig] = useState<Partial<BotConfig>>({})
  const [pendingStyleValidation, setPendingStyleValidation] = useState(false)
  const [validatedProbeKey, setValidatedProbeKey] = useState<string | null>(null)
  const [probeSnapshots, setProbeSnapshots] = useState<EndpointSnapshot | null>(null)

  // Any change to the inputs discovery depends on invalidates the listed
  // models and the selection, and drops any in-flight response.
  const clearDiscovery = () => {
    modelsRequestRef.current += 1
    setModels([])
    setModelsLoading(false)
    setValidating(false)
    setSelectedModel(null)
    setValidatedProbeKey(null)
    setProbeSnapshots(null)
  }

  // Fetch bot
  const { data: bot, isLoading } = useQuery({
    queryKey: queryKeys.bots.detail(botId),
    queryFn: () => api.get<Bot>(`/bots/${botId}`),
  })

  // Fetch channels for assignment
  const { data: channelsData } = useQuery({
    queryKey: queryKeys.channels.list(),
    queryFn: () => api.get<Channel[]>('/channels'),
  })

  // Fetch knowledge bases
  const { data: kbData } = useQuery({
    queryKey: queryKeys.knowledgeBases.list({}),
    queryFn: () => api.get<PaginatedResponse<KnowledgeBase>>('/knowledge-bases'),
  })

  const channels = channelsData || []
  const knowledgeBases = kbData?.data || []

  // Provider registry (labels, credential policy) drives the provider select,
  // the token status and the save/test gating; nothing static in this page.
  const { data: providersData } = useQuery({
    queryKey: queryKeys.ai.providers(),
    queryFn: () => api.get<{ providers: AIProviderInfo[] }>('/ai/providers'),
  })
  const providers = providersData?.providers ?? []

  const activeProvider: AIProvider = selectedProvider ?? bot?.provider ?? 'openai'
  const selectedProviderInfo = providers.find((provider) => provider.name === activeProvider)
  // The saved model only applies while it belongs to the active provider:
  // switching providers clears the selection (and the backend clears the old
  // token), so a switched-away model must not stay selected.
  const savedModel = bot && activeProvider === bot.provider ? bot.model : ''
  const activeModel = selectedModel ?? savedModel
  const savedCustomApiStyle: CustomAPIStyle =
    bot?.config?.custom_api_style === 'responses' ? 'responses' : 'chat_completions'
  const savedCustomApiStyleRaw = bot?.config?.custom_api_style ?? ''
  const hasSavedCustomApiStyle = Boolean(bot?.config?.custom_api_style)
  // Non-secret counter of the stored credential, loaded with the bot. Echoed
  // on save (Task 45) and bound into the probe key below so a cross-session
  // token replacement cannot ride an old probe success.
  const savedCustomApiKeyRevision = bot?.config?.custom_api_key_revision ?? 0
  const activeCustomApiStyle: CustomAPIStyle = config.custom_api_style ?? savedCustomApiStyle
  const savedCustomBaseUrlRaw = bot?.config?.custom_base_url ?? ''
  const savedCustomBaseUrl = normalizeBaseUrl(savedCustomBaseUrlRaw)
  // The probe's captured snapshots stay the Save baseline; a background
  // refetch must not rebase the write onto another session's endpoint.
  const saveBaseline: EndpointSnapshot = probeSnapshots ?? {
    baseUrlRaw: savedCustomBaseUrlRaw,
    apiStyleRaw: savedCustomApiStyleRaw,
    apiKeyRevision: savedCustomApiKeyRevision,
  }
  const currentCustomBaseUrlRaw = (config.custom_base_url ?? savedCustomBaseUrlRaw).trim()
  const currentCustomBaseUrl = normalizeBaseUrl(currentCustomBaseUrlRaw)
  const customDestination = currentCustomBaseUrl || currentCustomBaseUrlRaw
  const tokenDestination = activeProvider === 'custom' ? customDestination : ''
  // Guard the refetch render itself, then discard the draft so switching back cannot revive it.
  const token = tokenDraft?.provider === activeProvider && tokenDraft.destination === tokenDestination
    ? tokenDraft.value
    : ''
  const setToken = (value: string) =>
    setTokenDraft(value ? { provider: activeProvider, destination: tokenDestination, value } : null)
  useEffect(() => {
    setTokenDraft(null)
  }, [activeProvider, tokenDestination])
  // The backend PUT treats the reserved redaction marker as "keep the stored
  // token"; never probe or save it as a literal credential.
  const customToken = token.trim() === '__redacted__' ? '' : token.trim()
  // An unprobed draft may keep the persisted model and credential, but not
  // silently move them to a different destination. In keep-stored mode the
  // key also carries the loaded credential revision; a typed token or
  // tokenless is its own credential and needs no revision binding.
  const savedProbeKey = JSON.stringify([
    savedCustomBaseUrl || savedCustomBaseUrlRaw.trim(), '', false, savedCustomApiStyle,
    savedCustomApiKeyRevision,
  ])
  const currentProbeKey = JSON.stringify([
    customDestination,
    customToken,
    customTokenless,
    activeCustomApiStyle,
    customToken === '' && !customTokenless ? savedCustomApiKeyRevision : 0,
  ])
  const styleNeedsValidation =
    activeProvider === 'custom' &&
    (pendingStyleValidation || currentProbeKey !== savedProbeKey) &&
    validatedProbeKey !== currentProbeKey
  // The saved model stays selectable even when the listing fails: it is
  // offered as an option while it is the model saved for this provider.
  const modelOptions =
    bot && activeProvider === bot.provider && bot.model && !models.includes(bot.model)
      ? [bot.model, ...models]
      : models
  const validModel =
    activeModel !== '' && (models.includes(activeModel) || activeModel === savedModel)
  const savedProviderToken = Boolean(
    bot && activeProvider === bot.provider &&
    bot.config?.provider_api_key === '__redacted__',
  )
  const savedCustomToken = Boolean(
    bot && activeProvider === bot.provider && activeProvider === 'custom' &&
    bot.config?.custom_api_key === '__redacted__',
  )
  // A pending clear removes the saved token from the effective credential.
  const hasOwnToken = savedProviderToken && !clearProviderToken
  // Clearing is offered only while a stored token applies to the active
  // provider (custom: while the endpoint is not already no-auth).
  const canClearSavedToken =
    activeProvider === 'custom' ? savedCustomToken && !customTokenless : hasOwnToken
  const tokenStatusText = hasOwnToken
    ? tBots('botTokenSaved')
    : selectedProviderInfo?.configured
      ? tBots('useGlobalCredential')
      : undefined
  // Save/test stay blocked while the model is empty or not listed (only the
  // saved model is valid without a listing) and when a required provider has
  // no effective credential — a typed token or the bot's saved token count;
  // the backend is the authority.
  const missingCredential =
    selectedProviderInfo?.credential_policy === 'required' &&
    !selectedProviderInfo?.configured &&
    !token.trim() &&
    !hasOwnToken

  // Silent auto-load when the bot opens or the provider changes: the
  // effective credential (the bot's stored override for this provider, then
  // global/env) lists the models — custom discovery also carries the saved
  // endpoint URL. Failure (or a missing required credential) leaves the
  // combobox empty without a toast; the user retries with [Validar].
  const loadedBotId = bot?.id
  useEffect(() => {
    if (!loadedBotId) return
    // No automatic [Validar] when converting or reconverting to custom: the
    // user must click [Validar] explicitly for the displayed style.
    if (activeProvider === 'custom' && selectedProvider === 'custom') {
      modelsRequestRef.current += 1
      setModels([])
      setModelsLoading(false)
      return
    }
    const requestId = ++modelsRequestRef.current
    let discovery: Promise<string[]>
    if (activeProvider === 'custom') {
      // Discovery only (GET /models): opening the page must not run the
      // inference probe; [Validar] reserves probes for explicit validation.
      discovery = api
        .post<{ models: { id: string }[] }>('/ai/custom-models', {
          bot_id: botId,
          base_url: (bot?.config?.custom_base_url ?? '').trim(),
        })
        .then((data) => (data.models ?? []).map((model) => model.id))
    } else {
      discovery = api
        .post<AIProviderValidateResponse>(`/ai/providers/${activeProvider}/validate`, { bot_id: botId })
        .then((data) => data.models ?? [])
    }
    setModels([])
    setModelsLoading(true)
    discovery
      .then((list) => {
        if (requestId !== modelsRequestRef.current) return
        setModels(list)
      })
      .catch(() => {
        if (requestId !== modelsRequestRef.current) return
        setModels([])
      })
      .finally(() => {
        if (requestId === modelsRequestRef.current) setModelsLoading(false)
      })
    // Only the bot and the provider trigger the load; input changes (token,
    // URL, tokenless) invalidate the list instead of re-fetching it.
  }, [loadedBotId, activeProvider])

  const [selectedChannels, setSelectedChannels] = useState<string[]>([])
  const [draftRules, setEscalationRules] = useState<EscalationRule[] | null>(null)
  const escalationRules = draftRules ?? bot?.config?.escalation_rules ?? []

  // An invalid custom URL blocks saving: handleSave only sends a normalized
  // URL, so the edit would otherwise be dropped while the save looks done.
  const customUrlValid = activeProvider !== 'custom' || currentCustomBaseUrl !== ''
  const canSaveModel = validModel && !missingCredential && customUrlValid
  // Validation gating blocks saving only; Test Bot tests the persisted bot.
  const canSave = canSaveModel && !styleNeedsValidation

  // Initialize state when bot loads
  useState(() => {
    if (bot) {
      setSelectedChannels(bot.channels || [])
    }
  })

  const resetModelDraft = () => {
    // The loaded model list stays: the auto-load effect is keyed by bot id +
    // provider and does not run again after a save, and the list always
    // belongs to the active provider. [Validar] refreshes it on demand.
    setSelectedProvider(null)
    setSelectedModel(null)
    setToken('')
    setClearProviderToken(false)
    setCustomTokenless(false)
    setPendingStyleValidation(false)
    setValidatedProbeKey(null)
    setProbeSnapshots(null)
  }

  const updateConfigMutation = useMutation({
    // The global single-retry default would resend the same stale revision
    // echo after a 409 and fail identically; a conflict is not transient.
    retry: (failureCount, error) =>
      failureCount < 1 && !(error instanceof ApiError && error.status === 409),
    mutationFn: async (data: { config: Partial<BotConfig>; bot: SaveBotInput }) => {
      const savedBot = Object.keys(data.bot).length
        ? await api.put<Bot>(`/bots/${botId}`, data.bot)
        : null
      if (Object.keys(data.config).length) {
        try {
          await api.put(`/bots/${botId}/config`, data.config)
        } catch (err) {
          if (!savedBot) throw err
          return { savedBot, remaining: data.config, error: err }
        }
      }
      return null
    },
    onSuccess: async (partial) => {
      const key = queryKeys.bots.detail(botId)
      resetModelDraft()
      if (partial) {
        // Rebase on the first PUT: a retry must not resend the applied credentials.
        queryClient.setQueryData(key, partial.savedBot)
        const { escalation_rules, ...remaining } = partial.remaining
        setConfig(remaining)
        setEscalationRules(escalation_rules ?? null)
        toast({
          title: t('partialSave'),
          description: partial.error instanceof Error ? partial.error.message : String(partial.error),
          variant: 'error',
        })
      } else {
        await queryClient.invalidateQueries({ queryKey: key })
        setConfig({})
        setEscalationRules(null)
        setHasChanges(false)
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.bots.all })
    },
    onError: (err) => {
      toast({
        title: tCommon('error'),
        description: err instanceof Error ? err.message : String(err),
        variant: 'error',
      })
    },
  })

  // Activate/Deactivate mutations
  const activateMutation = useMutation({
    mutationFn: () => api.post(`/bots/${botId}/activate`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.detail(botId) })
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.lists() })
    },
  })

  const deactivateMutation = useMutation({
    mutationFn: () => api.post(`/bots/${botId}/deactivate`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.detail(botId) })
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.lists() })
    },
  })

  // Assign channel mutation
  const assignChannelMutation = useMutation({
    mutationFn: (channelId: string) => api.post(`/bots/${botId}/channels`, { channel_id: channelId }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.detail(botId) })
    },
  })

  // Unassign channel mutation
  const unassignChannelMutation = useMutation({
    mutationFn: (channelId: string) => api.delete(`/bots/${botId}/channels/${channelId}`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.detail(botId) })
    },
  })

  // Test bot mutation
  const testMutation = useMutation({
    mutationFn: (input: BotTestInput) => api.post<BotTestResult>(`/bots/${botId}/test`, input),
    onSuccess: (result) => {
      setTestResult(result)
    },
  })

  // Delete mutation
  const deleteMutation = useMutation({
    mutationFn: () => api.delete(`/bots/${botId}`),
    onSuccess: () => {
      router.push('/bots')
    },
  })

  const handleSave = () => {
    if (!bot || !canSave) return
    const { custom_base_url, custom_api_style, ...generalConfig } = config
    const botPayload: SaveBotInput = {}
    if (activeProvider !== bot.provider) botPayload.provider = activeProvider
    if (activeModel !== bot.model) botPayload.model = activeModel
    if (activeProvider === 'custom') {
      // Endpoint fields are sent only for a genuinely new endpoint edit
      // against the probe/loaded baseline; the canonical URL form is required
      // (host case and default port preserved; the backend rejects the raw
      // form). A partial-save retry rebased on the first PUT therefore stays
      // revision-only.
      const baselineUrl = normalizeBaseUrl(saveBaseline.baseUrlRaw)
      const baselineStyle: CustomAPIStyle =
        saveBaseline.apiStyleRaw === 'responses' ? 'responses' : 'chat_completions'
      const baseUrl = normalizeBaseUrl(custom_base_url ?? '')
      const urlEdited = Boolean(baseUrl && baseUrl !== baselineUrl)
      const styleEdited = bot.provider !== 'custom' || activeCustomApiStyle !== baselineStyle
      if (urlEdited) botPayload.custom_base_url = baseUrl
      if (styleEdited) botPayload.custom_api_style = activeCustomApiStyle
      // Bind the write to the raw snapshots the probe was bound to whenever
      // Save relies on a successful probe — including the preserve-token path
      // where the draft matches its settings — so a concurrent URL/style
      // change is rejected with 409 instead of pairing the write with unprobed
      // settings.
      if (urlEdited || styleEdited || customToken || customTokenless || probeSnapshots) {
        botPayload.original_custom_base_url = saveBaseline.baseUrlRaw
        botPayload.original_custom_api_style = saveBaseline.apiStyleRaw
      }
      if (customTokenless) {
        botPayload.tokenless = true
      } else if (customToken) {
        botPayload.custom_api_key = customToken
      } else {
        // Preserve mode: echo the loaded credential revision so the backend
        // 409s if another session replaced the token since this page's read
        // (the old probe success never tested the new credential).
        botPayload.custom_api_key_revision = saveBaseline.apiKeyRevision
      }
    } else if (clearProviderToken) {
      // Pending clear wins over a stale typed token: the two are mutually
      // exclusive on the backend (typing a token cancels the pending clear).
      botPayload.clear_provider_api_key = true
    } else if (token.trim()) {
      botPayload.provider_api_key = token.trim()
    }
    const draft = { ...generalConfig, escalation_rules: draftRules ?? undefined }
    const configPayload: Partial<BotConfig> = Object.fromEntries(
      Object.entries(draft).filter(([key, value]) => value !== undefined &&
        JSON.stringify(value) !== JSON.stringify(
          bot.config?.[key as keyof BotConfig] ?? (key === 'escalation_rules' ? [] : undefined),
        )),
    )
    updateConfigMutation.mutate({ config: configPayload, bot: botPayload })
  }

  // [Validar] sends the typed token (custom trims it like the old field),
  // when empty the bot's stored credential (bot_id — the backend resolves
  // stored override, then global/env); custom discovery also carries the
  // endpoint URL and, in no-auth mode, tokenless. Success lists the models
  // and keeps the selection while it is still listed; failure clears both.
  const handleValidate = async () => {
    if (!bot) return
    const typedToken = activeProvider === 'custom' ? customToken : token.trim()
    const body: Record<string, string | boolean> = {}
    if (activeProvider === 'custom') {
      body.base_url = currentCustomBaseUrlRaw
      body.api_style = activeCustomApiStyle
      body.bot_id = botId
      if (typedToken) body.api_key = typedToken
      else if (customTokenless) body.tokenless = true
    } else if (typedToken) {
      body.api_key = typedToken
    } else {
      body.bot_id = botId
    }
    const requestId = ++modelsRequestRef.current
    setValidating(true)
    setModelsLoading(true)
    try {
      const data = await api.post<AIProviderValidateResponse>(
        `/ai/providers/${activeProvider}/validate`,
        body,
      )
      if (requestId !== modelsRequestRef.current) return
      const list = data.models ?? []
      setModels(list)
      // A picked model not served by the current list is dropped; the
      // untouched state (null) keeps the bot's saved model selected.
      setSelectedModel((prev) => (prev !== null && !list.includes(prev) ? null : prev))
      if (activeProvider === 'custom') {
        setPendingStyleValidation(true)
        setValidatedProbeKey(currentProbeKey)
        setProbeSnapshots({
          baseUrlRaw: savedCustomBaseUrlRaw,
          apiStyleRaw: savedCustomApiStyleRaw,
          apiKeyRevision: savedCustomApiKeyRevision,
        })
      }
      toast({ title: tBots('tokenAccepted') })
    } catch {
      if (requestId !== modelsRequestRef.current) return
      setModels([])
      setSelectedModel(null)
      setValidatedProbeKey(null)
      setProbeSnapshots(null)
      toast({ title: tBots('tokenRejected'), variant: 'error' })
    } finally {
      if (requestId === modelsRequestRef.current) {
        setValidating(false)
        setModelsLoading(false)
      }
    }
  }

  // Clearing a stored token: non-custom sends clear_provider_api_key on the
  // update; custom has no such flag, so clearing switches the endpoint to the
  // no-auth mode (tokenless), the existing contract.
  const handleClearSavedToken = () => {
    if (activeProvider === 'custom') {
      setCustomTokenless(true)
    } else {
      setClearProviderToken(true)
    }
    setToken('')
    clearDiscovery()
    setHasChanges(true)
  }

  const handleTest = () => {
    if (testMessage.trim()) {
      testMutation.mutate({ message: testMessage })
    }
  }

  const addEscalationRule = () => {
    const newRule: EscalationRule = {
      id: `rule_${Date.now()}`,
      type: 'keyword',
      value: '',
      priority: escalationRules.length + 1,
    }
    setEscalationRules([...escalationRules, newRule])
    setHasChanges(true)
  }

  const updateEscalationRule = (index: number, updates: Partial<EscalationRule>) => {
    const updated = [...escalationRules]
    updated[index] = { ...updated[index], ...updates }
    setEscalationRules(updated)
    setHasChanges(true)
  }

  const removeEscalationRule = (index: number) => {
    setEscalationRules(escalationRules.filter((_, i) => i !== index))
    setHasChanges(true)
  }

  if (isLoading) {
    return (
      <div className="flex flex-col h-full">
        <Header title={t('configuration')} />
        <div className="p-6 space-y-4">
          <Skeleton className="h-8 w-64" />
          <Skeleton className="h-[400px] w-full" />
        </div>
      </div>
    )
  }

  if (!bot) {
    return (
      <div className="flex flex-col h-full">
        <Header title={t('notFound')} />
        <div className="p-6">
          <Card>
            <CardContent className="py-12 text-center">
              <EmptyArt icon={BotIcon} className="mx-auto mb-5" />
              <p className="mt-4 text-lg font-medium">{t('notFoundDesc')}</p>
              <Button className="mt-4" onClick={() => router.push('/bots')}>
                <ArrowLeft className="h-4 w-4 mr-2" />
                {t('backToBots')}
              </Button>
            </CardContent>
          </Card>
        </div>
      </div>
    )
  }

  return (
    <div className="flex flex-col h-full">
      <Header title={bot.name} />

      <div className="p-6 space-y-6 overflow-auto">
        {/* Header Actions */}
        <div className="flex items-center justify-between">
          <Button variant="ghost" onClick={() => router.push('/bots')}>
            <ArrowLeft className="h-4 w-4 mr-2" />
            {t('backToBots')}
          </Button>
          <div className="flex items-center gap-2">
            <Button
              variant="outline"
              onClick={() => setTestDialogOpen(true)}
              disabled={!canSaveModel}
            >
              <TestTube className="h-4 w-4 mr-2" />
              {tBots('testBot')}
            </Button>
            {bot.status === 'active' ? (
              <Button variant="outline" onClick={() => deactivateMutation.mutate()}>
                <Pause className="h-4 w-4 mr-2" />
                {tBots('deactivate')}
              </Button>
            ) : (
              <Button variant="outline" onClick={() => activateMutation.mutate()}>
                <Play className="h-4 w-4 mr-2" />
                {tBots('activate')}
              </Button>
            )}
            <Button onClick={handleSave} disabled={!hasChanges || !canSave || updateConfigMutation.isPending}>
              <Save className="h-4 w-4 mr-2" />
              {updateConfigMutation.isPending ? t('saving') : t('saveChanges')}
            </Button>
          </div>
        </div>

        {/* Status Card */}
        <Card>
          <CardContent className="py-4">
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-4">
                <div className="flex h-12 w-12 items-center justify-center rounded-lg bg-primary/10">
                  <BotIcon className="h-6 w-6 text-primary" />
                </div>
                <div>
                  <h2 className="text-lg font-semibold">{bot.name}</h2>
                  <p className="text-sm text-muted-foreground">
                    {providers.find((provider) => provider.name === bot.provider)?.label ?? bot.provider} / {bot.model}
                  </p>
                </div>
              </div>
              <Badge variant={bot.status === 'active' ? 'success' : 'secondary'} className="text-sm">
                {bot.status === 'active' ? t('active') : t('inactive')}
              </Badge>
            </div>
          </CardContent>
        </Card>

        {/* Configuration Tabs */}
        <div inert={updateConfigMutation.isPending}>
        <Tabs value={activeTab} onValueChange={setActiveTab}>
          <TabsList className="grid w-full grid-cols-5">
            <TabsTrigger value="general" className="gap-2">
              <Settings className="h-4 w-4" />
              {t('tabGeneral')}
            </TabsTrigger>
            <TabsTrigger value="prompts" className="gap-2">
              <BotIcon className="h-4 w-4" />
              {t('tabPrompts')}
            </TabsTrigger>
            <TabsTrigger value="channels" className="gap-2">
              <Radio className="h-4 w-4" />
              {t('tabChannels')}
            </TabsTrigger>
            <TabsTrigger value="knowledge" className="gap-2">
              <BookOpen className="h-4 w-4" />
              {t('tabKnowledge')}
            </TabsTrigger>
            <TabsTrigger value="escalation" className="gap-2">
              <Zap className="h-4 w-4" />
              {t('tabEscalation')}
            </TabsTrigger>
          </TabsList>

          {/* General Tab */}
          <TabsContent value="general" className="mt-4">
            <TabScrollContent>
              <Card>
              <CardHeader>
                <CardTitle>{t('modelSettings')}</CardTitle>
                <CardDescription>{t('configureModel')}</CardDescription>
              </CardHeader>
              <CardContent className="space-y-6">
                <div className="space-y-2">
                  <Label>{t('aiProvider')}</Label>
                  <Select
                    value={activeProvider}
                    onValueChange={(value: AIProvider) => {
                      if (value === 'custom' || activeProvider === 'custom') {
                        setPendingStyleValidation(true)
                        setValidatedProbeKey(null)
                      }
                      if (value === 'custom') {
                        // Returning to custom restores the saved style instead of
                        // keeping an abandoned unsaved draft.
                        setConfig((prev) => {
                          if (prev.custom_api_style === undefined) return prev
                          const next = { ...prev }
                          delete next.custom_api_style
                          return next
                        })
                      }
                      setSelectedProvider(value)
                      // Switching provider clears the typed token, the listed
                      // models and the selection; the previous provider's
                      // stored token is not inherited (the backend clears it
                      // on save).
                      setToken('')
                      setClearProviderToken(false)
                      clearDiscovery()
                      setHasChanges(true)
                    }}
                  >
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {providers.map((provider) => (
                        <SelectItem key={provider.name} value={provider.name}>
                          {provider.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>

                {activeProvider === 'custom' && (
                  <CustomApiStyleField
                    value={activeCustomApiStyle}
                    legacyNote={!hasSavedCustomApiStyle}
                    onChange={(style) => {
                      clearDiscovery()
                      setConfig({ ...config, custom_api_style: style })
                      setPendingStyleValidation(true)
                      setValidatedProbeKey(null)
                      setHasChanges(true)
                    }}
                  />
                )}

                <div className="space-y-4">
                  {activeProvider === 'custom' && (
                    <div className="space-y-2">
                      <Label>{t('customBaseUrl')}</Label>
                      <Input
                        type="url"
                        placeholder="https://api.exemplo.com/v1"
                        value={config.custom_base_url ?? bot.config?.custom_base_url ?? ''}
                        onChange={(e) => {
                          clearDiscovery()
                          setConfig({ ...config, custom_base_url: e.target.value })
                          setHasChanges(true)
                        }}
                      />
                    </div>
                  )}
                  <ProviderTokenField
                    label={tBots('providerToken')}
                    optionalLabel={tBots('providerTokenOptional')}
                    value={token}
                    onValueChange={(value) => {
                      setToken(value)
                      // A typed token replaces a pending clear: the backend
                      // rejects clear + new key together.
                      setClearProviderToken(false)
                      clearDiscovery()
                      setHasChanges(true)
                    }}
                    onValidate={() => void handleValidate()}
                    validating={validating}
                    disabled={customTokenless}
                    // Tokenless custom discovery does not use the typed token:
                    // [Validar] stays clickable (tokenless branch) while the
                    // input remains disabled.
                    validateDisabled={false}
                    optional={selectedProviderInfo?.credential_policy === 'optional'}
                    placeholder={t('customApiKeyKeepPlaceholder')}
                    statusText={tokenStatusText}
                    onClearSavedToken={canClearSavedToken ? handleClearSavedToken : undefined}
                    clearSavedTokenLabel={tBots('clearBotToken')}
                  />
                  {activeProvider === 'custom' && (
                    <div className="flex items-center justify-between rounded-lg border p-3">
                      <Label>{t('customTokenless')}</Label>
                      <Switch
                        checked={customTokenless}
                        onCheckedChange={(checked) => {
                          setCustomTokenless(checked)
                          if (checked) setToken('')
                          clearDiscovery()
                          setHasChanges(true)
                        }}
                      />
                    </div>
                  )}
                </div>

                <div className="space-y-2">
                  <Label>{t('model')}</Label>
                  <ModelCombobox
                    models={modelOptions}
                    value={activeModel}
                    onChange={(model) => {
                      setSelectedModel(model)
                      setHasChanges(true)
                    }}
                    placeholder={tBots('modelPlaceholder')}
                    emptyText={tBots('noModelsFound')}
                    clearLabel={tBots('clearModel')}
                    loading={modelsLoading}
                  />
                </div>

                <div className="space-y-2">
                  <Label>{t('temperature')}: {config.temperature ?? bot.config?.temperature ?? 0.7}</Label>
                  <Slider
                    value={[config.temperature ?? bot.config?.temperature ?? 0.7]}
                    onValueChange={([value]) => {
                      setConfig({ ...config, temperature: value })
                      setHasChanges(true)
                    }}
                    min={0}
                    max={1}
                    step={0.1}
                  />
                  <p className="text-xs text-muted-foreground">
                    {t('temperatureDesc')}
                  </p>
                </div>

                <div className="grid grid-cols-2 gap-4">
                  <div className="space-y-2">
                    <Label>{t('maxTokens')}</Label>
                    <Input
                      type="number"
                      value={config.max_tokens ?? effectiveSavedMaxTokens(bot.config?.max_tokens)}
                      onChange={(e) => {
                        setConfig({ ...config, max_tokens: parseInt(e.target.value) })
                        setHasChanges(true)
                      }}
                    />
                  </div>
                  <div className="space-y-2">
                    <Label>{t('confidenceThreshold')}</Label>
                    <Input
                      type="number"
                      step="0.1"
                      min="0"
                      max="1"
                      value={config.confidence_threshold ?? bot.config?.confidence_threshold ?? 0.7}
                      onChange={(e) => {
                        setConfig({ ...config, confidence_threshold: parseFloat(e.target.value) })
                        setHasChanges(true)
                      }}
                    />
                  </div>
                </div>
              </CardContent>
              </Card>
            </TabScrollContent>
          </TabsContent>

          {/* Prompts Tab */}
          <TabsContent value="prompts" className="mt-4">
            <TabScrollContent>
              <Card>
              <CardHeader>
                <CardTitle>{t('systemPrompt')}</CardTitle>
                <CardDescription>{t('definePersonality')}</CardDescription>
              </CardHeader>
              <CardContent>
                <Textarea
                  rows={8}
                  placeholder={t('systemPromptPlaceholder')}
                  value={config.system_prompt ?? bot.config?.system_prompt ?? ''}
                  onChange={(e) => {
                    setConfig({ ...config, system_prompt: e.target.value })
                    setHasChanges(true)
                  }}
                />
              </CardContent>
            </Card>

            <div className="grid grid-cols-2 gap-4">
              <Card>
                <CardHeader>
                  <CardTitle>{t('welcomeMessage')}</CardTitle>
                  <CardDescription>{t('welcomeMessageDesc')}</CardDescription>
                </CardHeader>
                <CardContent>
                  <Textarea
                    rows={4}
                    placeholder={t('welcomeMessagePlaceholder')}
                    value={config.welcome_message ?? bot.config?.welcome_message ?? ''}
                    onChange={(e) => {
                      setConfig({ ...config, welcome_message: e.target.value })
                      setHasChanges(true)
                    }}
                  />
                </CardContent>
              </Card>

              <Card>
                <CardHeader>
                  <CardTitle>{t('fallbackMessage')}</CardTitle>
                  <CardDescription>{t('fallbackMessageDesc')}</CardDescription>
                </CardHeader>
                <CardContent>
                  <Textarea
                    rows={4}
                    placeholder={t('fallbackMessagePlaceholder')}
                    value={config.fallback_message ?? bot.config?.fallback_message ?? ''}
                    onChange={(e) => {
                      setConfig({ ...config, fallback_message: e.target.value })
                      setHasChanges(true)
                    }}
                  />
                </CardContent>
              </Card>
              </div>
            </TabScrollContent>
          </TabsContent>

          {/* Channels Tab */}
          <TabsContent value="channels" className="mt-4">
            <TabScrollContent>
              <Card>
              <CardHeader>
                <CardTitle>{t('assignedChannels')}</CardTitle>
                <CardDescription>{t('assignedChannelsDesc')}</CardDescription>
              </CardHeader>
              <CardContent>
                <div className="space-y-3">
                  {channels.map((channel) => {
                    const isAssigned = bot.channels?.includes(channel.id)
                    return (
                      <div
                        key={channel.id}
                        className={cn(
                          'flex items-center justify-between gap-3 rounded-lg border p-3',
                          isAssigned ? 'border-primary bg-primary/5' : 'border-border'
                        )}
                      >
                        <div className="flex min-w-0 items-center gap-3">
                          <Radio className="h-5 w-5 shrink-0 text-muted-foreground" />
                          <div className="min-w-0">
                            <p className="truncate font-medium">{channel.name}</p>
                            <p className="truncate text-xs text-muted-foreground">{channel.type}</p>
                          </div>
                        </div>
                        {isAssigned ? (
                          <Button
                            variant="outline"
                            size="sm"
                            className="shrink-0"
                            onClick={() => unassignChannelMutation.mutate(channel.id)}
                          >
                            <X className="h-4 w-4 mr-1" />
                            {tCommon('remove')}
                          </Button>
                        ) : (
                          <Button
                            variant="outline"
                            size="sm"
                            className="shrink-0"
                            onClick={() => assignChannelMutation.mutate(channel.id)}
                          >
                            <Plus className="h-4 w-4 mr-1" />
                            {t('assign')}
                          </Button>
                        )}
                      </div>
                    )
                  })}
                  {channels.length === 0 && (
                    <p className="text-center text-muted-foreground py-4">
                      {t('noChannelsAvailable')}
                    </p>
                  )}
                </div>
              </CardContent>
              </Card>
            </TabScrollContent>
          </TabsContent>

          {/* Knowledge Tab */}
          <TabsContent value="knowledge" className="mt-4">
            <TabScrollContent>
              <Card>
              <CardHeader>
                <CardTitle>{t('knowledgeBases')}</CardTitle>
                <CardDescription>{t('knowledgeBasesDesc')}</CardDescription>
              </CardHeader>
              <CardContent>
                <div className="space-y-3">
                  {knowledgeBases.map((kb) => {
                    const isLinked = (config.knowledge_base_ids ?? bot.config?.knowledge_base_ids ?? []).includes(kb.id)
                    return (
                      <div
                        key={kb.id}
                        className={cn(
                          'flex items-center justify-between p-3 rounded-lg border',
                          isLinked ? 'border-primary bg-primary/5' : 'border-border'
                        )}
                      >
                        <div className="flex items-center gap-3">
                          <BookOpen className="h-5 w-5 text-muted-foreground" />
                          <div>
                            <p className="font-medium">{kb.name}</p>
                            <p className="text-xs text-muted-foreground">
                              {kb.item_count} {t('items')} · {kb.type}
                            </p>
                          </div>
                        </div>
                        <Button
                          variant="outline"
                          size="sm"
                          onClick={() => {
                            const currentIds = config.knowledge_base_ids ?? bot.config?.knowledge_base_ids ?? []
                            const newIds = isLinked
                              ? currentIds.filter((id) => id !== kb.id)
                              : [...currentIds, kb.id]
                            setConfig({ ...config, knowledge_base_ids: newIds })
                            setHasChanges(true)
                          }}
                        >
                          {isLinked ? (
                            <>
                              <X className="h-4 w-4 mr-1" />
                              {t('unlink')}
                            </>
                          ) : (
                            <>
                              <Plus className="h-4 w-4 mr-1" />
                              {t('link')}
                            </>
                          )}
                        </Button>
                      </div>
                    )
                  })}
                  {knowledgeBases.length === 0 && (
                    <p className="text-center text-muted-foreground py-4">
                      {t('noKbAvailable')}
                    </p>
                  )}
                </div>
              </CardContent>
              </Card>
            </TabScrollContent>
          </TabsContent>

          {/* Escalation Tab */}
          <TabsContent value="escalation" className="mt-4">
            <TabScrollContent>
              <Card>
              <CardHeader>
                <div className="flex items-center justify-between">
                  <div>
                    <CardTitle>{t('escalationRules')}</CardTitle>
                    <CardDescription>{t('escalationRulesDesc')}</CardDescription>
                  </div>
                  <Button onClick={addEscalationRule}>
                    <Plus className="h-4 w-4 mr-2" />
                    {t('addRule')}
                  </Button>
                </div>
              </CardHeader>
              <CardContent>
                <div className="space-y-4">
                  {escalationRules.map((rule, index) => (
                    <div key={rule.id} className="flex items-start gap-4 p-4 rounded-lg border">
                      <div className="flex-1 grid grid-cols-3 gap-4">
                        <div className="space-y-2">
                          <Label>{t('ruleType')}</Label>
                          <Select
                            value={rule.type}
                            onValueChange={(value: EscalationRuleType) =>
                              updateEscalationRule(index, { type: value })
                            }
                          >
                            <SelectTrigger>
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              {escalationRuleTypes.map((type) => (
                                <SelectItem key={type.value} value={type.value}>
                                  {type.label}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </div>
                        {(rule.type === 'keyword' || rule.type === 'intent') && (
                          <div className="space-y-2">
                            <Label>{t('value')}</Label>
                            <Input
                              placeholder={rule.type === 'keyword' ? 'angry, refund, cancel' : 'complaint, cancellation'}
                              value={rule.value || ''}
                              onChange={(e) => updateEscalationRule(index, { value: e.target.value })}
                            />
                          </div>
                        )}
                        <div className="space-y-2">
                          <Label>{t('messageOptional')}</Label>
                          <Input
                            placeholder={t('escalationMsgPlaceholder')}
                            value={rule.message || ''}
                            onChange={(e) => updateEscalationRule(index, { message: e.target.value })}
                          />
                        </div>
                      </div>
                      <Button
                        variant="ghost"
                        size="icon"
                        className="text-destructive"
                        onClick={() => removeEscalationRule(index)}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </div>
                  ))}
                  {escalationRules.length === 0 && (
                    <p className="text-center text-muted-foreground py-8">
                      {t('noEscalationRules')}
                    </p>
                  )}
                </div>
              </CardContent>
              </Card>
            </TabScrollContent>
          </TabsContent>
        </Tabs>
        </div>

        {/* Danger Zone */}
        <Card className="border-destructive/50">
          <CardHeader className="py-3">
            <CardTitle className="text-base text-destructive">{t('dangerZone')}</CardTitle>
            <CardDescription className="text-xs">{t('irreversibleActions')}</CardDescription>
          </CardHeader>
          <CardContent className="flex items-center justify-between gap-3 py-3 pt-0">
            <p className="text-xs text-muted-foreground">
              {t('deletePermanently')}
            </p>
            <Button
              variant="destructive"
              size="sm"
              onClick={() => {
                if (confirm(t('deleteConfirm'))) {
                  deleteMutation.mutate()
                }
              }}
            >
              <Trash2 className="h-4 w-4 mr-2" />
              {tBots('deleteBot')}
            </Button>
          </CardContent>
        </Card>
      </div>

      {/* Test Dialog */}
      <Dialog open={testDialogOpen} onOpenChange={setTestDialogOpen}>
        <DialogContent className="sm:max-w-[600px]">
          <DialogHeader>
            <DialogTitle>{t('testBotTitle')}</DialogTitle>
            <DialogDescription>
              {t('testBotDesc')}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <div className="flex gap-2">
              <Input
                placeholder={t('typeMessage')}
                value={testMessage}
                onChange={(e) => setTestMessage(e.target.value)}
                onKeyDown={(e) => e.key === 'Enter' && handleTest()}
              />
              <Button onClick={handleTest} disabled={testMutation.isPending || !testMessage.trim()}>
                <Send className="h-4 w-4" />
              </Button>
            </div>
            {testResult && (
              <Card>
                <CardContent className="pt-4 space-y-3">
                  <div>
                    <Label className="text-xs text-muted-foreground">{t('response')}</Label>
                    <p className="mt-1">{testResult.response}</p>
                  </div>
                  <div className="flex gap-4 text-sm">
                    <div>
                      <Label className="text-xs text-muted-foreground">{t('confidence')}</Label>
                      <p className="font-mono">{(testResult.confidence * 100).toFixed(1)}%</p>
                    </div>
                    {testResult.intent && (
                      <div>
                        <Label className="text-xs text-muted-foreground">{t('intent')}</Label>
                        <p>{testResult.intent}</p>
                      </div>
                    )}
                    <div>
                      <Label className="text-xs text-muted-foreground">{t('shouldEscalate')}</Label>
                      <p>{testResult.should_escalate ? tCommon('yes') : tCommon('no')}</p>
                    </div>
                  </div>
                </CardContent>
              </Card>
            )}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setTestDialogOpen(false)}>
              {tCommon('close')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
