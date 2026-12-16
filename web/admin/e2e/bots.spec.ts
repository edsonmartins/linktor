import { test, expect, type Page, type Route } from '@playwright/test'
import { setupAuth } from './helpers'

async function fulfillJson(route: Route, payload: unknown) {
  await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(payload) })
}

const botFixtures = [
  {
    id: 'bot-1',
    tenant_id: 'tenant-1',
    name: 'Atendimento ao Cliente',
    type: 'conversational',
    provider: 'openai',
    model: 'gpt-4',
    status: 'active',
    channels: ['ch-1'],
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-15T00:00:00Z',
  },
  {
    id: 'bot-2',
    tenant_id: 'tenant-1',
    name: 'Bot de Vendas',
    type: 'conversational',
    provider: 'anthropic',
    model: 'claude-3-sonnet',
    status: 'inactive',
    channels: [],
    created_at: '2024-01-05T00:00:00Z',
    updated_at: '2024-01-10T00:00:00Z',
  },
]

const channelFixtures = [
  { id: 'ch-1', name: 'Assigned Channel', type: 'webchat' },
  { id: 'ch-2', name: 'Unassigned Channel', type: 'webchat' },
]

async function mockBots(page: Page) {
  await page.route('**/api/v1/bots**', (route) =>
    fulfillJson(route, {
      success: true,
      data: {
        data: botFixtures,
        total: botFixtures.length,
        page: 1,
        per_page: 20,
        total_pages: 1,
      },
    }),
  )

  for (const endpoint of ['conversations', 'contacts', 'flows']) {
    await page.route(`**/api/v1/${endpoint}**`, (route) =>
      fulfillJson(route, { success: true, data: [] }),
    )
  }
  await page.route('**/api/v1/channels**', (route) =>
    fulfillJson(route, { success: true, data: channelFixtures }),
  )
}

test.describe('Bots Page', () => {
  test.beforeEach(async ({ page }) => {
    await setupAuth(page)
    await mockBots(page)
  })

  test('lists bots', async ({ page }) => {
    await page.goto('/bots')

    await expect(page.getByText('Atendimento ao Cliente')).toBeVisible({ timeout: 15000 })
    await expect(page.getByText('Bot de Vendas')).toBeVisible()
  })

  test('shows channel counts', async ({ page }) => {
    await page.goto('/bots')

    await expect(page.getByText('Atendimento ao Cliente')).toBeVisible({ timeout: 15000 })
    await expect(page.getByText('1 channels', { exact: true })).toBeVisible()
    await expect(page.getByText('0 channels', { exact: true })).toBeVisible()
  })

  test('shows Remove for assigned channel and Assign for unassigned channel', async ({ page }) => {
    await page.route('**/api/v1/bots/bot-1', (route) =>
      fulfillJson(route, { success: true, data: botFixtures[0] }),
    )
    await page.route('**/api/v1/knowledge-bases**', (route) =>
      fulfillJson(route, { success: true, data: [] }),
    )

    await page.goto('/bots/bot-1')
    await expect(page.getByRole('button', { name: 'Save Changes' })).toBeVisible({ timeout: 15000 })
    await page.getByRole('tab', { name: 'Channels' }).click()

    const channelRow = (name: string) =>
      page
        .locator('div.justify-between.gap-3.rounded-lg.border')
        .filter({ has: page.getByText(name, { exact: true }) })

    await expect(channelRow('Assigned Channel').getByRole('button', { name: 'Remove' })).toBeVisible()
    await expect(channelRow('Assigned Channel').getByRole('button', { name: 'Assign' })).toHaveCount(0)
    await expect(channelRow('Unassigned Channel').getByRole('button', { name: 'Assign' })).toBeVisible()
    await expect(channelRow('Unassigned Channel').getByRole('button', { name: 'Remove' })).toHaveCount(0)
  })

  test('shows bot status', async ({ page }) => {
    await page.goto('/bots')

    await expect(page.getByText('Atendimento ao Cliente')).toBeVisible({ timeout: 15000 })
    await expect(page.getByText(/active/i).first()).toBeVisible()
  })

  test('shows bot provider', async ({ page }) => {
    await page.goto('/bots')

    await expect(page.getByText('Atendimento ao Cliente')).toBeVisible({ timeout: 15000 })
    await expect(page.getByText(/openai|gpt-4/i).first()).toBeVisible()
  })
})
