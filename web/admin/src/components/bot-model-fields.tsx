'use client'

import { useTranslations } from 'next-intl'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { CustomApiStyleField } from '@/components/custom-api-style-field'
import { ModelCombobox } from '@/components/model-combobox'
import { ProviderTokenField } from '@/components/provider-token-field'
import type { AIProvider, AIProviderInfo, CustomAPIStyle } from '@/types'

export interface BotModelFieldsProps {
  providers: AIProviderInfo[]
  provider: AIProvider
  onProviderChange: (provider: AIProvider) => void
  customBaseUrl: string
  onCustomBaseUrlChange: (value: string) => void
  customApiStyle: CustomAPIStyle
  onCustomApiStyleChange: (style: CustomAPIStyle) => void
  customApiStyleLegacyNote?: boolean
  token: string
  onTokenChange: (value: string) => void
  tokenStatusText?: string
  onClearSavedToken?: () => void
  clearSavedTokenLabel?: string
  models: string[]
  model: string
  onModelChange: (model: string) => void
  modelsLoading?: boolean
  onViewModels: () => void
}

/**
 * Shared AI fields for the bot create dialog and the bot edit page: provider,
 * custom endpoint (API style + base URL), provider token and model with the
 * [View models] action on the same row. The screens own the persistence
 * context and side effects; the markup and labels are identical on both.
 */
export function BotModelFields({
  providers,
  provider,
  onProviderChange,
  customBaseUrl,
  onCustomBaseUrlChange,
  customApiStyle,
  onCustomApiStyleChange,
  customApiStyleLegacyNote,
  token,
  onTokenChange,
  tokenStatusText,
  onClearSavedToken,
  clearSavedTokenLabel,
  models,
  model,
  onModelChange,
  modelsLoading,
  onViewModels,
}: BotModelFieldsProps) {
  const t = useTranslations('bots')
  const tSettingsAi = useTranslations('settings.aiProviders')
  const providerInfo = providers.find((info) => info.name === provider)
  const tokenLabel =
    providerInfo?.credential_policy === 'optional'
      ? t('providerTokenOptionalLabel')
      : t('providerToken')

  return (
    <>
      <div className="grid gap-2">
        <Label>{t('aiProvider')}</Label>
        <Select value={provider} onValueChange={(value: AIProvider) => onProviderChange(value)}>
          <SelectTrigger>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {providers.map((info) => (
              <SelectItem key={info.name} value={info.name}>
                {info.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      {provider === 'custom' && (
        <CustomApiStyleField
          value={customApiStyle}
          legacyNote={customApiStyleLegacyNote}
          onChange={onCustomApiStyleChange}
        />
      )}

      <div className="grid gap-4">
        {provider === 'custom' && (
          <div className="grid gap-2">
            <Label htmlFor="custom-base-url">{t('customBaseUrl')}</Label>
            <Input
              id="custom-base-url"
              type="url"
              placeholder="https://api.exemplo.com/v1"
              value={customBaseUrl}
              onChange={(e) => onCustomBaseUrlChange(e.target.value)}
              required
            />
          </div>
        )}
        <ProviderTokenField
          label={tokenLabel}
          value={token}
          onValueChange={onTokenChange}
          placeholder={tSettingsAi('tokenPlaceholderSet')}
          statusText={tokenStatusText}
          onClearSavedToken={onClearSavedToken}
          clearSavedTokenLabel={clearSavedTokenLabel}
        />
      </div>

      <div className="grid gap-2">
        <Label>{t('model')}</Label>
        <div className="flex items-start gap-2">
          <div className="min-w-0 flex-1">
            <ModelCombobox
              models={models}
              value={model}
              onChange={onModelChange}
              placeholder={t('modelPlaceholder')}
              emptyText={t('noModelsFound')}
              clearLabel={t('clearModel')}
              loading={modelsLoading}
            />
          </div>
          <Button
            type="button"
            variant="outline"
            className="shrink-0"
            loading={modelsLoading}
            disabled={modelsLoading}
            onClick={onViewModels}
          >
            {t('viewModels')}
          </Button>
        </div>
      </div>
    </>
  )
}
