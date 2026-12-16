import { test, expect } from '@playwright/test'
import { setupAuth } from './helpers'

async function mockDashboardEndpoints(page: import('@playwright/test').Page) {
  await page.route('**/api/v1/analytics/overview**', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        success: true,
        data: {
          total_conversations: 12,
          resolution_rate: 0.85,
          avg_first_response_ms: 42000,
        },
      }),
    })
  })

  await page.route('**/api/v1/conversations**', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        success: true,
        data: [],
        meta: {
          page: 1,
          page_size: 20,
          total_pages: 0,
          total_items: 0,
          has_next: false,
          has_previous: false,
        },
      }),
    })
  })

  await page.route('**/api/v1/channels**', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        success: true,
        data: [],
      }),
    })
  })

  await page.route('**/api/v1/bots**', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        success: true,
        data: {
          data: [],
          pagination: {
            total: 0,
            page: 1,
            page_size: 20,
            pages: 0,
          },
        },
      }),
    })
  })

  await page.route('**/api/v1/contacts**', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({
        success: true,
        data: [],
        meta: {
          page: 1,
          page_size: 1,
          total_pages: 0,
          total_items: 0,
          has_next: false,
          has_previous: false,
        },
      }),
    })
  })
}

test.describe('Dashboard', () => {
  test.beforeEach(async ({ page }) => {
    await setupAuth(page)
    await mockDashboardEndpoints(page)
  })

  test('loads dashboard page', async ({ page }) => {
    await page.goto('/dashboard')
    await expect(page).toHaveURL(/dashboard/, { timeout: 15000 })
  })

  test('shows not available when a refresh fails after the active bots count was cached', async ({ page }) => {
    let activeCountRequests = 0

    // First active-count response populates the cache; the refresh after the
    // activation below fails, so the stale total must not be shown.
    await page.route('**/api/v1/bots**', async (route) => {
      const request = route.request()
      const url = new URL(request.url())

      if (request.method() === 'POST' && url.pathname.endsWith('/activate')) {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ success: true, data: { message: 'Bot activated' } }),
        })
        return
      }

      if (url.searchParams.get('status') === 'active') {
        activeCountRequests++
        if (activeCountRequests === 1) {
          await route.fulfill({
            status: 200,
            contentType: 'application/json',
            body: JSON.stringify({
              success: true,
              data: {
                data: [],
                pagination: { total: 2, page: 1, page_size: 20, pages: 1 },
              },
            }),
          })
        } else {
          await route.fulfill({
            status: 500,
            contentType: 'application/json',
            body: JSON.stringify({
              success: false,
              error: { code: 'INTERNAL_ERROR', message: 'bots unavailable' },
              message: 'bots unavailable',
            }),
          })
        }
        return
      }

      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          success: true,
          data: {
            data: [
              {
                id: 'bot-1',
                tenant_id: 'tenant-1',
                name: 'Bot Inativo',
                type: 'conversational',
                provider: 'openai',
                model: 'gpt-4',
                status: 'inactive',
                channel_ids: [],
                created_at: '2024-01-01T00:00:00Z',
                updated_at: '2024-01-15T00:00:00Z',
              },
            ],
            pagination: { total: 1, page: 1, page_size: 20, pages: 1 },
          },
        }),
      })
    })

    await page.goto('/dashboard')

    const activeBotsCard = page.locator('.lk-stat').filter({ hasText: 'Active Bots' })
    await expect(activeBotsCard.locator('.lk-stat-value')).toHaveText('2', { timeout: 15000 })

    // Client-side navigation keeps the QueryClient cache populated.
    await page.locator('a[href="/bots"]').first().click()
    await expect(page.getByText('Bot Inativo')).toBeVisible({ timeout: 15000 })

    const botCard = page.locator('[class*="hover:border-primary"]').filter({ hasText: 'Bot Inativo' })
    await botCard.locator('button[aria-haspopup="menu"]').click()
    await page.getByRole('menuitem', { name: 'Activate' }).click()
    await expect(page.getByText('Status updated', { exact: true })).toBeVisible({ timeout: 15000 })

    await page.locator('a[href="/dashboard"]').first().click()
    await expect(page).toHaveURL(/\/dashboard/)
    await expect(activeBotsCard.locator('.lk-stat-value')).toHaveText('Not available', { timeout: 15000 })
  })

  test('sidebar navigation is visible', async ({ page }) => {
    await page.goto('/dashboard')

    // Sidebar links use href-based navigation; pt-BR labels
    // Check that a link to /conversations exists
    await expect(page.locator('a[href="/conversations"]')).toBeVisible({ timeout: 15000 })
  })

  test('can navigate to channels page', async ({ page }) => {
    await page.goto('/dashboard')

    await page.locator('a[href="/channels"]').click({ timeout: 15000 })
    await expect(page).toHaveURL(/channels/, { timeout: 10000 })
  })

  test('can navigate to contacts page', async ({ page }) => {
    await page.goto('/dashboard')

    await page.locator('a[href="/contacts"]').click({ timeout: 15000 })
    await expect(page).toHaveURL(/contacts/, { timeout: 10000 })
  })
})
