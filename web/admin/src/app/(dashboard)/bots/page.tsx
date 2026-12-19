'use client'

import { EmptyArt } from '@/components/ui/empty-art'
import { useState, useRef } from 'react'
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
import type { Bot, BotType, AIProvider, CreateBotInput, PaginatedResponse } from '@/types'
import { useRouter } from 'next/navigation'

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
  custom: {
    label: 'Custom',
    models: [],
  },
}

// Providers whose model list is served dynamically by the backend; the static
// list above is only their fallback.
const DYNAMIC_MODEL_PROVIDERS: AIProvider[] = ['openrouter', 'opencode-go', 'opencode-zen']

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
  t,
  tCommon,
}: {
  bot: Bot
  onActivate: () => void
  onDeactivate: () => void
  onDelete: () => void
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
                {providerConfigs[bot.provider]?.label} / {bot.model}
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
  t,
  tCommon,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  onSuccess: () => void
  t: (key: string) => string
  tCommon: (key: string) => string
}) {
  const [formData, setFormData] = useState<CreateBotInput>({
    name: '',
    type: 'customer_service',
    provider: 'openai',
    model: 'gpt-4',
  })

  const queryClient = useQueryClient()

  const { toast } = useToast()
  const [customModels, setCustomModels] = useState<string[]>([])
  const [modelsLoading, setModelsLoading] = useState(false)
  const modelsRequestRef = useRef(0)

  // Models discovered by the custom endpoint or the dynamic provider catalog.
  // Any change to the inputs used by discovery invalidates the listed models
  // and any in-flight response bound to the previous destination/credential.
  const invalidateCustomModels = () => {
    modelsRequestRef.current += 1
    setCustomModels([])
    setModelsLoading(false)
  }

  // Dynamic provider catalog: on error or empty list the static fallback stays
  // in place (customModels remains []); the selection is never changed here.
  const fetchDynamicModels = async (provider: AIProvider) => {
    const requestId = ++modelsRequestRef.current
    setModelsLoading(true)
    try {
      const data = await api.get<{ models: string[] }>(`/ai/providers/${provider}/models`)
      if (requestId !== modelsRequestRef.current) return
      const models = data.models ?? []
      if (models.length === 0) return // static fallback stays in place
      setCustomModels(models)
    } catch {
      // keep the static fallback
    } finally {
      if (requestId === modelsRequestRef.current) setModelsLoading(false)
    }
  }

  // Only absolute http(s) endpoints with an explicit host are accepted, as the
  // backend normalizes the URL: the browser parser infers a host from
  // `https:///example.com`, which the backend rejects for missing host.
  const isCustomUrl = (value: string) => {
    const raw = value.trim()
    // The host must start right after :// and end at /, ? or #.
    if (!/^https?:\/\/[^\/?#\s]+($|[\/?#])/i.test(raw)) return false
    try {
      return new URL(raw).hostname !== ''
    } catch {
      return false
    }
  }

  // shortcut: generic error toast, no validation i18n key yet; switch to specific keys when the locale adds them.
  const showValidationError = () =>
    toast({ title: tCommon('error'), description: tCommon('error'), variant: 'error' })

  // Ver modelos: lista os modelos do endpoint digitado com o token digitado.
  // A resposta atrasada de uma consulta anterior é descartada pelo request id.
  const handleViewModels = async () => {
    const baseUrl = (formData.custom_base_url ?? '').trim()
    if (!isCustomUrl(baseUrl)) {
      showValidationError()
      return
    }
    const apiKey = formData.custom_api_key ?? ''
    const requestId = ++modelsRequestRef.current
    setModelsLoading(true)
    try {
      const data = await api.post<{ models: { id: string }[] }>('/ai/custom-models', {
        base_url: baseUrl,
        api_key: apiKey,
      })
      if (requestId !== modelsRequestRef.current) return
      const ids = (data.models ?? []).map((m) => m.id)
      setCustomModels(ids)
      // Keep the selection only while it still belongs to the discovered list.
      setFormData((prev) => (ids.includes(prev.model) ? prev : { ...prev, model: ids[0] ?? '' }))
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

  const createMutation = useMutation({
    mutationFn: (data: CreateBotInput) => api.post<Bot>('/bots', data),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.all })
      onOpenChange(false)
      modelsRequestRef.current += 1
      setCustomModels([])
      setModelsLoading(false)
      setFormData({
        name: '',
        type: 'customer_service',
        provider: 'openai',
        model: 'gpt-4',
        custom_base_url: '',
        custom_api_key: '',
      })
      onSuccess()
    },
  })

  // Custom credentials only travel with the custom provider; the hidden
  // fields stay out of the payload for the built-in providers.
  const buildCreatePayload = (): CreateBotInput => {
    const payload: CreateBotInput = {
      name: formData.name,
      type: formData.type,
      provider: formData.provider,
      model: formData.model,
    }
    if (formData.provider !== 'custom') return payload
    return {
      ...payload,
      custom_base_url: (formData.custom_base_url ?? '').trim(),
      custom_api_key: formData.custom_api_key ?? '',
    }
  }

  const isDynamicProvider = DYNAMIC_MODEL_PROVIDERS.includes(formData.provider)
  const availableModels =
    isDynamicProvider && customModels.length
      ? customModels
      : (providerConfigs[formData.provider]?.models ?? [])
  const invalidDynamicModel =
    isDynamicProvider && !modelsLoading && !availableModels.includes(formData.model)

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    if (isDynamicProvider && (modelsLoading || invalidDynamicModel)) return
    if (formData.provider === 'custom') {
      const model = formData.model
      // trim() only detects blank; the ID is compared and sent verbatim.
      if (
        !isCustomUrl((formData.custom_base_url ?? '').trim()) ||
        !model.trim() ||
        !customModels.includes(model)
      ) {
        showValidationError()
        return
      }
    }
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

            <div className="grid grid-cols-2 gap-4">
              <div className="grid gap-2">
                <Label htmlFor="provider">{t('aiProvider')}</Label>
                <Select
                  value={formData.provider}
                  onValueChange={(value: AIProvider) => {
                    const newModels = providerConfigs[value]?.models || []
                    invalidateCustomModels()
                    setFormData({
                      ...formData,
                      provider: value,
                      model: newModels[0] || '',
                    })
                    if (DYNAMIC_MODEL_PROVIDERS.includes(value)) {
                      void fetchDynamicModels(value)
                    }
                  }}
                >
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {Object.entries(providerConfigs).map(([key, config]) => (
                      <SelectItem key={key} value={key}>
                        {config.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              {formData.provider !== 'custom' && (
                <div className="grid gap-2">
                  <Label htmlFor="model">{t('model')}</Label>
                  <Select
                    value={formData.model}
                    onValueChange={(value) => setFormData({ ...formData, model: value })}
                  >
                    <SelectTrigger aria-invalid={invalidDynamicModel}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {availableModels.map((model) => (
                        <SelectItem key={model} value={model}>
                          {model}
                        </SelectItem>
                      ))}
                      {invalidDynamicModel && formData.model && (
                        <SelectItem key={formData.model} value={formData.model} disabled>
                          {formData.model}
                        </SelectItem>
                      )}
                    </SelectContent>
                  </Select>
                </div>
              )}
            </div>
            {formData.provider === 'custom' && (
              <div className="grid gap-4 rounded-lg border p-4">
                <div className="grid gap-2">
                  <Label htmlFor="custom-base-url">{t('customBaseUrl')}</Label>
                  <Input
                    id="custom-base-url"
                    type="url"
                    placeholder="https://api.exemplo.com/v1"
                    value={formData.custom_base_url ?? ''}
                    onChange={(e) => {
                      invalidateCustomModels()
                      setFormData((prev) => ({ ...prev, custom_base_url: e.target.value, model: '' }))
                    }}
                    required
                  />
                </div>
                <div className="grid gap-2">
                  <Label htmlFor="custom-api-key">{t('customApiKey')}</Label>
                  <Input
                    id="custom-api-key"
                    type="password"
                    value={formData.custom_api_key ?? ''}
                    onChange={(e) => {
                      invalidateCustomModels()
                      setFormData((prev) => ({ ...prev, custom_api_key: e.target.value, model: '' }))
                    }}
                  />
                </div>
                <div className="grid gap-2">
                  <Label htmlFor="custom-model">{t('model')}</Label>
                  <div className="flex gap-2">
                    <Select
                      value={formData.model}
                      onValueChange={(value) => setFormData({ ...formData, model: value })}
                    >
                      <SelectTrigger className="flex-1">
                        <SelectValue placeholder={t('customNoModels')} />
                      </SelectTrigger>
                      <SelectContent>
                        {customModels.map((model) => (
                          <SelectItem key={model} value={model}>
                            {model}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    <Button
                      type="button"
                      variant="outline"
                      onClick={handleViewModels}
                      disabled={modelsLoading || !formData.custom_base_url}
                    >
                      {t('customViewModels')}
                    </Button>
                  </div>
                </div>
              </div>
            )}
          </div>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {tCommon('cancel')}
            </Button>
            <Button
              type="submit"
              disabled={
                createMutation.isPending ||
                !formData.name ||
                (isDynamicProvider && (modelsLoading || invalidDynamicModel))
              }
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
