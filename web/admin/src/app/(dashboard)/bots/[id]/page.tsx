'use client'

import { EmptyArt } from '@/components/ui/empty-art'
import { useEffect, useLayoutEffect, useState, type ReactNode } from 'react'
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
import { BotModelFields } from '@/components/bot-model-fields'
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
import { useToast } from '@/hooks/use-toast'
import { useBotModelDiscovery } from '@/hooks/use-bot-model-discovery'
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
  // the provider and custom destination it was typed for, so a refetch cannot
  // send it to another one.
  const [tokenDraft, setTokenDraft] = useState<{
    provider: AIProvider
    destination: string
    value: string
  } | null>(null)
  // Pending "remove bot token": non-custom sends clear_provider_api_key;
  // custom switches the endpoint to tokenless. Bound like the token draft so
  // a refetch that moves the provider or destination drops it.
  const [clearDraft, setClearDraft] = useState<{
    provider: AIProvider
    destination: string
    kind: 'provider' | 'custom'
  } | null>(null)
  // null = untouched (the bot's saved model is selected); '' = user cleared
  // it; anything else = a model picked from the list.
  const [selectedModel, setSelectedModel] = useState<string | null>(null)

  // Local state for editing
  const [config, setConfig] = useState<Partial<BotConfig>>({})
  const [pendingStyleValidation, setPendingStyleValidation] = useState(false)
  const [validatedProbeKey, setValidatedProbeKey] = useState<string | null>(null)
  const [probeSnapshots, setProbeSnapshots] = useState<EndpointSnapshot | null>(null)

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
  // Legacy compatibility note only applies to bots originally saved as custom
  // without an API style; a converted non-custom bot must show the normal help.
  const customApiStyleLegacyNote = bot?.provider === 'custom' && !hasSavedCustomApiStyle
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
  const savedCustomBaseUrlKey = savedCustomBaseUrl || savedCustomBaseUrlRaw.trim()
  const customDestinationChanged = customDestination !== savedCustomBaseUrlKey
  const tokenDestination = activeProvider === 'custom' ? customDestination : ''
  // Guard the refetch render itself, then discard the drafts so switching
  // back cannot revive them.
  const token = tokenDraft?.provider === activeProvider && tokenDraft.destination === tokenDestination
    ? tokenDraft.value
    : ''
  const setToken = (value: string) =>
    setTokenDraft(value ? { provider: activeProvider, destination: tokenDestination, value } : null)
  const clearKind =
    clearDraft?.provider === activeProvider && clearDraft.destination === tokenDestination
      ? clearDraft.kind
      : null
  const clearProviderToken = activeProvider !== 'custom' && clearKind === 'provider'
  const clearCustomToken = activeProvider === 'custom' && clearKind === 'custom'
  const setPendingClear = (kind: 'provider' | 'custom') =>
    setClearDraft({ provider: activeProvider, destination: tokenDestination, kind })
  useEffect(() => {
    setTokenDraft(null)
    setClearDraft(null)
  }, [activeProvider, tokenDestination])
  // The backend PUT treats the reserved redaction marker as "keep the stored
  // token"; never probe, gate or save it as a literal credential (any provider).
  const typedToken = token.trim() === '__redacted__' ? '' : token.trim()
  // Custom empty token: the stored token is preserved only for the same
  // destination. A new destination or "Remove bot token" runs tokenless; a
  // typed token always wins and cancels the tokenless mode.
  const customTokenless =
    activeProvider === 'custom' &&
    !typedToken &&
    (clearCustomToken || customDestinationChanged)
  // An unprobed draft may keep the persisted model and credential, but not
  // silently move them to a different destination. In keep-stored mode the
  // key also carries the loaded credential revision; a typed token or
  // tokenless is its own credential and needs no revision binding.
  const savedProbeKey = JSON.stringify([
    savedCustomBaseUrlKey, '', false, savedCustomApiStyle,
    savedCustomApiKeyRevision,
  ])
  const currentProbeKey = JSON.stringify([
    customDestination,
    typedToken,
    customTokenless,
    activeCustomApiStyle,
    typedToken === '' && !customTokenless ? savedCustomApiKeyRevision : 0,
  ])
  const styleNeedsValidation =
    activeProvider === 'custom' &&
    (pendingStyleValidation || currentProbeKey !== savedProbeKey) &&
    validatedProbeKey !== currentProbeKey

  const discovery = useBotModelDiscovery({
    onSuccess: (list) => {
      // A picked model not served by the current list is dropped; the
      // untouched state (null) keeps the bot's saved model selected and the
      // saved model stays offered through modelOptions.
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
    },
    onError: () => {
      setSelectedModel(null)
      setValidatedProbeKey(null)
      setProbeSnapshots(null)
    },
    onClear: () => {
      setSelectedModel(null)
      setValidatedProbeKey(null)
      setProbeSnapshots(null)
    },
  })

  // Last persisted provider/destination seen; a background refetch that moves
  // either (and no explicit user draft pins it) resets the listed models,
  // the pending pick and the probe state before any click can use them.
  const [lastDestination, setLastDestination] = useState<{
    provider: AIProvider
    baseUrlKey: string
  } | null>(null)
  const destinationRefetched = lastDestination !== null && (
    (selectedProvider === null && lastDestination.provider !== activeProvider) ||
    (activeProvider === 'custom' &&
      !config.custom_base_url?.trim() &&
      lastDestination.baseUrlKey !== savedCustomBaseUrlKey)
  )
  useLayoutEffect(() => {
    if (!bot || (lastDestination?.provider === activeProvider &&
      lastDestination.baseUrlKey === savedCustomBaseUrlKey)) return
    setLastDestination({ provider: activeProvider, baseUrlKey: savedCustomBaseUrlKey })
    if (!destinationRefetched) return
    setTokenDraft(null)
    setClearDraft(null)
    discovery.clearDiscovery()
  }, [bot, lastDestination, activeProvider, savedCustomBaseUrlKey, destinationRefetched])
  // The saved model stays selectable even when the listing fails: it is
  // offered as an option while it is the model saved for this provider.
  const modelOptions =
    bot && activeProvider === bot.provider && bot.model && !discovery.models.includes(bot.model)
      ? [bot.model, ...discovery.models]
      : discovery.models
  const validModel =
    activeModel !== '' && (discovery.models.includes(activeModel) || activeModel === savedModel)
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
    activeProvider === 'custom'
      ? savedCustomToken && !customTokenless && !customDestinationChanged
      : hasOwnToken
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
    !typedToken &&
    !hasOwnToken

  const [selectedChannels, setSelectedChannels] = useState<string[]>([])
  const [draftRules, setEscalationRules] = useState<EscalationRule[] | null>(null)
  const escalationRules = draftRules ?? bot?.config?.escalation_rules ?? []

  // An invalid custom URL blocks saving: handleSave only sends a normalized
  // URL, so the edit would otherwise be dropped while the save looks done.
  const customUrlValid = activeProvider !== 'custom' || currentCustomBaseUrl !== ''
  const canSaveModel = validModel && !missingCredential
  // Validation gating blocks saving only; Test Bot tests the persisted bot.
  const canSave = canSaveModel && customUrlValid && !styleNeedsValidation

  // Initialize state when bot loads
  useState(() => {
    if (bot) {
      setSelectedChannels(bot.channels || [])
    }
  })

  const resetModelDraft = () => {
    // Invalidate in-flight discovery so a late answer cannot restore models,
    // snapshots or emit a toast after the reset; the listed models stay and
    // are refreshed on demand by [View models].
    discovery.invalidateDiscovery()
    setSelectedProvider(null)
    setSelectedModel(null)
    setToken('')
    setClearDraft(null)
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
    onMutate: () => setTestResult(null),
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
      if (urlEdited || styleEdited || typedToken || customTokenless || probeSnapshots) {
        botPayload.original_custom_base_url = saveBaseline.baseUrlRaw
        botPayload.original_custom_api_style = saveBaseline.apiStyleRaw
      }
      if (customTokenless) {
        botPayload.tokenless = true
      } else if (typedToken) {
        botPayload.custom_api_key = typedToken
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
    } else if (typedToken) {
      botPayload.provider_api_key = typedToken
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

  // [View models] is the single validation/listing action: the shared hook
  // builds the request, guards stale responses and shows the error toast.
  const handleViewModels = () => {
    if (!bot) return
    // A pending non-custom removal has no effective typed token: omit bot_id
    // so validation uses the global/env credential the save will leave active
    // instead of the stored override that is about to be cleared.
    const omitBotId = activeProvider !== 'custom' && clearProviderToken && !typedToken
    void discovery.discoverModels({
      provider: activeProvider,
      token: typedToken,
      botId: omitBotId ? undefined : botId,
      baseUrl: currentCustomBaseUrlRaw,
      apiStyle: activeCustomApiStyle,
      tokenless: customTokenless,
    })
  }

  const handleProviderChange = (value: AIProvider) => {
    if (value === 'custom' || activeProvider === 'custom') {
      setPendingStyleValidation(true)
      setValidatedProbeKey(null)
    }
    if (value === 'custom') {
      // Returning to custom restores the saved style instead of keeping an
      // abandoned unsaved draft; a bot without a saved style uses the parent
      // default (Chat Completions).
      setConfig((prev) => {
        if (prev.custom_api_style === undefined) return prev
        const next = { ...prev }
        delete next.custom_api_style
        return next
      })
    }
    setSelectedProvider(value)
    // Switching provider clears the typed token, pending clear flags, the
    // listed models and the selection; the previous provider's stored token
    // is not inherited (the backend clears it on save).
    setToken('')
    setClearDraft(null)
    discovery.clearDiscovery()
    setHasChanges(true)
  }

  const handleCustomApiStyleChange = (style: CustomAPIStyle) => {
    discovery.clearDiscovery()
    setConfig({ ...config, custom_api_style: style })
    setPendingStyleValidation(true)
    setValidatedProbeKey(null)
    setHasChanges(true)
  }

  const handleCustomBaseUrlChange = (value: string) => {
    discovery.clearDiscovery()
    setConfig({ ...config, custom_base_url: value })
    setHasChanges(true)
  }

  const handleTokenChange = (value: string) => {
    setToken(value)
    // Only an effective credential replaces a pending clear/tokenless mode:
    // whitespace and the redaction marker (any provider) keep the clear.
    const effective = value.trim() === '__redacted__' ? '' : value.trim()
    if (effective) {
      setClearDraft(null)
    }
    discovery.clearDiscovery()
    setHasChanges(true)
  }

  // Clearing a stored token: non-custom sends clear_provider_api_key on the
  // update; custom has no such flag, so clearing switches the endpoint to
  // tokenless, the existing contract.
  const handleClearSavedToken = () => {
    if (activeProvider === 'custom') {
      setPendingClear('custom')
    } else {
      setPendingClear('provider')
    }
    setToken('')
    discovery.clearDiscovery()
    setHasChanges(true)
  }

  const handleTest = () => {
    if (testMutation.isPending) return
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
                <BotModelFields
                  providers={providers}
                  provider={activeProvider}
                  onProviderChange={handleProviderChange}
                  customBaseUrl={config.custom_base_url ?? bot.config?.custom_base_url ?? ''}
                  onCustomBaseUrlChange={handleCustomBaseUrlChange}
                  customApiStyle={activeCustomApiStyle}
                  onCustomApiStyleChange={handleCustomApiStyleChange}
                  customApiStyleLegacyNote={customApiStyleLegacyNote}
                  token={token}
                  onTokenChange={handleTokenChange}
                  tokenStatusText={tokenStatusText}
                  onClearSavedToken={canClearSavedToken ? handleClearSavedToken : undefined}
                  clearSavedTokenLabel={tBots('clearBotToken')}
                  models={modelOptions}
                  model={activeModel}
                  onModelChange={(model) => {
                    setSelectedModel(model)
                    setHasChanges(true)
                  }}
                  modelsLoading={discovery.loading}
                  onViewModels={handleViewModels}
                />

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
                    <p className="mt-1">{testResult.content}</p>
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
