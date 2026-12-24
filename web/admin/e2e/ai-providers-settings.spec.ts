import { test, expect } from '@playwright/test'
import { setupAuth } from './helpers'

const SETTINGS_PROVIDERS = [
  { name: 'openai', label: 'OpenAI', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
]

test.describe('AI providers settings — Validate action', () => {
  test('renders Validate and sends the typed token with success and failure toasts', async ({ page }) => {
    await setupAuth(page)
    for (const endpoint of ['conversations', 'channels', 'contacts', 'bots', 'flows', 'knowledge-bases']) {
      await page.route(`**/api/v1/${endpoint}**`, (route) =>
        route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ success: true, data: [] }),
        }),
      )
    }
    await page.route('**/api/v1/settings/ai-providers', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ success: true, data: { providers: SETTINGS_PROVIDERS } }),
      }),
    )
    const validates: Record<string, unknown>[] = []
    let fail = false
    await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
      validates.push(JSON.parse(route.request().postData() ?? '{}') as Record<string, unknown>)
      if (fail) {
        // 400 (not 401) keeps the api client from triggering its refresh/retry.
        await route.fulfill({
          status: 400,
          contentType: 'application/json',
          body: JSON.stringify({ success: false, error: { code: '400', message: 'invalid token' } }),
        })
        return
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ success: true, data: { provider: 'openai', models: ['gpt-4'] } }),
      })
    })

    await page.goto('/settings')
    await page.getByRole('button', { name: 'AI Providers' }).click()
    await expect(page.getByRole('heading', { name: 'AI Providers' })).toBeVisible({ timeout: 15000 })
    await expect(page.getByLabel('Provider token', { exact: true })).toBeVisible()
    const input = page.getByPlaceholder('type to set/update')
    const validate = page.getByRole('button', { name: 'Validate' })
    await expect(validate).toBeVisible()

    await input.fill('sk-settings-key')
    await validate.click()
    await expect.poll(() => validates.length).toBe(1)
    expect(validates[0]).toEqual({ api_key: 'sk-settings-key' })
    await expect(page.getByText('Token accepted by the provider').first()).toBeVisible()

    fail = true
    await input.fill('sk-bad-key')
    await validate.click()
    await expect.poll(() => validates.length).toBe(2)
    expect(validates[1]).toEqual({ api_key: 'sk-bad-key' })
    await expect(page.getByText('Token not accepted by the provider').first()).toBeVisible()
  })
})
