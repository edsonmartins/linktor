'use client'

import { AuthGuard } from '@/components/auth-guard'
import { RoleGuard } from '@/components/role-guard'
import { Sidebar } from '@/components/layout/sidebar'
import { WebSocketProvider } from '@/hooks/use-websocket'
import { usePathname } from 'next/navigation'
import { findNavSection } from '@/components/layout/nav-config'
import { useUser } from '@/stores/auth-store'
import { isSuperAdmin } from '@/lib/rbac'

export default function DashboardLayout({
  children,
}: {
  children: React.ReactNode
}) {
  const pathname = usePathname()
  const user = useUser()
  // The section's colour, inherited by metric cards and empty states.
  const accent = findNavSection(pathname)?.accent ?? 'lime'

  const content = (
    <div className="flex h-screen overflow-hidden">
      <Sidebar />
      <main className="lk-main flex-1 overflow-auto" data-accent={accent}>
        <RoleGuard>{children}</RoleGuard>
      </main>
    </div>
  )

  return (
    <AuthGuard>
      {/* super_admin has no tenant: the WebSocket endpoint is tenant-scoped. */}
      {isSuperAdmin(user?.role) ? content : <WebSocketProvider>{content}</WebSocketProvider>}
    </AuthGuard>
  )
}
