/**
 * Frontend RBAC helpers — mirror the backend's role gating so the UI does not
 * surface features the API will reject with 403.
 *
 * Source of truth is the backend: routes guarded by RequireRole("admin","owner")
 * are admin-only (users/team, roles, audit logs, sandbox allowlist). Routes
 * guarded by RequireRole("super_admin") are platform-only (tenants,
 * observability) and closed to every tenant role; the platform role has no
 * tenant and cannot access tenant routes either. Keep this list in sync with
 * cmd/server/main.go.
 */

export type Role = 'super_admin' | 'owner' | 'admin' | 'supervisor' | 'agent' | string

const ADMIN_ROLES = new Set(['owner', 'admin'])

/** Roles that may manage users, roles, audit logs, etc. */
export function isAdmin(role: Role | undefined | null): boolean {
  return !!role && ADMIN_ROLES.has(role)
}

/** Platform role (no tenant): manages tenants and platform observability. */
export function isSuperAdmin(role: Role | undefined | null): boolean {
  return role === 'super_admin'
}

/**
 * Dashboard routes that require an admin/owner role. A non-admin reaching one
 * of these (by typing the URL) should see an access-denied screen rather than
 * a wall of 403s.
 */
export const ADMIN_ONLY_ROUTES = [
  '/users',
  '/roles',
  '/audit-logs',
  '/sandbox-allowlist',
] as const

/** Routes that require super_admin; tenant roles are denied without API calls. */
export const PLATFORM_ONLY_ROUTES = ['/tenants', '/observability'] as const

export function isAdminOnlyRoute(pathname: string): boolean {
  return ADMIN_ONLY_ROUTES.some(
    (route) => pathname === route || pathname.startsWith(`${route}/`)
  )
}

export function isPlatformOnlyRoute(pathname: string): boolean {
  return PLATFORM_ONLY_ROUTES.some(
    (route) => pathname === route || pathname.startsWith(`${route}/`)
  )
}

export function canAccessRoute(pathname: string, role: Role | undefined | null): boolean {
  if (isPlatformOnlyRoute(pathname)) return isSuperAdmin(role)
  if (isSuperAdmin(role)) return false
  if (isAdminOnlyRoute(pathname)) return isAdmin(role)
  return true
}
