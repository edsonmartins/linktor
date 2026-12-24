'use client'

import { useEffect } from 'react'
import { usePathname, useRouter } from 'next/navigation'
import { useTranslations } from 'next-intl'
import { ShieldAlert } from 'lucide-react'
import { useUser } from '@/stores/auth-store'
import { canAccessRoute, isSuperAdmin } from '@/lib/rbac'
import { FullPageSpinner } from '@/components/ui/spinner'

/**
 * RoleGuard - blocks tenant roles from platform/admin-only dashboard routes
 * reached by typing the URL directly (the sidebar already hides these entries),
 * and keeps super_admin out of tenant routes by sending it to /tenants. The
 * API enforces the same rule with 403; this is the matching UX layer.
 */
export function RoleGuard({ children }: { children: React.ReactNode }) {
  const pathname = usePathname()
  const router = useRouter()
  const user = useUser()
  const t = useTranslations('common')
  const allowed = canAccessRoute(pathname, user?.role)
  const platformUser = isSuperAdmin(user?.role)

  useEffect(() => {
    if (!allowed && platformUser) {
      router.replace('/tenants')
    }
  }, [allowed, platformUser, router])

  if (!allowed) {
    if (platformUser) return <FullPageSpinner />
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 p-8 text-center">
        <ShieldAlert className="h-12 w-12 text-muted-foreground" />
        <h2 className="text-lg font-semibold">{t('accessDeniedTitle')}</h2>
        <p className="max-w-md text-sm text-muted-foreground">
          {t('accessDeniedDescription')}
        </p>
      </div>
    )
  }

  return <>{children}</>
}
