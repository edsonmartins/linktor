'use client'

import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslations } from 'next-intl'
import { KeyRound, Pencil, UserCheck, UserPlus, UserX } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Dialog,
  DialogContent,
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
import { toastError, toastSuccess } from '@/hooks/use-toast'
import { ApiError, tenantsApi } from '@/lib/api'
import { queryKeys } from '@/lib/query'
import type { CreateTenantOwnerInput, UpdateTenantOwnerInput } from '@/types'

function ownerErrorMessage(error: unknown, t: (key: string) => string): string {
  if (error instanceof ApiError) {
    if (error.status === 404) return t('errors.notFound')
    if (error.status === 403) return t('errors.forbidden')
    if (error.status === 409) {
      const message = error.message.toLowerCase()
      if (message.includes('already has an owner')) return t('errors.alreadyHasOwner')
      return t('errors.emailInUse')
    }
  }
  return error instanceof Error ? error.message : t('errors.generic')
}

export function OwnerSection({ tenantId }: { tenantId: string }) {
  const t = useTranslations('tenants.owner')
  const tCommon = useTranslations('common')
  const queryClient = useQueryClient()

  const [name, setName] = useState('')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [formError, setFormError] = useState('')
  const [resetOpen, setResetOpen] = useState(false)
  const [newPassword, setNewPassword] = useState('')
  const [resetError, setResetError] = useState('')
  const [confirmStatusOpen, setConfirmStatusOpen] = useState(false)
  const [editOpen, setEditOpen] = useState(false)
  const [editName, setEditName] = useState('')
  const [editEmail, setEditEmail] = useState('')
  const [editError, setEditError] = useState('')

  const ownerKey = queryKeys.tenants.owner(tenantId)
  const { data: owner, isLoading, isError, error } = useQuery({
    queryKey: ownerKey,
    queryFn: () => tenantsApi.getOwner(tenantId),
    retry: false,
    meta: { skipGlobalError: true },
  })

  const ownerMissing = isError && error instanceof ApiError && error.status === 404

  const createMutation = useMutation({
    mutationFn: (input: CreateTenantOwnerInput) => tenantsApi.createOwner(tenantId, input),
    onSuccess: () => {
      toastSuccess(tCommon('success'), t('created'))
      setName('')
      setEmail('')
      setPassword('')
      setFormError('')
      queryClient.invalidateQueries({ queryKey: ownerKey })
      queryClient.invalidateQueries({ queryKey: queryKeys.tenants.lists() })
    },
    onError: (err) => {
      const message = ownerErrorMessage(err, t)
      setFormError(message)
      toastError(tCommon('error'), message)
    },
    meta: { skipGlobalError: true },
  })

  const resetMutation = useMutation({
    mutationFn: (pwd: string) => tenantsApi.resetOwnerPassword(tenantId, pwd),
    onSuccess: () => {
      toastSuccess(tCommon('success'), t('resetPasswordSuccess'))
      setResetOpen(false)
      setNewPassword('')
      setResetError('')
    },
    onError: (err) => {
      const message = ownerErrorMessage(err, t)
      setResetError(message)
      toastError(tCommon('error'), message)
    },
    meta: { skipGlobalError: true },
  })

  const updateMutation = useMutation({
    mutationFn: (input: UpdateTenantOwnerInput) => tenantsApi.updateOwner(tenantId, input),
    onSuccess: (updated) => {
      toastSuccess(tCommon('success'), t('updated'))
      setEditOpen(false)
      queryClient.setQueryData(ownerKey, updated)
    },
    onError: (err) => {
      const message = ownerErrorMessage(err, t)
      setEditError(message)
      toastError(tCommon('error'), message)
    },
    meta: { skipGlobalError: true },
  })

  const statusMutation = useMutation({
    mutationFn: (status: 'active' | 'inactive') => tenantsApi.setOwnerStatus(tenantId, status),
    onSuccess: (updated, status) => {
      toastSuccess(tCommon('success'), status === 'active' ? t('reactivated') : t('deactivated'))
      setConfirmStatusOpen(false)
      queryClient.setQueryData(ownerKey, updated)
    },
    onError: (err) => {
      const message = ownerErrorMessage(err, t)
      toastError(tCommon('error'), message)
      setConfirmStatusOpen(false)
    },
    meta: { skipGlobalError: true },
  })

  if (isLoading) return <Skeleton className="h-24 w-full" />

  if (isError && !ownerMissing) {
    return (
      <section aria-label={t('title')} className="space-y-3 border-t pt-4">
        <h3 className="text-sm font-semibold">{t('title')}</h3>
        <p className="text-sm text-destructive">{t('loadError')}</p>
      </section>
    )
  }

  if (ownerMissing || !owner) {
    return (
      <section aria-label={t('title')} className="space-y-3 border-t pt-4">
        <h3 className="text-sm font-semibold">{t('title')}</h3>
        <form
          className="space-y-3"
          onSubmit={(e) => {
            e.preventDefault()
            const trimmedEmail = email.trim()
            if (!name.trim()) {
              setFormError(t('errors.nameRequired'))
              return
            }
            if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(trimmedEmail)) {
              setFormError(t('errors.emailInvalid'))
              return
            }
            if (password.length < 8) {
              setFormError(t('errors.passwordMin'))
              return
            }
            setFormError('')
            createMutation.mutate({ name: name.trim(), email: trimmedEmail, password })
          }}
        >
          <p className="text-sm text-muted-foreground">{t('noOwner')}</p>
          <div className="grid gap-2">
            <Label htmlFor="owner-name">{t('name')}</Label>
            <Input
              id="owner-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              autoComplete="off"
              required
            />
          </div>
          <div className="grid gap-2">
            <Label htmlFor="owner-email">{t('email')}</Label>
            <Input
              id="owner-email"
              type="email"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              autoComplete="off"
              required
            />
          </div>
          <div className="grid gap-2">
            <Label htmlFor="owner-password">{t('password')}</Label>
            <Input
              id="owner-password"
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              autoComplete="new-password"
              required
            />
            <p className="text-xs text-muted-foreground">{t('passwordHint')}</p>
          </div>
          {formError && (
            <p className="text-sm text-destructive" role="alert">
              {formError}
            </p>
          )}
          <Button type="submit" disabled={createMutation.isPending}>
            <UserPlus className="mr-2 h-4 w-4" />
            {createMutation.isPending ? t('creating') : t('createOwner')}
          </Button>
        </form>
      </section>
    )
  }

  const isActive = owner.status === 'active'

  return (
    <section aria-label={t('title')} className="space-y-3 border-t pt-4">
      <h3 className="text-sm font-semibold">{t('title')}</h3>
      <div className="space-y-3 rounded-md border p-3">
        <div className="min-w-0">
          <div className="flex items-center justify-between gap-3">
            <p className="min-w-0 truncate font-medium">{owner.name}</p>
            <Badge className="shrink-0" variant={isActive ? 'success' : 'secondary'}>
              {isActive ? t('statusActive') : t('statusInactive')}
            </Badge>
          </div>
          <p className="text-sm text-muted-foreground">{owner.email}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              setEditName(owner.name)
              setEditEmail(owner.email)
              setEditError('')
              setEditOpen(true)
            }}
          >
            <Pencil className="mr-2 h-4 w-4" />
            {tCommon('edit')}
          </Button>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              setNewPassword('')
              setResetError('')
              setResetOpen(true)
            }}
          >
            <KeyRound className="mr-2 h-4 w-4" />
            {t('resetPassword')}
          </Button>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => setConfirmStatusOpen(true)}
            disabled={statusMutation.isPending}
          >
            {isActive ? (
              <UserX className="mr-2 h-4 w-4" />
            ) : (
              <UserCheck className="mr-2 h-4 w-4" />
            )}
            {isActive ? t('deactivate') : t('reactivate')}
          </Button>
        </div>
      </div>

      <Dialog
        open={resetOpen}
        onOpenChange={(open) => {
          setResetOpen(open)
          if (!open) {
            setNewPassword('')
            setResetError('')
          }
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('resetPasswordTitle')}</DialogTitle>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault()
              if (newPassword.length < 8) {
                setResetError(t('errors.passwordMin'))
                return
              }
              setResetError('')
              resetMutation.mutate(newPassword)
            }}
          >
            <div className="grid gap-2">
              <Label htmlFor="owner-new-password">{t('newPassword')}</Label>
              <Input
                id="owner-new-password"
                type="password"
                value={newPassword}
                onChange={(e) => setNewPassword(e.target.value)}
                autoComplete="new-password"
                required
              />
              <p className="text-xs text-muted-foreground">{t('passwordHint')}</p>
            </div>
            {resetError && (
              <p className="text-sm text-destructive" role="alert">
                {resetError}
              </p>
            )}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setResetOpen(false)}>
                {tCommon('cancel')}
              </Button>
              <Button type="submit" disabled={resetMutation.isPending}>
                {t('resetPassword')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <Dialog
        open={editOpen}
        onOpenChange={(open) => {
          setEditOpen(open)
          if (!open) {
            setEditError('')
          }
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('editTitle')}</DialogTitle>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault()
              const trimmedEmail = editEmail.trim()
              if (!editName.trim()) {
                setEditError(t('errors.nameRequired'))
                return
              }
              if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(trimmedEmail)) {
                setEditError(t('errors.emailInvalid'))
                return
              }
              setEditError('')
              updateMutation.mutate({ name: editName.trim(), email: trimmedEmail })
            }}
          >
            <div className="grid gap-2">
              <Label htmlFor="owner-edit-name">{t('name')}</Label>
              <Input
                id="owner-edit-name"
                value={editName}
                onChange={(e) => setEditName(e.target.value)}
                autoComplete="off"
                required
              />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="owner-edit-email">{t('email')}</Label>
              <Input
                id="owner-edit-email"
                type="email"
                value={editEmail}
                onChange={(e) => setEditEmail(e.target.value)}
                autoComplete="off"
                required
              />
            </div>
            {editError && (
              <p className="text-sm text-destructive" role="alert">
                {editError}
              </p>
            )}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setEditOpen(false)}>
                {tCommon('cancel')}
              </Button>
              <Button type="submit" disabled={updateMutation.isPending}>
                {tCommon('save')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <AlertDialog open={confirmStatusOpen} onOpenChange={setConfirmStatusOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {isActive ? t('deactivateTitle') : t('reactivateTitle')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {isActive
                ? t('deactivateConfirm', { name: owner.name })
                : t('reactivateConfirm', { name: owner.name })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{tCommon('cancel')}</AlertDialogCancel>
            <AlertDialogAction
              className={
                isActive
                  ? 'bg-destructive text-destructive-foreground hover:bg-destructive/90'
                  : undefined
              }
              onClick={() => statusMutation.mutate(isActive ? 'inactive' : 'active')}
              disabled={statusMutation.isPending}
            >
              {isActive ? t('deactivate') : t('reactivate')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  )
}
