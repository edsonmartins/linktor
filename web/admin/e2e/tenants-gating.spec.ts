import { test, expect, type Page } from '@playwright/test'
import {
  setupAgentAuth,
  setupAuth,
  setupSuperAdminAuth,
  mockEmptyEndpoints,
  mockTenantsBackend,
} from './helpers'

const TENANT_API_RE =
  /\/api\/v1\/(conversations|channels|contacts|bots|flows|dashboard|users|tenant|stats)(\/|\?|$)/
const PLATFORM_API_RE = /\/api\/v1\/(admin\/tenants|observability)(\/|\?|$)/

function spyRequests(page: Page, pattern: RegExp): string[] {
  const hits: string[] = []
  page.on('request', (req) => {
    if (pattern.test(req.url())) hits.push(req.url())
  })
  return hits
}

async function mockObservability(page: Page) {
  await page.route('**/api/v1/observability/**', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ success: true, data: {} }),
    })
  })
}

test.describe('Platform gating (super_admin vs tenant roles)', () => {
  test('super_admin sees only platform navigation', async ({ page }) => {
    await setupSuperAdminAuth(page)
    await mockTenantsBackend(page, { tenants: [] })
    const tenantCalls = spyRequests(page, TENANT_API_RE)

    await page.goto('/tenants')
    await expect(page.getByRole('heading', { name: 'Organizations' })).toBeVisible({ timeout: 15000 })
    await expect(page.getByText('Super Admin', { exact: true })).toBeVisible()
    await expect(page.getByText('superadmin@platform.local', { exact: true })).toBeVisible()
    await expect(page.getByRole('link', { name: 'Organizations' })).toBeVisible()
    await expect(page.getByRole('link', { name: 'Observability' })).toBeVisible()
    await expect(page.getByRole('link', { name: 'Conversations' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'Channels' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'Bots' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'Contacts' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'Settings' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'Team' })).toHaveCount(0)
    expect(tenantCalls).toEqual([])
  })

  test('super_admin opening a tenant route is redirected to /tenants with no tenant API calls', async ({ page }) => {
    await setupSuperAdminAuth(page)
    await mockTenantsBackend(page, { tenants: [] })
    const tenantCalls = spyRequests(page, TENANT_API_RE)

    await page.goto('/conversations')
    await expect(page).toHaveURL(/\/tenants$/, { timeout: 15000 })
    await expect(page.getByRole('heading', { name: 'Organizations' })).toBeVisible({ timeout: 15000 })
    expect(tenantCalls).toEqual([])
  })

  test('super_admin login lands on /tenants', async ({ page }) => {
    await page.context().addCookies([
      { name: 'locale', value: 'en', domain: 'localhost', path: '/' },
    ])
    await page.addInitScript(() => {
      localStorage.removeItem('access_token')
      localStorage.removeItem('refresh_token')
      localStorage.removeItem('auth-storage')
    })
    await page.route('**/api/v1/auth/login', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          success: true,
          data: {
            user: {
              id: 'super-admin-1',
              tenant_id: '',
              email: 'superadmin@platform.local',
              name: 'Super Admin',
              role: 'super_admin',
              status: 'active',
            },
          },
        }),
      })
    })
    await mockTenantsBackend(page, { tenants: [] })

    await page.goto('/login')
    await page.fill('input[type="email"]', 'superadmin@platform.local')
    await page.fill('input[type="password"]', 'super-secret')
    await page.click('button[type="submit"]')
    await expect(page).toHaveURL(/\/tenants$/, { timeout: 15000 })
    await expect(page.getByRole('heading', { name: 'Organizations' })).toBeVisible({ timeout: 15000 })
  })

  for (const role of ['admin', 'owner'] as const) {
    test(`tenant ${role} has no platform navigation and is denied platform routes without API calls`, async ({ page }) => {
      await setupAuth(page, role)
      await mockEmptyEndpoints(page)
      const platformCalls = spyRequests(page, PLATFORM_API_RE)

      await page.goto('/contacts')
      await expect(page.getByRole('link', { name: 'Conversations' })).toBeVisible({ timeout: 15000 })
      await expect(page.getByRole('link', { name: 'Channels' })).toBeVisible()
      await expect(page.getByRole('link', { name: 'Team' })).toBeVisible()
      await expect(page.getByRole('link', { name: 'Organizations' })).toHaveCount(0)
      await expect(page.getByRole('link', { name: 'Observability' })).toHaveCount(0)

      await page.goto('/tenants')
      await expect(page.getByText('Access denied', { exact: true })).toBeVisible({ timeout: 15000 })
      await page.goto('/observability')
      await expect(page.getByText('Access denied', { exact: true })).toBeVisible({ timeout: 15000 })
      expect(platformCalls).toEqual([])
    })
  }

  test('agent remains denied platform routes without platform API calls', async ({ page }) => {
    await setupAgentAuth(page)
    await mockEmptyEndpoints(page)
    const platformCalls = spyRequests(page, PLATFORM_API_RE)

    await page.goto('/tenants')
    await expect(page.getByText('Access denied', { exact: true })).toBeVisible({ timeout: 15000 })
    await page.goto('/observability')
    await expect(page.getByText('Access denied', { exact: true })).toBeVisible({ timeout: 15000 })
    expect(platformCalls).toEqual([])
  })

  test('supervisor remains denied /observability without platform API calls', async ({ page }) => {
    await setupAuth(page, 'supervisor')
    const platformCalls = spyRequests(page, PLATFORM_API_RE)

    await page.goto('/observability')
    await expect(page.getByText('Access denied', { exact: true })).toBeVisible({ timeout: 15000 })
    expect(platformCalls).toEqual([])
  })

  test('super_admin on /observability does not call tenant APIs', async ({ page }) => {
    await setupSuperAdminAuth(page)
    await mockObservability(page)
    const tenantCalls = spyRequests(page, TENANT_API_RE)

    await page.goto('/observability')
    await expect(page.getByText('Observability').first()).toBeVisible({ timeout: 15000 })
    await expect(page.getByRole('tab', { name: /Logs/i })).toBeVisible()
    expect(tenantCalls).toEqual([])
  })
})
