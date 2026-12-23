'use client'

import { useId } from 'react'
import { useTranslations } from 'next-intl'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

export interface ProviderTokenFieldProps {
  label: string
  value: string
  onValueChange: (value: string) => void
  // Optional validation action: the [Validate] button renders only when
  // `onValidate` is provided (AI providers settings). Bot forms validate
  // through [View models] instead.
  onValidate?: () => void
  validating?: boolean
  placeholder: string
  statusText?: string
  savedTokenLabel?: string
  onClearSavedToken?: () => void
  clearSavedTokenLabel?: string
}

/**
 * Write-only provider token field, shared by the bot create/edit forms and the
 * AI providers settings section. The value is never prefilled with a saved
 * token (the API only ever returns it redacted), so an empty input means
 * "keep the stored credential". Any text change calls `onValueChange` so the
 * parent can invalidate the model list/selection for the new credential.
 */
export function ProviderTokenField({
  label,
  value,
  onValueChange,
  onValidate,
  validating,
  placeholder,
  statusText,
  savedTokenLabel,
  onClearSavedToken,
  clearSavedTokenLabel,
}: ProviderTokenFieldProps) {
  const t = useTranslations('bots')
  const inputId = useId()

  return (
    <div className="grid gap-2">
      <Label htmlFor={inputId}>{label}</Label>
      <div className="flex gap-2">
        <Input
          id={inputId}
          type="password"
          className="flex-1"
          value={value}
          placeholder={placeholder}
          onChange={(e) => onValueChange(e.target.value)}
        />
        {onValidate && (
          <Button
            type="button"
            onClick={onValidate}
            loading={validating}
          >
            {validating ? t('validating') : t('validate')}
          </Button>
        )}
      </div>
      {(statusText || savedTokenLabel || onClearSavedToken) && (
        <div className="flex items-center gap-2">
          {statusText && <p className="text-xs text-muted-foreground">{statusText}</p>}
          {savedTokenLabel && (
            <span className="text-xs text-muted-foreground">{savedTokenLabel}</span>
          )}
          {onClearSavedToken && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={onClearSavedToken}
            >
              {clearSavedTokenLabel}
            </Button>
          )}
        </div>
      )}
    </div>
  )
}
