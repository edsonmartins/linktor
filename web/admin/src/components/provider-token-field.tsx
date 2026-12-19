'use client'

import { useId } from 'react'
import { useTranslations } from 'next-intl'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

export interface ProviderTokenFieldProps {
  label: string
  optionalLabel?: string
  value: string
  onValueChange: (value: string) => void
  onValidate: () => void
  validating: boolean
  optional?: boolean
  disabled?: boolean
  // Keeps [Validar] clickable while the input stays disabled (edit page:
  // tokenless custom discovery does not use the typed token). Defaults to
  // `disabled` when omitted.
  validateDisabled?: boolean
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
  optionalLabel,
  value,
  onValueChange,
  onValidate,
  validating,
  optional,
  disabled,
  validateDisabled,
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
      <div className="flex items-center gap-2">
        <Label htmlFor={inputId}>{label}</Label>
        {optional && optionalLabel && (
          <Badge variant="outline">{optionalLabel}</Badge>
        )}
      </div>
      <div className="flex gap-2">
        <Input
          id={inputId}
          type="password"
          className="flex-1"
          value={value}
          placeholder={placeholder}
          disabled={disabled}
          onChange={(e) => onValueChange(e.target.value)}
        />
        <Button
          type="button"
          onClick={onValidate}
          disabled={validateDisabled ?? disabled}
          loading={validating}
        >
          {validating ? t('validating') : t('validate')}
        </Button>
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
