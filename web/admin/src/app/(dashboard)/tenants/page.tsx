'use client'

import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslations } from 'next-intl'
import {
  Ban,
  Building2,
  ChevronLeft,
  ChevronRight,
  Pencil,
  Plus,
  RefreshCw,
  RotateCcw,
  Search,
} from 'lucide-react'
import { Header } from '@/components/layout/header'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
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
import { EmptyArt } from '@/components/ui/empty-art'
import { SimpleTooltip } from '@/components/ui/tooltip'
import { toastError, toastSuccess } from '@/hooks/use-toast'
import { ApiError, tenantsApi } from '@/lib/api'
import { queryKeys } from '@/lib/query'
import { cn, formatDate } from '@/lib/utils'
import type { Tenant, TenantStatus } from '@/types'
import { TenantFormDialog } from './components/tenant-form-dialog'

const PAGE_SIZE = 20

type StatusFilter = '' | TenantStatus

export default function TenantsPage() {
  const t = useTranslations('tenants')
  const tCommon = useTranslations('common')
  const queryClient = useQueryClient()

  const [page, setPage] = useState(1)
  const [status, setStatus] = useState<StatusFilter>('')
  const [searchInput, setSearchInput] = useState('')
  const [search, setSearch] = useState('')
  const [formOpen, setFormOpen] = useState(false)
  const [editing, setEditing] = useState<Tenant | undefined>()
  const [statusTarget, setStatusTarget] = useState<Tenant | null>(null)

  const filters = { page, status, search }
  const { data: envelope, isLoading, isError, error, refetch, isFetching } = useQuery({
    queryKey: queryKeys.tenants.list(filters),
    queryFn: () =>
      tenantsApi.list({
        page: String(page),
        page_size: String(PAGE_SIZE),
        ...(status ? { status } : {}),
        ...(search ? { q: search } : {}),
      }),
  })

  const tenants = envelope?.data ?? []
  const meta = envelope?.meta

  const statusMutation = useMutation({
    mutationFn: ({ id, next }: { id: string; next: TenantStatus }) =>
      tenantsApi.update(id, { status: next }),
    onSuccess: (_data, vars) => {
      toastSuccess(
        tCommon('success'),
        vars.next === 'suspended' ? t('toast.deactivated') : t('toast.reactivated')
      )
      setStatusTarget(null)
      queryClient.invalidateQueries({ queryKey: queryKeys.tenants.all })
    },
    onError: (err) => {
      const message = err instanceof Error ? err.message : t('form.errors.generic')
      toastError(tCommon('error'), message)
    },
    meta: { skipGlobalError: true },
  })

  const submitSearch = (e: React.FormEvent) => {
    e.preventDefault()
    setSearch(searchInput.trim())
    setPage(1)
  }

  const onStatusFilterChange = (value: string) => {
    setStatus(value as StatusFilter)
    setPage(1)
  }

  const forbidden = isError && error instanceof ApiError && error.status === 403

  return (
    <div className="flex h-full flex-col">
      <Header title={t('title')} />

      <div className="flex-1 space-y-4 overflow-auto p-6">
        <div className="flex items-center justify-between gap-4">
          <p className="text-sm text-muted-foreground">{t('subtitle')}</p>
          <Button
            size="sm"
            onClick={() => {
              setEditing(undefined)
              setFormOpen(true)
            }}
          >
            <Plus className="mr-2 h-4 w-4" />
            {t('newTenant')}
          </Button>
        </div>

        {forbidden ? (
          <div className="flex flex-col items-center justify-center rounded-lg border border-dashed py-16 text-center">
            <p className="text-lg font-semibold">{t('accessDenied')}</p>
            <p className="mt-1 text-sm text-muted-foreground">{t('accessDeniedDescription')}</p>
          </div>
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-2">
              <form onSubmit={submitSearch} className="relative max-w-sm flex-1">
                <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
                <Input
                  aria-label={t('searchPlaceholder')}
                  placeholder={t('searchPlaceholder')}
                  value={searchInput}
                  onChange={(e) => setSearchInput(e.target.value)}
                  className="pl-9"
                />
              </form>
              <Select
                value={status || 'all'}
                onValueChange={(value) => onStatusFilterChange(value === 'all' ? '' : value)}
              >
                <SelectTrigger className="w-[180px]" aria-label={t('filterByStatus')}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">{t('filter.all')}</SelectItem>
                  <SelectItem value="active">{t('filter.active')}</SelectItem>
                  <SelectItem value="suspended">{t('filter.inactive')}</SelectItem>
                  <SelectItem value="cancelled">{t('filter.cancelled')}</SelectItem>
                </SelectContent>
              </Select>
              <Button
                variant="outline"
                size="icon"
                onClick={() => refetch()}
                disabled={isFetching}
                aria-label={tCommon('refresh')}
              >
                <RefreshCw className={cn('h-4 w-4', isFetching && 'animate-spin')} />
              </Button>
            </div>

            {isLoading ? (
              <Skeleton className="h-64 w-full" />
            ) : isError ? (
              <div className="flex flex-col items-center justify-center rounded-lg border border-dashed py-16 text-center">
                <p className="text-sm text-muted-foreground">{t('loadError')}</p>
                <Button variant="outline" size="sm" className="mt-3" onClick={() => refetch()}>
                  {t('retry')}
                </Button>
              </div>
            ) : tenants.length === 0 ? (
              <div className="flex flex-col items-center justify-center rounded-lg border border-dashed py-16 text-center">
                <EmptyArt icon={Building2} className="mb-4" />
                <p className="text-sm font-medium">{t('empty')}</p>
                <p className="mt-1 text-xs text-muted-foreground">{t('emptyHint')}</p>
              </div>
            ) : (
              <>
                <div className="rounded-lg border">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>{t('columns.name')}</TableHead>
                        <TableHead>{t('columns.slug')}</TableHead>
                        <TableHead>{t('columns.plan')}</TableHead>
                        <TableHead>{t('columns.status')}</TableHead>
                        <TableHead>{t('columns.createdAt')}</TableHead>
                        <TableHead className="text-right">{t('columns.actions')}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {tenants.map((tenant) => (
                        <TableRow key={tenant.id}>
                          <TableCell className="font-medium">{tenant.name}</TableCell>
                          <TableCell className="font-mono text-xs text-muted-foreground">
                            {tenant.slug}
                          </TableCell>
                          <TableCell>
                            <Badge variant="outline">{tenant.plan}</Badge>
                          </TableCell>
                          <TableCell>
                            <Badge
                              variant={
                                tenant.status === 'active'
                                  ? 'success'
                                  : tenant.status === 'suspended'
                                    ? 'warning'
                                    : 'secondary'
                              }
                            >
                              {t(`status.${tenant.status}`)}
                            </Badge>
                          </TableCell>
                          <TableCell className="text-sm text-muted-foreground">
                            {formatDate(tenant.created_at)}
                          </TableCell>
                          <TableCell className="text-right">
                            <div className="flex justify-end gap-1">
                              <SimpleTooltip content={t('actions.edit')}>
                                <Button
                                  variant="ghost"
                                  size="icon"
                                  aria-label={t('actions.edit')}
                                  onClick={() => {
                                    setEditing(tenant)
                                    setFormOpen(true)
                                  }}
                                >
                                  <Pencil className="h-4 w-4" />
                                </Button>
                              </SimpleTooltip>
                              {tenant.status === 'active' ? (
                                <SimpleTooltip content={t('actions.deactivate')}>
                                  <Button
                                    variant="ghost"
                                    size="icon"
                                    aria-label={t('actions.deactivate')}
                                    onClick={() => setStatusTarget(tenant)}
                                  >
                                    <Ban className="h-4 w-4" />
                                  </Button>
                                </SimpleTooltip>
                              ) : (
                                <SimpleTooltip content={t('actions.reactivate')}>
                                  <Button
                                    variant="ghost"
                                    size="icon"
                                    aria-label={t('actions.reactivate')}
                                    onClick={() => setStatusTarget(tenant)}
                                  >
                                    <RotateCcw className="h-4 w-4" />
                                  </Button>
                                </SimpleTooltip>
                              )}
                            </div>
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>

                {meta && meta.total_pages > 1 && (
                  <div className="flex items-center justify-end gap-2 text-sm">
                    <span className="text-muted-foreground">
                      {meta.total_items} · {meta.page}/{meta.total_pages}
                    </span>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={!meta.has_previous}
                      onClick={() => setPage((p) => Math.max(1, p - 1))}
                    >
                      <ChevronLeft className="h-4 w-4" />
                      {tCommon('previous')}
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={!meta.has_next}
                      onClick={() => setPage((p) => p + 1)}
                    >
                      {tCommon('next')}
                      <ChevronRight className="h-4 w-4" />
                    </Button>
                  </div>
                )}
              </>
            )}
          </>
        )}
      </div>

      <TenantFormDialog
        open={formOpen}
        onOpenChange={(open) => {
          setFormOpen(open)
          if (!open) setEditing(undefined)
        }}
        tenant={editing}
        onSaved={() => queryClient.invalidateQueries({ queryKey: queryKeys.tenants.all })}
      />

      <AlertDialog open={!!statusTarget} onOpenChange={(open) => !open && setStatusTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {statusTarget?.status === 'active' ? t('deactivateTitle') : t('reactivateTitle')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {statusTarget?.status === 'active'
                ? t('deactivateConfirm', { name: statusTarget?.name ?? '' })
                : t('reactivateConfirm', { name: statusTarget?.name ?? '' })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{tCommon('cancel')}</AlertDialogCancel>
            <AlertDialogAction
              disabled={statusMutation.isPending}
              onClick={() => {
                if (!statusTarget) return
                statusMutation.mutate({
                  id: statusTarget.id,
                  next: statusTarget.status === 'active' ? 'suspended' : 'active',
                })
              }}
            >
              {statusTarget?.status === 'active'
                ? t('actions.deactivate')
                : t('actions.reactivate')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}