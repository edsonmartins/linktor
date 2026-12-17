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
import { api } from '@/lib/api'
import { queryKeys } from '@/lib/query'
import type {
  Bot,
  BotConfig,
  BotTestInput,
  BotTestResult,
  Channel,
  KnowledgeBase,
  PaginatedResponse,
  EscalationRule,
  EscalationRuleType,
  AIProvider,
  UpdateBotInput,
} from '@/types'

/**
 * AI Provider configurations
 */
const providerConfigs: Record<AIProvider, { label: string; models: string[] }> = {
  openai: {
    label: 'OpenAI',
    models: ['gpt-4', 'gpt-4-turbo', 'gpt-3.5-turbo'],
  },
  anthropic: {
    label: 'Anthropic',
    models: ['claude-3-opus', 'claude-3-sonnet', 'claude-3-haiku'],
  },
  ollama: {
    label: 'Ollama (Local)',
    models: ['llama2', 'mistral', 'codellama'],
  },
  custom: {
    label: 'Custom',
    models: [],
  },
  openrouter: {
    label: 'OpenRouter',
    models: ['openai/gpt-4o-mini', 'openai/gpt-6.3-astra', 'deepseek/deepseek-v4.1-flash-1214'],
  },
  'opencode-go': {
    label: 'Opencode Go',
    models: ['deepseek-v4.1-flash', 'deepseek-v4-pro', 'glm-5.3'],
  },
  'opencode-zen': {
    label: 'Opencode Zen',
    models: ['deepseek-v4.1-flash-free', 'claude-sonnet-4-6'],
  },
}

// Providers whose model list is served dynamically by the backend; the static
// list above is only their fallback.
const DYNAMIC_MODEL_PROVIDERS: AIProvider[] = ['openrouter', 'opencode-go', 'opencode-zen']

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
  const [customToken, setCustomToken] = useState('')
  const [customTokenless, setCustomTokenless] = useState(false)
  const [customModels, setCustomModels] = useState<string[] | null>(null)
  const [modelsLoading, setModelsLoading] = useState(false)
  const [selectedModel, setSelectedModel] = useState<string | null>(null)
  const modelsRequestRef = useRef(0)
  // Catalog key (`botId:provider`) whose models are currently loaded; only a
  // key change clears customModels.
  const loadedCatalogKeyRef = useRef<string | null>(null)

  // Invalidate listed models and discard in-flight responses tied to previous
  // endpoint/token inputs.
  const invalidateCustomModels = () => {
    modelsRequestRef.current += 1
    setCustomModels(null)
    setModelsLoading(false)
  }

  const fetchDynamicModels = async (provider: AIProvider, catalogKey: string) => {
    const requestId = ++modelsRequestRef.current
    if (loadedCatalogKeyRef.current !== catalogKey) {
      // Clear the catalog only when it belongs to another bot or provider; a
      // save that changes the bot object keeps this key.
      loadedCatalogKeyRef.current = catalogKey
      setCustomModels(null)
    }
    setModelsLoading(true)
    try {
      const data = await api.get<{ models: string[] }>(`/ai/providers/${provider}/models`)
      if (requestId !== modelsRequestRef.current) return
      const models = data.models ?? []
      if (models.length > 0) setCustomModels(models)
    } catch {
      // keep the loaded catalog or the static fallback
    } finally {
      if (requestId === modelsRequestRef.current) setModelsLoading(false)
    }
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

  const activeProvider: AIProvider = selectedProvider ?? bot?.provider ?? 'openai'
  const modelForSelection = (selected: string | null): string =>
    selected ?? (bot && activeProvider === bot.provider ? bot.model : '')
  const activeModel = modelForSelection(selectedModel)
  // Sem consulta (null) o modelo salvo vale; com consulta, só modelo listado ([] desabilita).
  const activeCustomModel =
    activeProvider === 'custom' && (customModels === null || customModels.includes(activeModel))
      ? activeModel
      : ''
  const customModelOptions = customModels === null ? (activeCustomModel ? [activeCustomModel] : []) : customModels

  // Load the active dedicated provider's catalog on open and on provider
  // switch. Keyed by the loaded bot id + effective provider, NOT the whole
  // bot object: a save that replaces the bot reference must not re-fetch or
  // clear the catalog.
  const loadedBotId = bot?.id
  useEffect(() => {
    if (!loadedBotId || !DYNAMIC_MODEL_PROVIDERS.includes(activeProvider)) return
    void fetchDynamicModels(activeProvider, `${loadedBotId}:${activeProvider}`)
  }, [loadedBotId, activeProvider])

  // Local state for editing
  const [config, setConfig] = useState<Partial<BotConfig>>({})
  const [selectedChannels, setSelectedChannels] = useState<string[]>([])
  const [draftRules, setEscalationRules] = useState<EscalationRule[] | null>(null)
  const escalationRules = draftRules ?? bot?.config?.escalation_rules ?? []

  const savedCustomBaseUrlRaw = bot?.config?.custom_base_url ?? ''
  const savedCustomBaseUrl = normalizeBaseUrl(savedCustomBaseUrlRaw)
  const effectiveCustomBaseUrl = normalizeBaseUrl(config.custom_base_url ?? savedCustomBaseUrlRaw)
  const sameCustomDestination =
    Boolean(effectiveCustomBaseUrl) && effectiveCustomBaseUrl === savedCustomBaseUrl
  // Send the stored URL verbatim when the destination did not change; only the
  // backend knows the exact persisted form (host case, default port, etc.).
  const discoveryCustomBaseUrl =
    sameCustomDestination && savedCustomBaseUrlRaw ? savedCustomBaseUrlRaw : effectiveCustomBaseUrl
  const customUrlValid = Boolean(effectiveCustomBaseUrl)
  const customDiscoveryReady =
    customUrlValid &&
    (customTokenless || customToken.trim() !== '' || sameCustomDestination)
  const isDynamicProvider = DYNAMIC_MODEL_PROVIDERS.includes(activeProvider)
  const fallbackModelOptions = providerConfigs[activeProvider]?.models ?? []
  const dynamicModelOptions =
    isDynamicProvider && customModels?.length
      ? customModels
      : fallbackModelOptions
  const modelOptions =
    isDynamicProvider && bot && activeProvider === bot.provider &&
      bot.model && !dynamicModelOptions.includes(bot.model)
      ? [bot.model, ...dynamicModelOptions]
      : dynamicModelOptions
  const invalidDynamicModel =
    isDynamicProvider && !modelsLoading && !modelOptions.includes(activeModel)
  const canSaveModel = activeProvider === 'custom'
    ? Boolean(activeCustomModel.trim()) && customUrlValid
    : isDynamicProvider
      ? !modelsLoading && !invalidDynamicModel
      : activeProvider === bot?.provider || providerConfigs[activeProvider].models.includes(activeModel)

  // Initialize state when bot loads
  useState(() => {
    if (bot) {
      setSelectedChannels(bot.channels || [])
    }
  })

  const resetModelDraft = () => {
    // Keep the loaded dynamic catalog when the provider did not change: a save
    // with no effective changes produces no bot PUT, and a save that changes
    // config returns a new bot object. In both cases the catalog load effect
    // (keyed by bot id + provider) does not run again, so clearing customModels
    // here would drop the dropdown to the static fallback.
    const providerChanged = activeProvider !== bot?.provider
    setSelectedProvider(null)
    setSelectedModel(null)
    setCustomToken('')
    setCustomTokenless(false)
    if (providerChanged || !DYNAMIC_MODEL_PROVIDERS.includes(activeProvider)) {
      invalidateCustomModels()
    }
  }

  const updateConfigMutation = useMutation({
    mutationFn: async (data: { config: Partial<BotConfig>; bot: UpdateBotInput }) => {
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
    if (!bot || !canSaveModel) return
    const { custom_base_url, ...generalConfig } = config
    const botPayload: UpdateBotInput = {}
    if (activeProvider !== bot.provider) botPayload.provider = activeProvider
    if (activeModel !== bot.model) botPayload.model = activeModel
    if (activeProvider === 'custom') {
      // Mesma URL validada/normalizada da descoberta; o backend rejeita a forma bruta.
      const baseUrl = normalizeBaseUrl(custom_base_url ?? '')
      // Compare against the saved URL normalized like the backend (host case
      // and default port preserved): a trailing-slash edit is the same
      // destination and isn't resent; any real change is sent in the
      // canonical form without lowering the host or dropping the port.
      if (baseUrl && baseUrl !== savedCustomBaseUrl) {
        botPayload.custom_base_url = baseUrl
      }
      if (customTokenless) {
        botPayload.tokenless = true
      } else if (customToken.trim()) {
        botPayload.custom_api_key = customToken.trim()
      }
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

  // Ver modelos: em edição, o token em branco usa o token salvo do bot
  // (bot_id) apenas quando a URL não mudou; URL nova exige token novo ou o
  // modo explícito sem autenticação.
  const handleViewModels = async () => {
    if (!bot) return
    const baseUrl = discoveryCustomBaseUrl
    if (!baseUrl) return
    const requestId = ++modelsRequestRef.current
    setModelsLoading(true)
    try {
      const body: Record<string, string | boolean> = { base_url: baseUrl }
      if (customTokenless) {
        body.tokenless = true
      } else if (customToken.trim()) {
        body.api_key = customToken.trim()
      } else if (sameCustomDestination) {
        // URL salva: o backend só envia o token salvo quando a URL confere.
        body.bot_id = botId
      } else {
        // URL nova exige token novo ou modo explícito sem autenticação.
        return
      }
      const data = await api.post<{ models: { id: string }[] }>('/ai/custom-models', body)
      if (requestId !== modelsRequestRef.current) return
      const models = (data.models ?? []).map((m) => m.id)
      setCustomModels(models)
      // A selection not served by the current query is dropped, even when the list is empty.
      setSelectedModel((prev) => (models.includes(modelForSelection(prev)) ? prev : ''))
    } catch (err) {
      if (requestId !== modelsRequestRef.current) return
      toast({
        title: tCommon('error'),
        description: err instanceof Error ? err.message : String(err),
        variant: 'error',
      })
    } finally {
      if (requestId === modelsRequestRef.current) setModelsLoading(false)
    }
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
            <Button variant="outline" onClick={() => setTestDialogOpen(true)}>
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
            <Button onClick={handleSave} disabled={!hasChanges || !canSaveModel || updateConfigMutation.isPending}>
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
                    {providerConfigs[bot.provider]?.label} / {bot.model}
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
                <div className="grid grid-cols-2 gap-4">
                  <div className="space-y-2">
                    <Label>{t('aiProvider')}</Label>
                    <Select
                      value={activeProvider}
                      onValueChange={(value: AIProvider) => {
                        setSelectedProvider(value)
                         setSelectedModel(null)
                        invalidateCustomModels()
                        setHasChanges(true)
                      }}
                    >
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {Object.entries(providerConfigs).map(([key, cfg]) => (
                          <SelectItem key={key} value={key}>{cfg.label}</SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                  {activeProvider !== 'custom' && (
                    <div className="space-y-2">
                      <Label>{t('model')}</Label>
                      <Select
                        value={activeModel}
                        disabled={activeProvider === bot.provider && !isDynamicProvider}
                        onValueChange={(value) => { setSelectedModel(value); setHasChanges(true) }}
                      >
                        <SelectTrigger aria-invalid={invalidDynamicModel}>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {modelOptions.map((m) => (
                            <SelectItem key={m} value={m}>{m}</SelectItem>
                          ))}
                          {invalidDynamicModel && activeModel && (
                            <SelectItem key={activeModel} value={activeModel} disabled>
                              {activeModel}
                            </SelectItem>
                          )}
                        </SelectContent>
                      </Select>
                    </div>
                  )}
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
                      value={config.max_tokens ?? bot.config?.max_tokens ?? 1024}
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

              {activeProvider === 'custom' && (
                <Card>
                  <CardHeader>
                    <CardTitle>{t('customModelTitle')}</CardTitle>
                    <CardDescription>{t('customModelDesc')}</CardDescription>
                  </CardHeader>
                  <CardContent className="space-y-4">
                    <div className="space-y-2">
                      <Label>{t('customBaseUrl')}</Label>
                      <Input
                        type="url"
                        placeholder="https://api.exemplo.com/v1"
                        value={config.custom_base_url ?? bot.config?.custom_base_url ?? ''}
                        onChange={(e) => {
                          invalidateCustomModels()
                          setSelectedModel('')
                          setConfig({ ...config, custom_base_url: e.target.value })
                          setHasChanges(true)
                        }}
                      />
                    </div>
                    <div className="space-y-2">
                      <Label>{t('customApiKey')}</Label>
                      <Input
                        type="password"
                        placeholder={t('customApiKeyKeepPlaceholder')}
                        value={customToken}
                        disabled={customTokenless}
                        onChange={(e) => {
                          invalidateCustomModels()
                          setSelectedModel('')
                          setCustomToken(e.target.value)
                          setHasChanges(true)
                        }}
                      />
                    </div>
                    <div className="flex items-center justify-between rounded-lg border p-3">
                      <Label>{t('customTokenless')}</Label>
                      <Switch
                        checked={customTokenless}
                        onCheckedChange={(checked) => {
                          setCustomTokenless(checked)
                          if (checked) setCustomToken('')
                          invalidateCustomModels()
                          setSelectedModel('')
                          setHasChanges(true)
                        }}
                      />
                    </div>
                    <div className="space-y-2">
                      <Label>{t('model')}</Label>
                      <div className="flex gap-2">
                        <Select
                          value={activeCustomModel}
                          onValueChange={(value) => {
                            setSelectedModel(value)
                            setHasChanges(true)
                          }}
                        >
                          <SelectTrigger className="flex-1">
                            <SelectValue placeholder={t('customNoModels')} />
                          </SelectTrigger>
                          <SelectContent>
                            {customModelOptions.map((m) => (
                              <SelectItem key={m} value={m}>
                                {m}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                        <Button
                          type="button"
                          variant="outline"
                          onClick={handleViewModels}
                          disabled={modelsLoading || !customDiscoveryReady}
                        >
                          {t('customViewModels')}
                        </Button>
                      </div>
                    </div>
                  </CardContent>
                </Card>
              )}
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
