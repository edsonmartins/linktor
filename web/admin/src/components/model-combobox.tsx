'use client'

import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { Check, ChevronDown, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { cn } from '@/lib/utils'

export interface ModelComboboxProps {
  models: string[]
  value: string
  onChange: (model: string) => void
  placeholder: string
  emptyText: string
  clearLabel: string
  loading?: boolean
  disabled?: boolean
}

/**
 * Searchable model picker for the bot forms: the trigger shows the selected
 * model (or placeholder), the popover filters the list by case-insensitive
 * substring and only list selections are accepted — no free text. Clearing
 * calls onChange('') to reset to "no model".
 */
export function ModelCombobox({
  models,
  value,
  onChange,
  placeholder,
  emptyText,
  clearLabel,
  loading,
  disabled,
}: ModelComboboxProps) {
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [activeIndex, setActiveIndex] = useState(0)
  const baseId = useId()
  const listboxId = `${baseId}-listbox`
  const filterRef = useRef<HTMLInputElement>(null)

  const all = models ?? []
  const filterModels = (q: string) =>
    all.filter((m) => m.toLowerCase().includes(q.toLowerCase()))
  const filtered = useMemo(() => filterModels(query), [all, query])

  const isDisabled = disabled || loading

  const openPopover = () => {
    setQuery('')
    const idx = all.indexOf(value)
    setActiveIndex(idx >= 0 ? idx : 0)
    setOpen(true)
  }

  const select = (model: string) => {
    onChange(model)
    setOpen(false)
  }

  const clear = () => {
    onChange('')
    setOpen(false)
  }

  // Keep the active option visible while arrowing through a long list.
  useEffect(() => {
    if (!open) return
    document
      .getElementById(`${listboxId}-${activeIndex}`)
      ?.scrollIntoView({ block: 'nearest' })
  }, [open, activeIndex, listboxId])

  const handleQueryChange = (q: string) => {
    setQuery(q)
    const next = filterModels(q)
    const idx = next.indexOf(value)
    setActiveIndex(idx >= 0 ? idx : 0)
  }

  const handleFilterKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setActiveIndex((i) => Math.min(i + 1, filtered.length - 1))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setActiveIndex((i) => Math.max(i - 1, 0))
    } else if (e.key === 'Enter') {
      e.preventDefault()
      const model = filtered[activeIndex]
      if (model !== undefined) select(model)
    }
    // Escape closes the popover (Radix default) and restores focus to the trigger.
  }

  return (
    <div className="relative">
      <Popover
        open={open}
        onOpenChange={(next) => {
          if (next) openPopover()
          else setOpen(false)
        }}
      >
        <PopoverTrigger asChild>
          <Button
            type="button"
            variant="outline"
            loading={loading}
            disabled={disabled}
            aria-haspopup="listbox"
            aria-expanded={open}
            className={cn(
              'h-10 w-full justify-between rounded-md border-input px-3 font-normal',
              !value && 'text-muted-foreground',
              value && 'pr-8'
            )}
          >
            <span className="truncate">{value || placeholder}</span>
            <ChevronDown className="h-4 w-4 shrink-0 opacity-50" aria-hidden />
          </Button>
        </PopoverTrigger>
        <PopoverContent
          className="w-[var(--radix-popover-trigger-width)] p-0"
          onOpenAutoFocus={(e) => {
            e.preventDefault()
            filterRef.current?.focus()
          }}
        >
          <div className="border-b p-1">
            <Input
              ref={filterRef}
              value={query}
              onChange={(e) => handleQueryChange(e.target.value)}
              onKeyDown={handleFilterKeyDown}
              role="combobox"
              aria-label={placeholder}
              aria-expanded={open}
              aria-controls={listboxId}
              aria-autocomplete="list"
              aria-activedescendant={
                filtered.length > 0 ? `${listboxId}-${activeIndex}` : undefined
              }
              className="border-0 shadow-none focus-visible:ring-0 focus-visible:ring-offset-0"
            />
          </div>
          <div id={listboxId} role="listbox" className="max-h-60 overflow-y-auto p-1">
            {filtered.length === 0 ? (
              <p className="px-2 py-1.5 text-sm text-muted-foreground">{emptyText}</p>
            ) : (
              filtered.map((model, index) => {
                const selected = model === value
                return (
                  <div
                    key={index}
                    id={`${listboxId}-${index}`}
                    role="option"
                    aria-selected={selected}
                    className={cn(
                      'flex cursor-pointer items-center justify-between gap-2 rounded-sm px-2 py-1.5 text-sm',
                      index === activeIndex && 'bg-accent text-accent-foreground',
                      selected && 'font-medium'
                    )}
                    onClick={() => select(model)}
                    onMouseEnter={() => setActiveIndex(index)}
                  >
                    <span className="truncate">{model}</span>
                    {selected && <Check className="h-4 w-4 shrink-0" aria-hidden />}
                  </div>
                )
              })
            )}
          </div>
        </PopoverContent>
      </Popover>
      {value && !isDisabled && (
        <button
          type="button"
          aria-label={clearLabel}
          onClick={clear}
          className="absolute right-2 top-1/2 -translate-y-1/2 rounded-sm p-0.5 text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <X className="h-4 w-4" aria-hidden />
        </button>
      )}
    </div>
  )
}
