import type { Page } from '@playwright/test'

export type UserRole = 'admin' | 'owner' | 'supervisor' | 'agent' | 'viewer' | 'super_admin'

const baseMockUser = {
  id: 'user-1',
  tenant_id: 'tenant-1',
  email: 'admin@demo.com',
  name: 'Admin User',
  avatar_url: null,
}

/**
 * Sets up authenticated state in localStorage and mocks common API routes.
 * Must be called BEFORE page.goto().
 */
export async function setupAuth(page: Page, role: UserRole = 'admin') {
  const mockUser =
    role === 'super_admin'
      ? {
          ...baseMockUser,
          id: 'super-admin-1',
          tenant_id: '',
          email: 'superadmin@platform.local',
          name: 'Super Admin',
          role,
        }
      : { ...baseMockUser, role }

  // Auth marker cookie must exist before navigation: middleware.ts redirects
  // to /login server-side when it is missing.
  // domain+path (not url) keeps the cookie port-agnostic: cookies ignore the
  // port, so this works whether the dev server runs on 3000 or another port.
  //
  // The `locale` cookie pins the rendered language deterministically. Without
  // it, src/i18n/request.ts falls back to the runner's Accept-Language, so a
  // machine/CI sending es (or any non-en locale) would render text the specs'
  // matchers don't expect. Pinning 'en' matches the current effective test
  // locale (Playwright Chromium sends en-US) and makes every spec immune to
  // the runner's locale.
  await page.context().addCookies([
    { name: 'linktor_authed', value: '1', domain: 'localhost', path: '/' },
    { name: 'locale', value: 'en', domain: 'localhost', path: '/' },
  ])

  // Set tokens + zustand persisted auth store
  await page.addInitScript((user) => {
    localStorage.setItem('access_token', 'mock-access-token')
    localStorage.setItem('refresh_token', 'mock-refresh-token')
    localStorage.setItem(
      'auth-storage',
      JSON.stringify({
        state: {
          user,
          isAuthenticated: true,
        },
        version: 0,
      })
    )
  }, mockUser)

  // Mock auth refresh
  await page.route('**/api/v1/auth/refresh', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        success: true,
        data: {
          access_token: 'mock-access-token-refreshed',
          refresh_token: 'mock-refresh-token-refreshed',
          user: mockUser,
        },
      }),
    })
  })

  // Mock logout: the real backend returns 200 and expires the auth cookies. Without
  // this, the POST /auth/logout is unmocked → the api client treats it as 401 →
  // triggers the (mocked) refresh → re-authenticates mid-logout and lands on
  // /dashboard instead of /login. Return 200 and clear the JS-readable marker.
  await page.route('**/api/v1/auth/logout', async (route) => {
    await route.fulfill({
      status: 200,
      headers: { 'Set-Cookie': 'linktor_authed=; Path=/; Max-Age=0' },
      contentType: 'application/json',
      body: JSON.stringify({ success: true }),
    })
  })

  // Mock /me
  await page.route('**/api/v1/me', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ success: true, data: mockUser }),
    })
  })

  // Mock stats
  await page.route('**/api/v1/stats**', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ success: true, data: {} }),
    })
  })
}

/**
 * Convenience wrappers for non-admin roles.
 */
export const setupAgentAuth = (page: Page) => setupAuth(page, 'agent')
export const setupViewerAuth = (page: Page) => setupAuth(page, 'viewer')
export const setupSuperAdminAuth = (page: Page) => setupAuth(page, 'super_admin')

/**
 * Makes an endpoint fail with the given HTTP status. Register AFTER other
 * routes for the same pattern so it takes precedence (Playwright matches the
 * most recently registered route first).
 */
export async function mockAPIError(
  page: Page,
  endpoint: string,
  status: number,
  message = 'Something went wrong'
) {
  await page.route(`**/api/v1/${endpoint}`, async (route) => {
    await route.fulfill({
      status,
      contentType: 'application/json',
      body: JSON.stringify({
        success: false,
        error: { code: String(status), message },
        message,
      }),
    })
  })
}

/**
 * Mocks an endpoint that never responds within the test's patience, to
 * exercise loading states. Aborts after `delayMs` to avoid leaking requests.
 */
export async function mockSlowAPI(page: Page, endpoint: string, delayMs = 5_000) {
  await page.route(`**/api/v1/${endpoint}`, async (route) => {
    await new Promise((resolve) => setTimeout(resolve, delayMs))
    await route.abort('timedout')
  })
}

/**
 * Fulfills a list endpoint with the provided items in the standard envelope.
 */
export async function mockList(
  page: Page,
  endpoint: string,
  items: unknown[],
  meta: Record<string, unknown> = {}
) {
  await page.route(`**/api/v1/${endpoint}`, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        success: true,
        data: items,
        meta: { page: 1, page_size: 20, total_items: items.length, ...meta },
      }),
    })
  })
}

/**
 * Mock empty list endpoints to prevent 404s.
 */
export async function mockEmptyEndpoints(page: Page) {
  for (const endpoint of ['conversations', 'channels', 'contacts', 'bots', 'flows', 'knowledge-bases']) {
    await page.route(`**/api/v1/${endpoint}**`, async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          success: true,
          data: [],
          meta: { page: 1, page_size: 20, total_items: 0 },
        }),
      })
    })
  }
}

export interface MockTenant {
  id: string
  name: string
  slug: string
  plan: string
  status: 'active' | 'suspended' | 'cancelled'
  settings: Record<string, string>
  limits: Record<string, number>
  created_at: string
  updated_at: string
}

export interface MockTenantOwner {
  id: string
  tenant_id: string
  name: string
  email: string
  role: 'owner'
  status: 'active' | 'inactive'
  created_at: string
  updated_at: string
}

export interface TenantsBackendRequest {
  method: string
  path: string
  query: Record<string, string>
  body: Record<string, unknown> | null
}

export interface TenantsBackendState {
  tenants: MockTenant[]
  owners: Record<string, MockTenantOwner>
  requests: TenantsBackendRequest[]
  listError: { status: number; message: string } | null
}

export function makeTenant(
  overrides: Partial<MockTenant> & Pick<MockTenant, 'id' | 'name' | 'slug'>
): MockTenant {
  return {
    plan: 'free',
    status: 'active',
    settings: {},
    limits: { max_channels: 2, max_users: 5, max_contacts: 100, max_messages_per_month: 1000 },
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  }
}

export function makeOwner(
  overrides: Partial<MockTenantOwner> & Pick<MockTenantOwner, 'tenant_id' | 'name' | 'email'>
): MockTenantOwner {
  return {
    id: `owner-${overrides.tenant_id}`,
    role: 'owner',
    status: 'active',
    created_at: '2026-01-02T00:00:00Z',
    updated_at: '2026-01-02T00:00:00Z',
    ...overrides,
  }
}

/**
 * Mock em memória da API de plataforma de tenants/owner (specs 02/05),
 * com registro de requests para os e2e verificarem query/body.
 */
export async function mockTenantsBackend(
  page: Page,
  initial: { tenants?: MockTenant[]; owners?: Record<string, MockTenantOwner> } = {}
): Promise<TenantsBackendState> {
  const state: TenantsBackendState = {
    tenants: [...(initial.tenants ?? [])],
    owners: { ...(initial.owners ?? {}) },
    requests: [],
    listError: null,
  }
  let nextTenant = state.tenants.length + 1

  await page.route('**/api/v1/admin/tenants**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname.replace(/^\/api\/v1/, '')
    let body: Record<string, unknown> | null = null
    try {
      body = req.postDataJSON() as Record<string, unknown>
    } catch {
      body = null
    }
    state.requests.push({
      method: req.method(),
      path,
      query: Object.fromEntries(url.searchParams.entries()),
      body,
    })

    const ok = (status: number, data: unknown, meta?: unknown) =>
      route.fulfill({
        status,
        contentType: 'application/json',
        body: JSON.stringify({ success: true, data, ...(meta ? { meta } : {}) }),
      })
    const fail = (status: number, code: string, message: string) =>
      route.fulfill({
        status,
        contentType: 'application/json',
        body: JSON.stringify({ success: false, error: { code, message } }),
      })

    const method = req.method()

    const ownerMatch = path.match(/^\/admin\/tenants\/([^/]+)\/owner(?:\/(password|status))?$/)
    if (ownerMatch) {
      const [, tenantId, action] = ownerMatch
      const tenant = state.tenants.find((t) => t.id === tenantId)
      if (!tenant) return fail(404, 'TENANT_NOT_FOUND', 'Tenant not found')
      const owner = state.owners[tenantId]
      if (method === 'GET' && !action) {
        if (!owner) return fail(404, 'USER_NOT_FOUND', 'Owner not found')
        return ok(200, owner)
      }
      if (method === 'POST' && !action) {
        if (owner) return fail(409, 'CONFLICT', 'Tenant already has an owner')
        const name = String(body?.name ?? '').trim()
        const email = String(body?.email ?? '').trim().toLowerCase()
        const password = String(body?.password ?? '')
        if (!name || !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email) || password.length < 8) {
          return fail(400, 'VALIDATION_ERROR', 'invalid owner payload')
        }
        const emailTaken = Object.values(state.owners).some(
          (o) => o && o.email.toLowerCase() === email
        )
        if (emailTaken) return fail(409, 'CONFLICT', 'Email already in use')
        const created = makeOwner({ tenant_id: tenantId, name, email })
        state.owners[tenantId] = created
        return ok(201, created)
      }
      if (method === 'PUT' && action === 'password') {
        if (!owner) return fail(404, 'USER_NOT_FOUND', 'Owner not found')
        const password = String(body?.password ?? '')
        if (password.length < 8) {
          return fail(400, 'VALIDATION_ERROR', 'Password must be at least 8 characters')
        }
        owner.updated_at = '2026-01-03T00:00:00Z'
        return ok(200, { message: 'Owner password updated' })
      }
      if (method === 'PUT' && action === 'status') {
        if (!owner) return fail(404, 'USER_NOT_FOUND', 'Owner not found')
        const status = String(body?.status ?? '')
        if (status !== 'active' && status !== 'inactive') {
          return fail(400, 'VALIDATION_ERROR', 'invalid status')
        }
        owner.status = status
        owner.updated_at = '2026-01-03T00:00:00Z'
        return ok(200, owner)
      }
      return fail(404, 'NOT_FOUND', 'Not found')
    }

    const idMatch = path.match(/^\/admin\/tenants\/([^/]+)$/)
    if (idMatch) {
      const tenant = state.tenants.find((t) => t.id === idMatch[1])
      if (!tenant) return fail(404, 'TENANT_NOT_FOUND', 'Tenant not found')
      if (method === 'GET') return ok(200, tenant)
      if (method === 'PUT') {
        if (body && ('slug' in body || 'plan' in body || 'limits' in body)) {
          return fail(400, 'VALIDATION_ERROR', 'slug, plan and limits cannot be changed')
        }
        if (body && 'name' in body) {
          const name = String(body.name ?? '').trim()
          if (!name) return fail(400, 'VALIDATION_ERROR', 'name is required')
          tenant.name = name
        }
        if (body && 'status' in body) {
          const status = String(body.status ?? '')
          if (!['active', 'suspended', 'cancelled'].includes(status)) {
            return fail(400, 'VALIDATION_ERROR', 'invalid status')
          }
          tenant.status = status as MockTenant['status']
        }
        if (body && 'settings' in body) {
          const settings = body.settings
          if (!settings || typeof settings !== 'object' || Array.isArray(settings)) {
            return fail(400, 'VALIDATION_ERROR', 'invalid settings')
          }
          tenant.settings = Object.fromEntries(
            Object.entries(settings as Record<string, unknown>).map(([k, v]) => [k, String(v)])
          )
        }
        tenant.updated_at = '2026-01-03T00:00:00Z'
        return ok(200, tenant)
      }
      return fail(405, 'METHOD_NOT_ALLOWED', 'Method not allowed')
    }

    if (path === '/admin/tenants' && method === 'GET') {
      if (state.listError) {
        return fail(state.listError.status, String(state.listError.status), state.listError.message)
      }
      const pageParam = Math.max(1, Number(url.searchParams.get('page') || '1') || 1)
      const pageSize = Math.max(1, Number(url.searchParams.get('page_size') || '20') || 20)
      const status = url.searchParams.get('status') || ''
      const q = (url.searchParams.get('q') || '').trim().toLowerCase()
      if (status && !['active', 'suspended', 'cancelled'].includes(status)) {
        return fail(400, 'VALIDATION_ERROR', 'invalid status')
      }
      const filtered = state.tenants.filter(
        (t) =>
          (!status || t.status === status) &&
          (!q || t.name.toLowerCase().includes(q) || t.slug.toLowerCase().includes(q))
      )
      const totalItems = filtered.length
      const totalPages = Math.max(1, Math.ceil(totalItems / pageSize))
      const start = (pageParam - 1) * pageSize
      const data = filtered.slice(start, start + pageSize)
      return ok(200, data, {
        page: pageParam,
        page_size: pageSize,
        total_pages: totalPages,
        total_items: totalItems,
        has_next: pageParam < totalPages,
        has_previous: pageParam > 1,
      })
    }

    if (path === '/admin/tenants' && method === 'POST') {
      const name = String(body?.name ?? '').trim()
      const slug = String(body?.slug ?? '')
      if (!name || name.length > 255) {
        return fail(400, 'VALIDATION_ERROR', name.length > 255 ? 'name is too long' : 'name is required')
      }
      if (!/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(slug)) {
        return fail(400, 'VALIDATION_ERROR', 'invalid slug')
      }
      if (body && 'plan' in body) return fail(400, 'VALIDATION_ERROR', 'plan is not accepted')
      if (state.tenants.some((t) => t.slug === slug)) {
        return fail(409, 'CONFLICT', 'Slug already in use')
      }
      const settings =
        body?.settings && typeof body.settings === 'object' && !Array.isArray(body.settings)
          ? Object.fromEntries(
              Object.entries(body.settings as Record<string, unknown>).map(([k, v]) => [
                k,
                String(v),
              ])
            )
          : {}
      const created = makeTenant({ id: `tenant-${nextTenant++}`, name, slug, settings })
      state.tenants.push(created)
      return ok(201, created)
    }

    return fail(404, 'NOT_FOUND', 'Not found')
  })

  return state
}
