'use client'

import { useState } from 'react'
import { useTranslations } from 'next-intl'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Separator } from '@/components/ui/separator'
import { ProviderTokenField } from '@/components/provider-token-field'
import { useToast } from '@/hooks/use-toast'
import { api } from '@/lib/api'
import type { AIProvider, AIProviderInfo, AIProviderValidateResponse } from '@/types'

const AI_PROVIDERS_QUERY_KEY = ['settings', 'ai-providers'] as const

/**
 * Settings section listing every registered AI provider with its global
 * credential (decision 8: tokens are write-only — the input is never
 * prefilled, saving only sends what was typed, and removing is only offered
 * when a token is stored).
 */
export function AIProvidersSettings() {
  const t = useTranslations('settings.aiProviders')
  const tbots = useTranslations('bots')
  const tCommon = useTranslations('common')
  const { toast } = useToast()
  const queryClient = useQueryClient()
  const [tokens, setTokens] = useState<Record<string, string>>({})

  const { data } = useQuery({
    queryKey: AI_PROVIDERS_QUERY_KEY,
    queryFn: () => api.get<{ providers: AIProviderInfo[] }>('/settings/ai-providers'),
  })

  const invalidateProviders = () =>
    queryClient.invalidateQueries({ queryKey: AI_PROVIDERS_QUERY_KEY })

  const saveMutation = useMutation({
    mutationFn: ({ name, token }: { name: AIProvider; token: string }) =>
      api.put(`/settings/ai-providers/${name}/token`, { token }),
    onSuccess: (_data, { name }) => {
      setTokens((prev) => ({ ...prev, [name]: '' }))
      invalidateProviders()
    },
    onError: () => toast({ title: tCommon('error'), variant: 'error' }),
  })

  const removeMutation = useMutation({
    mutationFn: (name: AIProvider) => api.delete(`/settings/ai-providers/${name}/token`),
    onSuccess: () => invalidateProviders(),
    onError: () => toast({ title: tCommon('error'), variant: 'error' }),
  })

  // Validate checks the typed key against the provider without saving it, so
  // the query is not invalidated here.
  const validateMutation = useMutation({
    mutationFn: ({ name, apiKey }: { name: AIProvider; apiKey: string }) =>
      api.post<AIProviderValidateResponse>(`/ai/providers/${name}/validate`, {
        api_key: apiKey,
      }),
    onSuccess: () => toast({ title: tbots('tokenAccepted') }),
    onError: () => toast({ title: tbots('tokenRejected'), variant: 'error' }),
  })

  const statusText = (provider: AIProviderInfo) => {
    if (provider.name === 'custom') return t('statusCustomBot')
    if (provider.source === 'ui') return t('statusUi')
    if (provider.source === 'env') return t('statusEnv')
    return t('statusNone')
  }

  const providers = data?.providers ?? []

  return (
    <div className="space-y-6">
      <div>
        <h3 className="text-lg font-medium">{t('title')}</h3>
        <p className="text-sm text-muted-foreground">{t('description')}</p>
      </div>

      <Separator />

      <Card>
        <CardContent className="space-y-6 py-4">
          {providers.map((provider) => {
            const token = tokens[provider.name] ?? ''
            const hasText = token.trim().length > 0
            const saving =
              saveMutation.isPending && saveMutation.variables?.name === provider.name
            const removing =
              removeMutation.isPending && removeMutation.variables === provider.name
            const validating =
              validateMutation.isPending && validateMutation.variables?.name === provider.name

            return (
              <div key={provider.name} className="space-y-3">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-sm font-medium">{provider.label}</span>
                  {provider.credential_policy === 'required' && (
                    <Badge variant="outline">{t('policyRequired')}</Badge>
                  )}
                  {provider.credential_policy === 'optional' && (
                    <Badge variant="outline">{t('policyOptional')}</Badge>
                  )}
                  <span className="text-xs text-muted-foreground">
                    {statusText(provider)}
                  </span>
                </div>

                {provider.global_credential && (
                  <>
                    <ProviderTokenField
                      label={tbots('providerToken')}
                      value={token}
                      onValueChange={(value) =>
                        setTokens((prev) => ({ ...prev, [provider.name]: value }))
                      }
                      onValidate={() => {
                        if (!hasText) return
                        validateMutation.mutate({ name: provider.name, apiKey: token })
                      }}
                      validating={validating}
                      placeholder={
                        provider.has_stored_token
                          ? t('tokenPlaceholderConfigured')
                          : t('tokenPlaceholderSet')
                      }
                      onClearSavedToken={
                        provider.has_stored_token
                          ? () => removeMutation.mutate(provider.name)
                          : undefined
                      }
                      clearSavedTokenLabel={t('remove')}
                    />
                    <div className="flex justify-end">
                      <Button
                        size="sm"
                        onClick={() =>
                          saveMutation.mutate({ name: provider.name, token })
                        }
                        disabled={!hasText || saving || removing}
                        loading={saving || removing}
                      >
                        {t('save')}
                      </Button>
                    </div>
                  </>
                )}
              </div>
            )
          })}
        </CardContent>
      </Card>
    </div>
  )
}
