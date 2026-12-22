'use client'

import { EmptyArt } from '@/components/ui/empty-art'
import { useState, useRef, useEffect } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslations } from 'next-intl'
import {
  Plus,
  Bot as BotIcon,
  MoreVertical,
  Play,
  Pause,
  Settings,
  Trash2,
  Zap,
  Brain,
  MessageSquare,
  Search,
  RefreshCw,
} from 'lucide-react'
import { Header } from '@/components/layout/header'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { Input } from '@/components/ui/input'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { ProviderTokenField } from '@/components/provider-token-field'
import { ModelCombobox } from '@/components/model-combobox'
import { CustomApiStyleField } from '@/components/custom-api-style-field'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Label } from '@/components/ui/label'
import { useToast } from '@/hooks/use-toast'
import { cn } from '@/lib/utils'
import { api } from '@/lib/api'
import { queryKeys } from '@/lib/query'
import type {
  Bot,
  BotType,
  AIProvider,
  CreateBotInput,
  CustomAPIStyle,
  PaginatedResponse,
  AIProviderInfo,
  AIProviderValidateResponse,
} from '@/types'
import { useRouter } from 'next/navigation'

// Custom endpoints default to Chat Completions on creation (matches the
// backend legacy default).
const DEFAULT_CUSTOM_API_STYLE: CustomAPIStyle = 'chat_completions'

/**
 * Bot type icons and colors
 */
const botTypeIcons: Record<BotType, { icon: React.ReactNode; color: string; bgColor: string }> = {
  customer_service: {
    icon: <MessageSquare className="h-5 w-5" />,
    color: 'text-blue-500',
    bgColor: 'bg-blue-500/10',
  },
  sales: {
    icon: <Zap className="h-5 w-5" />,
    color: 'text-green-600 dark:text-green-400',
    bgColor: 'bg-green-500/10',
  },
  faq: {
    icon: <Brain className="h-5 w-5" />,
    color: 'text-purple-500',
    bgColor: 'bg-purple-500/10',
  },
  custom: {
    icon: <BotIcon className="h-5 w-5" />,
    color: 'text-amber-600 dark:text-amber-400',
    bgColor: 'bg-amber-500/10',
  },
}

/**
 * Status Badge
 */
function StatusBadge({ isActive, tCommon }: { isActive: boolean; tCommon: (key: string) => string }) {
  return (
    <Badge variant={isActive ? 'success' : 'secondary'} className="gap-1">
      {isActive ? (
        <>
          <Play className="h-3 w-3" />
          {tCommon('active')}
        </>
      ) : (
        <>
          <Pause className="h-3 w-3" />
          {tCommon('inactive')}
        </>
      )}
    </Badge>
  )
}

/**
 * Bot Card Component
 */
function BotCard({
  bot,
  onActivate,
  onDeactivate,
  onDelete,
  providerLabel,
  t,
  tCommon,
}: {
  bot: Bot
  onActivate: () => void
  onDeactivate: () => void
  onDelete: () => void
  providerLabel?: string
  t: (key: string) => string
  tCommon: (key: string) => string
}) {
  const router = useRouter()
  const icons = botTypeIcons[bot.type] || botTypeIcons.custom

  return (
    <Card className="hover:border-primary/30 transition-colors">
      <CardHeader className="pb-3">
        <div className="flex items-start justify-between">
          <div className="flex items-center gap-3">
            <div
              className={cn(
                'flex h-12 w-12 items-center justify-center rounded-lg',
                icons.bgColor,
                icons.color
              )}
            >
              {icons.icon}
            </div>
            <div>
              <CardTitle className="text-base">{bot.name}</CardTitle>
              <CardDescription className="text-xs">
                {providerLabel ?? bot.provider} / {bot.model}
              </CardDescription>
            </div>
          </div>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" size="icon" className="h-8 w-8">
                <MoreVertical className="h-4 w-4" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuItem onClick={() => router.push(`/bots/${bot.id}`)}>
                <Settings className="h-4 w-4 mr-2" />
                {t('configure')}
              </DropdownMenuItem>
              {bot.status === 'active' ? (
                <DropdownMenuItem onClick={onDeactivate}>
                  <Pause className="h-4 w-4 mr-2" />
                  {t('deactivate')}
                </DropdownMenuItem>
              ) : (
                <DropdownMenuItem onClick={onActivate}>
                  <Play className="h-4 w-4 mr-2" />
                  {t('activate')}
                </DropdownMenuItem>
              )}
              <DropdownMenuSeparator />
              <DropdownMenuItem className="text-destructive" onClick={onDelete}>
                <Trash2 className="h-4 w-4 mr-2" />
                {tCommon('delete')}
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </CardHeader>
      <CardContent className="pt-0">
        <div className="flex items-center justify-between">
          <StatusBadge isActive={bot.status === 'active'} tCommon={tCommon} />
          <div className="flex items-center gap-2 text-xs text-muted-foreground">
            <Badge variant="outline" className="font-mono text-xs">
              {bot.channels?.length || 0} {t('channels')}
            </Badge>
          </div>
        </div>
        {bot.config?.system_prompt && (
          <p className="mt-3 text-xs text-muted-foreground line-clamp-2">
            {bot.config.system_prompt}
          </p>
        )}
      </CardContent>
    </Card>
  )
}

/**
 * Create Bot Dialog
 */
function CreateBotDialog({
  open,
  onOpenChange,
  onSuccess,
  providers,
  t,
  tCommon,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  onSuccess: () => void
  providers: AIProviderInfo[]
  t: (key: string) => string
  tCommon: (key: string) => string
}) {
  const tSettingsAi = useTranslations('settings.aiProviders')
  const [formData, setFormData] = useState<CreateBotInput>({
    name: '',
    type: 'customer_service',
    provider: 'openai',
    model: '',
  })

  const queryClient = useQueryClient()

  const { toast } = useToast()
  // Write-only per-bot token: never prefilled; empty means "no override"
  // (non-custom) or "endpoint without authentication" (custom).
  const [token, setToken] = useState('')
  // Models listed by the validate endpoint for the current provider.
  const [models, setModels] = useState<string[]>([])
  const [modelsLoading, setModelsLoading] = useState(false)
  const [validating, setValidating] = useState(false)
  // Guards stale responses: any change to the inputs discovery depends on
  // bumps the id, dropping late answers bound to a previous credential or
  // endpoint.
  const modelsRequestRef = useRef(0)

  const selectedProvider = providers.find((provider) => provider.name === formData.provider)

  // Any change to the inputs used by discovery invalidates the listed models
  // and the selection, and drops any in-flight response.
  const clearDiscovery = () => {
    modelsRequestRef.current += 1
    setModels([])
    setModelsLoading(false)
    setValidating(false)
    setFormData((prev) => (prev.model ? { ...prev, model: '' } : prev))
  }

  // Silent auto-load when the dialog opens or the provider changes: the
  // effective global/env credential lists the models. Failure (or a missing
  // required credential) leaves the combobox empty without a toast — the
  // user retries with [Validar].
  useEffect(() => {
    if (!open) return
    const requestId = ++modelsRequestRef.current
    setModels([])
    setModelsLoading(true)
    api
      .post<AIProviderValidateResponse>(`/ai/providers/${formData.provider}/validate`, {})
      .then((data) => {
        if (requestId !== modelsRequestRef.current) return
        setModels(data.models ?? [])
      })
      .catch(() => {
        if (requestId !== modelsRequestRef.current) return
        setModels([])
      })
      .finally(() => {
        if (requestId === modelsRequestRef.current) setModelsLoading(false)
      })
  }, [open, formData.provider])

  // [Validar] sends the typed token (custom trims like today) or, when the
  // field is empty, the effective global/env credential; a custom validate
  // also carries the endpoint URL and the selected API style.
  const handleValidate = async () => {
    const provider = formData.provider
    const isCustom = provider === 'custom'
    const typedToken = token.trim()
    const body: { api_key?: string; base_url?: string; api_style?: CustomAPIStyle } = {}
    if (typedToken) body.api_key = typedToken
    if (isCustom) {
      body.base_url = (formData.custom_base_url ?? '').trim()
      body.api_style = formData.custom_api_style ?? DEFAULT_CUSTOM_API_STYLE
    }
    const requestId = ++modelsRequestRef.current
    setValidating(true)
    setModelsLoading(true)
    try {
      const data = await api.post<AIProviderValidateResponse>(
        `/ai/providers/${provider}/validate`,
        body,
      )
      if (requestId !== modelsRequestRef.current) return
      const list = data.models ?? []
      setModels(list)
      // Keep the selection only while it still belongs to the listed models.
      setFormData((prev) => (list.includes(prev.model) ? prev : { ...prev, model: '' }))
      toast({ title: t('tokenAccepted') })
    } catch {
      if (requestId !== modelsRequestRef.current) return
      setModels([])
      setFormData((prev) => (prev.model ? { ...prev, model: '' } : prev))
      toast({ title: t('tokenRejected'), variant: 'error' })
    } finally {
      if (requestId === modelsRequestRef.current) {
        setValidating(false)
        setModelsLoading(false)
      }
    }
  }

  const createMutation = useMutation({
    mutationFn: (data: CreateBotInput) => api.post<Bot>('/bots', data),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.all })
      onOpenChange(false)
      modelsRequestRef.current += 1
      setModels([])
      setModelsLoading(false)
      setValidating(false)
      setToken('')
      setFormData({
        name: '',
        type: 'customer_service',
        provider: 'openai',
        model: '',
      })
      onSuccess()
    },
  })

  // The typed token travels as the per-bot override only for non-custom
  // providers; custom keeps its existing endpoint/token fields — an empty
  // token means the endpoint runs without authentication (create has no
  // stored token to clear, so tokenless never applies here).
  const buildCreatePayload = (): CreateBotInput => {
    const typedToken = token.trim()
    const payload: CreateBotInput = {
      name: formData.name,
      type: formData.type,
      provider: formData.provider,
      model: formData.model,
    }
    if (formData.provider === 'custom') {
      return {
        ...payload,
        custom_base_url: (formData.custom_base_url ?? '').trim(),
        custom_api_key: typedToken,
        custom_api_style: formData.custom_api_style ?? DEFAULT_CUSTOM_API_STYLE,
      }
    }
    if (typedToken) payload.provider_api_key = typedToken
    return payload
  }

  // Save stays blocked while the model is empty or outside the listed models
  // (an empty list is not applicable) and for "required" providers without an
  // effective credential — a typed token counts; the backend is the authority.
  const missingCredential =
    selectedProvider?.credential_policy === 'required' &&
    !selectedProvider?.configured &&
    !token.trim()
  const canSubmit =
    !!formData.name &&
    !!formData.model &&
    (models.length === 0 || models.includes(formData.model)) &&
    !missingCredential

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    if (!canSubmit) return
    createMutation.mutate(buildCreatePayload())
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-[500px]">
        <form onSubmit={handleSubmit}>
          <DialogHeader>
            <DialogTitle>{t('createNewBot')}</DialogTitle>
            <DialogDescription>
              {t('configureNewBot')}
            </DialogDescription>
          </DialogHeader>

          <div className="grid gap-4 py-4">
            <div className="grid gap-2">
              <Label htmlFor="name">{t('botName')}</Label>
              <Input
                id="name"
                placeholder={t('botNamePlaceholder')}
                value={formData.name}
                onChange={(e) => setFormData({ ...formData, name: e.target.value })}
                required
              />
            </div>

            <div className="grid gap-2">
              <Label htmlFor="type">{t('botType')}</Label>
              <Select
                value={formData.type}
                onValueChange={(value: BotType) => setFormData({ ...formData, type: value })}
              >
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {(Object.keys(botTypeIcons) as BotType[]).map((key) => {
                    const icons = botTypeIcons[key]
                    return (
                      <SelectItem key={key} value={key}>
                        <div className="flex items-center gap-2">
                          <span className={icons.color}>{icons.icon}</span>
                          <span>{t(`types.${key}`)}</span>
                        </div>
                      </SelectItem>
                    )
                  })}
                </SelectContent>
              </Select>
              <p className="text-xs text-muted-foreground">
                {t(`descriptions.${formData.type}`)}
              </p>
            </div>

            <div className="grid gap-2">
              <Label htmlFor="provider">{t('aiProvider')}</Label>
              <Select
                value={formData.provider}
                onValueChange={(value: AIProvider) => {
                  clearDiscovery()
                  setToken('')
                  setFormData((prev) => ({
                    ...prev,
                    provider: value,
                    ...(value === 'custom' ? { custom_api_style: DEFAULT_CUSTOM_API_STYLE } : {}),
                  }))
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

            {formData.provider === 'custom' && (
              <CustomApiStyleField
                value={formData.custom_api_style ?? DEFAULT_CUSTOM_API_STYLE}
                onChange={(style) => {
                  clearDiscovery()
                  setFormData((prev) => ({ ...prev, custom_api_style: style }))
                }}
              />
            )}

            <div className="grid gap-4">
              {formData.provider === 'custom' && (
                <div className="grid gap-2">
                  <Label htmlFor="custom-base-url">{t('customBaseUrl')}</Label>
                  <Input
                    id="custom-base-url"
                    type="url"
                    placeholder="https://api.exemplo.com/v1"
                    value={formData.custom_base_url ?? ''}
                    onChange={(e) => {
                      clearDiscovery()
                      setFormData((prev) => ({ ...prev, custom_base_url: e.target.value }))
                    }}
                    required
                  />
                </div>
              )}
              <ProviderTokenField
                label={t('providerToken')}
                optionalLabel={t('providerTokenOptional')}
                value={token}
                onValueChange={(value) => {
                  setToken(value)
                  clearDiscovery()
                }}
                onValidate={() => void handleValidate()}
                validating={validating}
                optional={selectedProvider?.credential_policy === 'optional'}
                placeholder={tSettingsAi('tokenPlaceholderSet')}
              />
            </div>

            <div className="grid gap-2">
              <Label htmlFor="model">{t('model')}</Label>
              <ModelCombobox
                models={models}
                value={formData.model}
                onChange={(model) => setFormData((prev) => ({ ...prev, model }))}
                placeholder={t('modelPlaceholder')}
                emptyText={t('noModelsFound')}
                clearLabel={t('clearModel')}
                loading={modelsLoading}
              />
            </div>
          </div>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {tCommon('cancel')}
            </Button>
            <Button
              type="submit"
              disabled={createMutation.isPending || !canSubmit}
            >
              {createMutation.isPending ? t('creating') : t('createBot')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

/**
 * Bots Page
 */
export default function BotsPage() {
  const t = useTranslations('bots')
  const tCommon = useTranslations('common')
  const { toast } = useToast()
  const router = useRouter()
  const queryClient = useQueryClient()
  const [search, setSearch] = useState('')
  const [createDialogOpen, setCreateDialogOpen] = useState(false)
  const [botToDelete, setBotToDelete] = useState<Bot | null>(null)

  // Fetch bots
  const { data, isLoading, refetch, isFetching } = useQuery({
    queryKey: queryKeys.bots.list({ search }),
    queryFn: () => api.get<PaginatedResponse<Bot>>('/bots', search ? { search } : undefined),
  })

  const bots = data?.data ?? []

  // Provider registry (labels, credential policy) drives the bot cards and
  // the create form; nothing static in this page.
  const { data: providersData } = useQuery({
    queryKey: queryKeys.ai.providers(),
    queryFn: () => api.get<{ providers: AIProviderInfo[] }>('/ai/providers'),
  })
  const providers = providersData?.providers ?? []

  // Activate mutation
  const activateMutation = useMutation({
    mutationFn: (id: string) => api.post(`/bots/${id}/activate`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.all })
      toast({
        title: t('statusUpdated'),
        description: t('statusUpdatedDesc'),
      })
    },
  })

  // Deactivate mutation
  const deactivateMutation = useMutation({
    mutationFn: (id: string) => api.post(`/bots/${id}/deactivate`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.all })
      toast({
        title: t('statusUpdated'),
        description: t('statusUpdatedDesc'),
      })
    },
  })

  // Delete mutation
  const deleteMutation = useMutation({
    mutationFn: (id: string) => api.delete(`/bots/${id}`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.all })
      setBotToDelete(null)
      toast({
        title: t('botDeleted'),
        description: t('botDeletedDesc'),
      })
    },
    onError: () => {
      toast({
        title: tCommon('error'),
        description: tCommon('error'),
        variant: 'error',
      })
    },
  })

  const filteredBots = bots.filter(
    (bot) =>
      bot.name.toLowerCase().includes(search.toLowerCase()) ||
      bot.type.toLowerCase().includes(search.toLowerCase())
  )

  return (
    <div className="flex flex-col h-full">
      <Header title={t('title')} />

      <div className="p-6 space-y-6 overflow-auto">
        {/* Header with search and create */}
        <div className="flex items-center justify-between gap-4">
          <div className="relative flex-1 max-w-sm">
            <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              placeholder={t('searchPlaceholder')}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              className="pl-9"
            />
          </div>
          <div className="flex items-center gap-2">
            <Button
              variant="outline"
              size="icon"
              onClick={() => refetch()}
              disabled={isFetching}
            >
              <RefreshCw className={cn("h-4 w-4", isFetching && "animate-spin")} />
            </Button>
            <Button onClick={() => setCreateDialogOpen(true)}>
              <Plus className="h-4 w-4 mr-2" />
              {t('createBot')}
            </Button>
          </div>
        </div>

        {/* Bots Grid */}
        {isLoading ? (
          <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
            {Array.from({ length: 3 }).map((_, i) => (
              <Card key={i}>
                <CardHeader className="pb-3">
                  <div className="flex items-start gap-3">
                    <Skeleton className="h-12 w-12 rounded-lg" />
                    <div className="space-y-2">
                      <Skeleton className="h-4 w-24" />
                      <Skeleton className="h-3 w-32" />
                    </div>
                  </div>
                </CardHeader>
                <CardContent className="pt-0">
                  <Skeleton className="h-6 w-16" />
                </CardContent>
              </Card>
            ))}
          </div>
        ) : filteredBots.length > 0 ? (
          <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
            {filteredBots.map((bot) => (
              <BotCard
                key={bot.id}
                bot={bot}
                onActivate={() => activateMutation.mutate(bot.id)}
                onDeactivate={() => deactivateMutation.mutate(bot.id)}
                onDelete={() => setBotToDelete(bot)}
                providerLabel={providers.find((provider) => provider.name === bot.provider)?.label}
                t={t}
                tCommon={tCommon}
              />
            ))}
          </div>
        ) : (
          <Card className="border-dashed">
            <CardContent className="py-12 text-center">
              <EmptyArt icon={BotIcon} className="mx-auto mb-5" />
              <p className="mt-4 text-lg font-medium">{t('noBots')}</p>
              <p className="text-sm text-muted-foreground">
                {t('noBotsDescription')}
              </p>
              <Button className="mt-4" onClick={() => setCreateDialogOpen(true)}>
                <Plus className="h-4 w-4 mr-2" />
                {t('createBot')}
              </Button>
            </CardContent>
          </Card>
        )}

        {/* Bot Types Reference */}
        <section>
          <h3 className="text-lg font-semibold mb-4">{t('botTypes')}</h3>
          <div className="grid gap-3 md:grid-cols-2 lg:grid-cols-4">
            {(Object.keys(botTypeIcons) as BotType[]).map((key) => {
              const icons = botTypeIcons[key]
              return (
                <Card key={key} className="hover:border-primary/30 transition-colors">
                  <CardContent className="p-4">
                    <div className="flex items-center gap-3">
                      <div
                        className={cn(
                          'flex h-10 w-10 items-center justify-center rounded-lg',
                          icons.bgColor,
                          icons.color
                        )}
                      >
                        {icons.icon}
                      </div>
                      <div>
                        <h4 className="text-sm font-medium">{t(`types.${key}`)}</h4>
                        <p className="text-xs text-muted-foreground">{t(`descriptions.${key}`)}</p>
                      </div>
                    </div>
                  </CardContent>
                </Card>
              )
            })}
          </div>
        </section>
      </div>

      {/* Create Dialog */}
      <CreateBotDialog
        open={createDialogOpen}
        onOpenChange={setCreateDialogOpen}
        onSuccess={() => {}}
        providers={providers}
        t={t}
        tCommon={tCommon}
      />

      {/* Delete Confirmation Dialog */}
      <AlertDialog open={!!botToDelete} onOpenChange={(open) => !open && setBotToDelete(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('deleteBotTitle')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('deleteBotDescription', { name: botToDelete?.name || '' })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{tCommon('cancel')}</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => botToDelete && deleteMutation.mutate(botToDelete.id)}
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
            >
              {tCommon('delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
