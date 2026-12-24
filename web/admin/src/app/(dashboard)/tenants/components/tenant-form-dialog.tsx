'use client'

import { useEffect, useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { useTranslations } from 'next-intl'
import { Plus, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { toastError, toastSuccess } from '@/hooks/use-toast'
import { ApiError, tenantsApi } from '@/lib/api'
import type {
  CreateTenantInput,
  Tenant,
  TenantStatus,
  UpdateTenantInput,
} from '@/types'
import { OwnerSection } from './owner-section'

type SettingsRow = { key: string; value: string }

const SLUG_RE = /^[a-z0-9]+(?:-[a-z0-9]+)*$/

function toRows(settings: Record<string, unknown>): SettingsRow[] {
  return Object.entries(settings).map(([key, value]) => ({ key, value: String(value) }))
}

function toSettingsMap(rows: SettingsRow[]): Record<string, string> {
  const map: Record<string, string> = {}
  for (const row of rows) {
    const key = row.key.trim()
    if (key) map[key] = row.value
  }
  return map
}

function sameSettings(a: Record<string, string>, b: Record<string, string>): boolean {
  const aKeys = Object.keys(a).sort()
  const bKeys = Object.keys(b).sort()
  return (
    aKeys.length === bKeys.length &&
    aKeys.every((key, index) => key === bKeys[index] && a[key] === b[key])
  )
}

function tenantErrorMessage(error: unknown, t: (key: string) => string): string {
  if (error instanceof ApiError) {
    if (error.status === 404) return t('form.errors.notFound')
    if (error.status === 403) return t('form.errors.forbidden')
    if (error.status === 409) return t('form.errors.slugTaken')
  }
  return error instanceof Error ? error.message : t('form.errors.generic')
}

export function TenantFormDialog({
  open,
  onOpenChange,
  tenant,
  onSaved,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  tenant?: Tenant
  onSaved: () => void
}) {
  const t = useTranslations('tenants')
  const tCommon = useTranslations('common')

  const [name, setName] = useState('')
  const [slug, setSlug] = useState('')
  const [status, setStatus] = useState<TenantStatus>('active')
  const [rows, setRows] = useState<SettingsRow[]>([])
  const [slugError, setSlugError] = useState('')
  const [formError, setFormError] = useState('')

  useEffect(() => {
    if (!open) return
    setName(tenant?.name ?? '')
    setSlug(tenant?.slug ?? '')
    setStatus(tenant?.status ?? 'active')
    setRows(tenant ? toRows(tenant.settings ?? {}) : [])
    setSlugError('')
    setFormError('')
  }, [open, tenant])

  const createMutation = useMutation({
    mutationFn: (input: CreateTenantInput) => tenantsApi.create(input),
    onSuccess: () => {
      toastSuccess(tCommon('success'), t('toast.created'))
      onOpenChange(false)
      onSaved()
    },
    onError: (err) => {
      if (err instanceof ApiError && err.status === 409) {
        setSlugError(t('form.errors.slugTaken'))
        return
      }
      const message = tenantErrorMessage(err, t)
      setFormError(message)
      toastError(tCommon('error'), message)
    },
    meta: { skipGlobalError: true },
  })

  const updateMutation = useMutation({
    mutationFn: (input: UpdateTenantInput) => tenantsApi.update(tenant!.id, input),
    onSuccess: () => {
      toastSuccess(tCommon('success'), t('toast.updated'))
      onOpenChange(false)
      onSaved()
    },
    onError: (err) => {
      const message = tenantErrorMessage(err, t)
      setFormError(message)
      toastError(tCommon('error'), message)
    },
    meta: { skipGlobalError: true },
  })

  const updateRow = (index: number, field: 'key' | 'value', value: string) => {
    setRows((prev) =>
      prev.map((row, i) => (i === index ? { ...row, [field]: value } : row))
    )
  }

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    setSlugError('')
    setFormError('')
    const trimmedName = name.trim()
    if (!trimmedName) {
      setFormError(t('form.errors.nameRequired'))
      return
    }
    const settings = toSettingsMap(rows)
    if (!tenant) {
      const trimmedSlug = slug.trim()
      if (!SLUG_RE.test(trimmedSlug)) {
        setSlugError(t('form.errors.slugInvalid'))
        return
      }
      createMutation.mutate({
        name: trimmedName,
        slug: trimmedSlug,
        ...(Object.keys(settings).length > 0 ? { settings } : {}),
      })
      return
    }
    const originalSettings = Object.fromEntries(
      Object.entries(tenant.settings ?? {}).map(([key, value]) => [key, String(value)])
    )
    const payload: UpdateTenantInput = {}
    if (trimmedName !== tenant.name) payload.name = trimmedName
    if (status !== tenant.status) payload.status = status
    if (!sameSettings(settings, originalSettings)) payload.settings = settings
    if (Object.keys(payload).length === 0) {
      onOpenChange(false)
      return
    }
    updateMutation.mutate(payload)
  }

  const isPending = createMutation.isPending || updateMutation.isPending

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-[560px] grid-cols-1">
        <form id="tenant-form" onSubmit={handleSubmit} className="grid gap-4">
          <DialogHeader>
            <DialogTitle>{tenant ? t('editTenant') : t('newTenant')}</DialogTitle>
            <DialogDescription>
              {tenant ? t('form.slugImmutable') : t('form.slugHint')}
            </DialogDescription>
          </DialogHeader>

          <div className="grid gap-2">
            <Label htmlFor="tenant-name">{t('form.name')}</Label>
            <Input
              id="tenant-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={t('form.namePlaceholder')}
              required
            />
          </div>

          <div className="grid gap-2">
            <Label htmlFor="tenant-slug">{t('form.slug')}</Label>
            <Input
              id="tenant-slug"
              value={slug}
              onChange={(e) => setSlug(e.target.value)}
              placeholder={t('form.slugPlaceholder')}
              disabled={!!tenant}
              readOnly={!!tenant}
              required={!tenant}
            />
            <p className="text-xs text-muted-foreground">
              {tenant ? t('form.slugImmutable') : t('form.slugHint')}
            </p>
            {slugError && (
              <p className="text-xs text-destructive" role="alert">
                {slugError}
              </p>
            )}
          </div>

          {tenant && (
            <div className="grid gap-2">
              <Label htmlFor="tenant-status">{t('form.status')}</Label>
              <Select value={status} onValueChange={(value) => setStatus(value as TenantStatus)}>
                <SelectTrigger id="tenant-status">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="active">{t('status.active')}</SelectItem>
                  <SelectItem value="suspended">{t('status.suspended')}</SelectItem>
                  <SelectItem value="cancelled">{t('status.cancelled')}</SelectItem>
                </SelectContent>
              </Select>
            </div>
          )}

          <div className="grid gap-2">
            <Label>{t('form.settings')}</Label>
            <p className="text-xs text-muted-foreground">{t('form.settingsHint')}</p>
            {rows.map((row, index) => (
              <div key={index} className="flex gap-2">
                <Input
                  aria-label={t('form.settingKey')}
                  placeholder={t('form.settingKey')}
                  value={row.key}
                  onChange={(e) => updateRow(index, 'key', e.target.value)}
                />
                <Input
                  aria-label={t('form.settingValue')}
                  placeholder={t('form.settingValue')}
                  value={row.value}
                  onChange={(e) => updateRow(index, 'value', e.target.value)}
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  aria-label={t('form.removeSetting')}
                  onClick={() =>
                    setRows((prev) => prev.filter((_, i) => i !== index))
                  }
                >
                  <Trash2 className="h-4 w-4" />
                </Button>
              </div>
            ))}
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="w-fit"
              onClick={() => setRows((prev) => [...prev, { key: '', value: '' }])}
            >
              <Plus className="mr-2 h-4 w-4" />
              {t('form.addSetting')}
            </Button>
          </div>
        </form>

        {tenant && <OwnerSection tenantId={tenant.id} />}

        {formError && (
          <p className="text-sm text-destructive" role="alert">
            {formError}
          </p>
        )}

        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            {tCommon('cancel')}
          </Button>
          <Button type="submit" form="tenant-form" disabled={isPending}>
            {isPending ? t('form.saving') : t('form.save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
