'use client'

import { useId } from 'react'
import { useTranslations } from 'next-intl'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { Label } from '@/components/ui/label'
import { cn } from '@/lib/utils'
import type { CustomAPIStyle } from '@/types'

export interface CustomApiStyleFieldProps {
  value: CustomAPIStyle
  onChange: (value: CustomAPIStyle) => void
  // True when the bot was saved without an API style (legacy default).
  legacyNote?: boolean
}

const STYLES: CustomAPIStyle[] = ['chat_completions', 'responses']

/**
 * "Padrão da API" segmented control for the custom provider: Chat Completions
 * and Responses on the same row, with the endpoint help line below. Built on
 * the Radix RadioGroup so keyboard users get roving focus and arrow-key
 * selection; the radio item is visually hidden and the visible Label renders
 * the segment with a focus-within ring when the item is focused.
 */
export function CustomApiStyleField({ value, onChange, legacyNote }: CustomApiStyleFieldProps) {
  const t = useTranslations('bots')
  const idPrefix = useId()
  const labelFor = (style: CustomAPIStyle) =>
    style === 'responses' ? t('customApiStyleResponses') : t('customApiStyleChatCompletions')

  return (
    <div className="grid gap-2">
      <Label>{t('customApiStyle')}</Label>
      <RadioGroup
        value={value}
        onValueChange={(next) => {
          if (next !== value) onChange(next as CustomAPIStyle)
        }}
        aria-label={t('customApiStyle')}
        className="grid grid-cols-2 gap-1.5 rounded-lg border bg-muted/30 p-1.5"
      >
        {STYLES.map((style) => {
          const id = `${idPrefix}-${style}`
          const active = value === style
          return (
            <Label
              key={style}
              htmlFor={id}
              className={cn(
                'flex cursor-pointer items-center justify-center rounded-md border border-transparent px-2.5 py-2 text-sm font-semibold text-muted-foreground hover:text-foreground focus-within:ring-2 focus-within:ring-ring focus-within:ring-offset-2',
                active && 'border-primary bg-primary/10 text-primary'
              )}
            >
              <RadioGroupItem
                id={id}
                value={style}
                aria-label={labelFor(style)}
                className="sr-only"
              />
              {labelFor(style)}
            </Label>
          )
        })}
      </RadioGroup>
      <p className="text-xs text-muted-foreground">
        {legacyNote && value === 'chat_completions'
          ? t('customApiStyleLegacyNote')
          : t(value === 'responses' ? 'customApiStyleResponsesHelp' : 'customApiStyleChatHelp')}
      </p>
    </div>
  )
}
