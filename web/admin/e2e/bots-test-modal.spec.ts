import { test, expect, type Page, type Route } from '@playwright/test'
import type { Bot } from '../src/types'
import { setupAuth } from './helpers'

// Test modal: POST /bots/:id/test returns BotResponse (content, confidence,
// should_escalate...). The modal must show the inference content and must not
// present confidence/escalation fields; resubmitting must clear the previous
// result while the new test is pending.

const PROVIDERS = [
  { name: 'openai', label: 'OpenAI', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
]

const bot: Bot = {
  id: 'bot-1',
  tenant_id: 'tenant-1',
  name: 'Bot Teste',
  type: 'customer_service',
  provider: 'openai',
  model: 'gpt-4',
  status: 'active',
  channels: [],
  config: {
    system_prompt: '',
    temperature: 0.7,
    max_tokens: 1024,
    context_window: 4096,
    confidence_threshold: 0.7,
    welcome_message: '',
    fallback_message: '',
    knowledge_base_ids: [],
    escalation_rules: [],
  },
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-15T00:00:00Z',
}

async function fulfillJson(route: Route, payload: unknown, status = 200) {
  await route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(payload) })
}

async function openTestModal(page: Page) {
  await page.route('**/api/v1/ai/providers', (route) =>
    fulfillJson(route, { success: true, data: { providers: PROVIDERS } }),
  )
  await page.route('**/api/v1/bots**', (route) =>
    fulfillJson(route, { success: true, data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 } }),
  )
  await page.route('**/api/v1/bots/bot-1', (route) => fulfillJson(route, { success: true, data: bot }))
  await page.route('**/api/v1/channels**', (route) => fulfillJson(route, { success: true, data: [] }))
  await page.route('**/api/v1/knowledge-bases**', (route) => fulfillJson(route, { success: true, data: [] }))

  await page.goto('/bots/bot-1')
  const testButton = page.getByRole('button', { name: 'Test Bot' })
  await expect(testButton).toBeEnabled({ timeout: 15000 })
  await testButton.click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText('Test Bot')).toBeVisible()
  return dialog
}

// Real backend response shape (internal/application/service/ai_provider.go).
function botResponse(content: string) {
  return {
    success: true,
    data: {
      content,
      confidence: 0.8,
      should_escalate: false,
      tokens_used: 12,
      latency_ms: 45,
    },
  }
}

test.describe('Bot test modal', () => {
  test.beforeEach(async ({ page }) => {
    await setupAuth(page)
  })

  test('shows the inference response content returned by the test endpoint', async ({ page }) => {
    const requests: Array<Record<string, unknown>> = []
    const dialog = await openTestModal(page)
    await page.route('**/api/v1/bots/bot-1/test', async (route) => {
      requests.push(JSON.parse(route.request().postData() ?? '{}') as Record<string, unknown>)
      await fulfillJson(route, botResponse('Boa Vista é a capital de Roraima.'))
    })

    await dialog.getByPlaceholder('Type a message...').fill('Qual a capital de RR?')
    await dialog.locator('button:has(svg.lucide-send)').click()

    await expect.poll(() => requests.length).toBe(1)
    expect(requests[0]).toEqual({ message: 'Qual a capital de RR?' })
    await expect(dialog.getByText('Boa Vista é a capital de Roraima.')).toBeVisible()
  })

  test('does not show Confidence or Escalate fields', async ({ page }) => {
    const dialog = await openTestModal(page)
    await page.route('**/api/v1/bots/bot-1/test', (route) =>
      fulfillJson(route, botResponse('Boa Vista é a capital de Roraima.')),
    )

    await dialog.getByPlaceholder('Type a message...').fill('Qual a capital de RR?')
    await dialog.locator('button:has(svg.lucide-send)').click()

    await expect(dialog.getByText('Response', { exact: true })).toBeVisible()
    await expect(dialog.getByText('Confidence', { exact: true })).toHaveCount(0)
    await expect(dialog.getByText('Escalate?', { exact: true })).toHaveCount(0)
  })

  test('clears the previous response while a new test is pending', async ({ page }) => {
    let requests = 0
    let releaseSecond!: () => void
    const secondRequestReceived = new Promise<void>((resolve) => {
      releaseSecond = resolve
    })
    let allowSecondResponse!: () => void
    const waitForSecondResponse = new Promise<void>((resolve) => {
      allowSecondResponse = resolve
    })

    const dialog = await openTestModal(page)
    await page.route('**/api/v1/bots/bot-1/test', async (route) => {
      requests += 1
      if (requests === 1) {
        await fulfillJson(route, botResponse('Primeira resposta'))
        return
      }
      releaseSecond()
      await waitForSecondResponse
      await fulfillJson(route, botResponse('Segunda resposta'))
    })
    const input = dialog.getByPlaceholder('Type a message...')
    const send = dialog.locator('button:has(svg.lucide-send)')

    await input.fill('primeira pergunta')
    await send.click()
    await expect(dialog.getByText('Response', { exact: true })).toBeVisible()

    await input.fill('segunda pergunta')
    await send.click()
    await secondRequestReceived
    // The previous response card must not stay on screen while the new test
    // is in flight.
    await expect(dialog.getByText('Response', { exact: true })).toHaveCount(0)

    allowSecondResponse()
    await expect(dialog.getByText('Segunda resposta')).toBeVisible()
    await expect(dialog.getByText('Primeira resposta')).toHaveCount(0)
  })

  test('blocks a second submission while a test is pending', async ({ page }) => {
    let requests = 0
    let releaseFirst!: () => void
    const firstRequestReceived = new Promise<void>((resolve) => {
      releaseFirst = resolve
    })
    let allowFirstResponse!: () => void
    const waitForFirstResponse = new Promise<void>((resolve) => {
      allowFirstResponse = resolve
    })

    const dialog = await openTestModal(page)
    await page.route('**/api/v1/bots/bot-1/test', async (route) => {
      requests += 1
      releaseFirst()
      await waitForFirstResponse
      await fulfillJson(route, botResponse('Resposta única'))
    })
    const input = dialog.getByPlaceholder('Type a message...')
    const send = dialog.locator('button:has(svg.lucide-send)')

    await input.fill('primeira pergunta')
    await send.click()
    await firstRequestReceived

    // Pending: the send button is disabled and the card is clear.
    await expect(send).toBeDisabled()
    await expect(dialog.getByText('Response', { exact: true })).toHaveCount(0)
    expect(requests).toBe(1)

    // Enter in the input (not disabled) must not fire a concurrent request.
    await input.fill('segunda pergunta')
    await input.press('Enter')

    // Deterministic sync: release the first request and wait for its card.
    // A second request fired by Enter was dispatched before this point, so it
    // would already have reached the route handler and bumped `requests`.
    allowFirstResponse()
    await expect(dialog.getByText('Resposta única')).toBeVisible()
    await expect(dialog.getByText('Response', { exact: true })).toBeVisible()
    expect(requests).toBe(1)

    // Still exactly one request after the response completes.
    await expect(send).toBeEnabled()
    expect(requests).toBe(1)
  })
})
