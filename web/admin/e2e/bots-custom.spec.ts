import { test, expect, type Page, type Route, type Locator } from '@playwright/test'
import type { Bot } from '../src/types'
import { setupAuth } from './helpers'

// "Modelo custom por bot": the admin lets a bot point at an operator-owned
// OpenAI-compatible endpoint. The detail page normalizes the URL with a
// ~130-line JS mirror of the backend's egress.NormalizeBaseURL
// (internal/egress/policy.go) and compares normalized forms to decide
// "destination changed" — a divergence would send a 400 or silently reuse a
// credential for a new destination.
//
// Expected URL values below are the real egress.NormalizeBaseURL outputs,
// captured with `go test` against internal/egress when this spec was written.
// Wire contracts differ by design:
// - detail page: sends the normalized form (discovery + save);
// - create dialog: sends the trimmed input verbatim; the backend normalizes
//   before storing (validateCustomBotConfig/normalizeCustomConfig).

type Body = Record<string, unknown>

const DISCOVERY_MODELS = [{ id: 'modelo-1' }, { id: 'modelo-2' }]

async function fulfillJson(route: Route, payload: unknown, status = 200) {
  await route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(payload) })
}

const baseConfig = {
  system_prompt: '',
  temperature: 0.7,
  max_tokens: 1024,
  context_window: 4096,
  confidence_threshold: 0.7,
  welcome_message: '',
  fallback_message: '',
  knowledge_base_ids: [],
  escalation_rules: [],
}

const customBot = (customBaseUrl: string): Bot => ({
  id: 'bot-1',
  tenant_id: 'tenant-1',
  name: 'Bot Custom',
  type: 'customer_service',
  provider: 'custom',
  model: 'modelo-1',
  status: 'active',
  channels: [],
  config: { ...baseConfig, custom_base_url: customBaseUrl, custom_api_key: '__redacted__' },
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-15T00:00:00Z',
})

const openaiBot: Bot = {
  ...customBot(''),
  provider: 'openai',
  model: 'gpt-4',
  config: { ...baseConfig },
}

// Minimal mirror of the real handler's rejection rules (the handler runs
// egress.NormalizeBaseURL on base_url and answers 400 before any upstream
// call): query, fragment, userinfo and '..' segments (raw or %2E-encoded).
function backendWouldReject(raw: string): boolean {
  if (raw.includes('?') || raw.includes('#')) return true
  const authority = raw.slice(raw.indexOf('://') + 3).split(/[/?#]/)[0]
  if (authority.includes('@')) return true
  return /(^|\/)(\.\.|%2e%2e)(\/|$)/i.test(raw)
}

async function mockCustomModels(page: Page, captures: Body[]) {
  await page.route('**/api/v1/ai/custom-models', async (route) => {
    const body = JSON.parse(route.request().postData() ?? '{}') as Body
    captures.push(body)
    if (backendWouldReject(String(body.base_url ?? ''))) {
      await fulfillJson(route, { success: false, error: { code: '400', message: 'invalid base_url' } }, 400)
      return
    }
    await fulfillJson(route, { success: true, data: { models: DISCOVERY_MODELS } })
  })
}

type DetailCaptures = { botPuts: Body[]; configPuts: Body[] }

// The detail page loads: bot, channels, knowledge bases; saves go to
// PUT /bots/:id (bot fields) and PUT /bots/:id/config (general config).
async function mockBotDetail(page: Page, bot: Bot, caps: DetailCaptures) {
  // List first: Playwright matches the most recently registered route first,
  // so the specific routes below take precedence.
  await page.route('**/api/v1/bots**', (route) =>
    fulfillJson(route, { success: true, data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 } }),
  )
  await page.route('**/api/v1/bots/bot-1', async (route) => {
    if (route.request().method() === 'PUT') {
      caps.botPuts.push(JSON.parse(route.request().postData() ?? '{}'))
    }
    await fulfillJson(route, { success: true, data: bot })
  })
  await page.route('**/api/v1/bots/bot-1/config', async (route) => {
    caps.configPuts.push(JSON.parse(route.request().postData() ?? '{}'))
    await fulfillJson(route, { success: true, data: {} })
  })
  await page.route('**/api/v1/channels**', (route) => fulfillJson(route, { success: true, data: [] }))
  await page.route('**/api/v1/knowledge-bases**', (route) => fulfillJson(route, { success: true, data: [] }))
}

async function openBotDetail(page: Page) {
  await page.goto('/bots/bot-1')
  // Rendered only once the bot is loaded (loading state shows skeletons).
  await expect(page.getByRole('button', { name: 'Save Changes' })).toBeVisible({ timeout: 15000 })
}

const detailUrlInput = (page: Page) => page.getByPlaceholder('https://api.exemplo.com/v1')
const detailTokenInput = (page: Page) => page.getByPlaceholder('Leave blank to keep the current token')
const viewModelsButton = (page: Page) => page.getByRole('button', { name: 'View models' })
const saveChangesButton = (page: Page) => page.getByRole('button', { name: 'Save Changes' })

// The custom model select shows its placeholder until a discovered model is
// picked; only discovery populates the options.
async function selectDiscoveredModel(page: Page) {
  await page.getByRole('combobox').filter({ hasText: 'No models found' }).click()
  await page.getByRole('option', { name: 'modelo-1' }).click()
}

test.describe('Bots — custom provider', () => {
  test.beforeEach(async ({ page }) => {
    await setupAuth(page)
  })

  test.describe('create dialog', () => {
    async function openCreateDialog(page: Page) {
      await page.goto('/bots')
      await page.getByRole('button', { name: 'Create Bot' }).first().click()
      const dialog = page.getByRole('dialog')
      await expect(dialog).toBeVisible({ timeout: 15000 })
      return dialog
    }

    async function pickCustomProvider(page: Page, dialog: Locator) {
      await dialog.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
    }

    test('discovers models and posts the custom create payload', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await page.route('**/api/v1/bots', async (route) => {
        if (route.request().method() === 'POST') {
          created.push(JSON.parse(route.request().postData() ?? '{}'))
          await fulfillJson(route, { success: true, data: customBot('https://api.exemplo.com/v1') }, 201)
          return
        }
        await fulfillJson(route, {
          success: true,
          data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 },
        })
      })
      await mockCustomModels(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickCustomProvider(page, dialog)
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1/')
      await dialog.locator('#custom-api-key').fill('nk-token-4')
      await dialog.getByRole('button', { name: 'View models' }).click()

      // The create dialog sends the trimmed input verbatim; the backend
      // normalizes it before storing (…/v1/ → …/v1, verified in Go).
      await expect.poll(() => discovery).toEqual([{ base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-4' }])
      // Discovery landed: pick the model explicitly. The closed Select trigger
      // keeps showing the placeholder for programmatically set values, so the
      // dropdown is the only deterministic signal — and picking it commits
      // formData.model, which the submit gate reads.
      await dialog.getByRole('combobox').filter({ hasText: 'No models found' }).click()
      await page.getByRole('option', { name: 'modelo-1' }).click()
      await expect(page.getByRole('option', { name: 'modelo-1' })).toHaveCount(0)
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect.poll(() => created).toEqual([
        {
          name: 'Bot Custom Novo',
          type: 'customer_service',
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1/',
          custom_api_key: 'nk-token-4',
        },
      ])
      await expect(page.getByRole('dialog')).toHaveCount(0)
    })

    test('rejects invalid URLs and never creates the bot', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await page.route('**/api/v1/bots', async (route) => {
        if (route.request().method() === 'POST') {
          created.push(JSON.parse(route.request().postData() ?? '{}'))
        }
        await fulfillJson(route, {
          success: true,
          data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 },
        })
      })
      await mockCustomModels(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickCustomProvider(page, dialog)

      // Client-side gate (isCustomUrl) blocks non-http(s) before any request.
      await dialog.locator('#custom-base-url').fill('ftp://api.exemplo.com/v1')
      await dialog.getByRole('button', { name: 'View models' }).click()
      await expect(page.getByText('Error').first()).toBeVisible()
      expect(discovery).toHaveLength(0)

      // Query/fragment pass the client gate but the backend rejects them.
      const backendRejected = ['https://api.exemplo.com/v1?trace=1', 'https://api.exemplo.com/v1#frag']
      for (const [i, bad] of backendRejected.entries()) {
        await dialog.locator('#custom-base-url').fill(bad)
        await dialog.getByRole('button', { name: 'View models' }).click()
        // Capture first (no race with a still-visible earlier toast), then toast.
        await expect.poll(() => discovery).toHaveLength(i + 1)
        await expect(page.getByText(/invalid base_url/).first()).toBeVisible()
      }
      await expect.poll(() => discovery).toEqual(
        backendRejected.map((base_url) => ({ base_url, api_key: '' })),
      )

      // No discovered model: submit is blocked and nothing is created.
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      expect(created).toHaveLength(0)
    })
  })

  test.describe('edit detail', () => {
    test('unchanged destination keeps the stored token', async ({ page }) => {
      // Stored form carries a trailing slash; the edit appends another one.
      // Both normalize to the saved destination, so discovery must reuse the
      // stored credential (bot_id, stored URL verbatim) and save must not
      // resend URL or token — the backend keeps them.
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1/'), caps)
      await mockCustomModels(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://api.exemplo.com/v1//')
      await expect(viewModelsButton(page)).toBeEnabled()
      await viewModelsButton(page).click()
      await selectDiscoveredModel(page)
      await expect.poll(() => discovery).toEqual([{ base_url: 'https://api.exemplo.com/v1/', bot_id: 'bot-1' }])

      await saveChangesButton(page).click()
      // Save completes (button re-disabled); no bot PUT carries URL/token.
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)
    })

    test('changed destination requires re-auth and sends the normalized URL', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockCustomModels(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      // New destination with no credential: discovery is gated.
      await expect(viewModelsButton(page)).toBeDisabled()
      await detailTokenInput(page).fill('nk-token-2')
      await expect(viewModelsButton(page)).toBeEnabled()
      await viewModelsButton(page).click()
      await selectDiscoveredModel(page)
      // No bot_id: the stored token may not travel to a new destination.
      await expect.poll(() => discovery).toEqual([{ base_url: 'https://novo.exemplo.com/v2', api_key: 'nk-token-2' }])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(caps.botPuts).toEqual([
        { custom_base_url: 'https://novo.exemplo.com/v2', custom_api_key: 'nk-token-2' },
      ])
    })

    test('invalid URLs disable discovery', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockCustomModels(page, discovery)
      await openBotDetail(page)

      for (const bad of [
        'https://api.exemplo.com/v1?trace=1',
        'https://api.exemplo.com/v1/../v2',
        'https://api.exemplo.com/%2E%2E/v1',
        'ftp://api.exemplo.com/v1',
      ]) {
        await detailUrlInput(page).fill(bad)
        await expect(viewModelsButton(page)).toBeDisabled()
      }
      expect(discovery).toHaveLength(0)
    })

    test('converts an openai bot to custom', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBot, caps)
      await mockCustomModels(page, discovery)
      await openBotDetail(page)

      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      await expect(page.getByText('Custom Model')).toBeVisible()

      await detailUrlInput(page).fill('https://api.exemplo.com/v1/')
      await detailTokenInput(page).fill('nk-token-3')
      await viewModelsButton(page).click()
      await selectDiscoveredModel(page)
      await expect.poll(() => discovery).toEqual([{ base_url: 'https://api.exemplo.com/v1', api_key: 'nk-token-3' }])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(caps.botPuts).toEqual([
        {
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1',
          custom_api_key: 'nk-token-3',
        },
      ])
    })

    test('partial save keeps pending config and retry does not resend the credential', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1')
      let saved: Bot = initial
      let configRequests = 0
      await mockBotDetail(page, initial, caps)
      // Registered after mockBotDetail: newer routes take precedence.
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() === 'PUT') {
          const body = JSON.parse(route.request().postData() ?? '{}') as Body
          caps.botPuts.push(body)
          saved = {
            ...saved,
            provider: (body.provider as Bot['provider'] | undefined) ?? saved.provider,
            model: typeof body.model === 'string' ? body.model : saved.model,
            config: {
              ...saved.config,
              custom_base_url:
                typeof body.custom_base_url === 'string' ? body.custom_base_url : saved.config.custom_base_url,
              // The API never echoes the token: the saved copy carries the redacted form.
              custom_api_key:
                typeof body.custom_api_key === 'string' ? '__redacted__' : saved.config.custom_api_key,
            },
          }
        }
        await fulfillJson(route, { success: true, data: saved })
      })
      await page.route('**/api/v1/bots/bot-1/config', async (route) => {
        caps.configPuts.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        configRequests += 1
        if (configRequests === 1) {
          await fulfillJson(
            route,
            { success: false, error: { code: '500', message: 'config save failed' } },
            500,
          )
          return
        }
        await fulfillJson(route, { success: true, data: {} })
      })
      await mockCustomModels(page, discovery)
      await openBotDetail(page)

      // Bot/credential change (first PUT) plus a pending general config change.
      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-4')
      await viewModelsButton(page).click()
      await selectDiscoveredModel(page)
      await page.locator('input[type="number"]').first().fill('2048')

      await saveChangesButton(page).click()
      await expect(
        page.getByText('Model settings saved. Retry saving the remaining settings.'),
      ).toBeVisible()
      await expect(saveChangesButton(page)).toBeEnabled()
      await expect.poll(() => caps.botPuts).toEqual([
        { custom_base_url: 'https://novo.exemplo.com/v2', custom_api_key: 'nk-token-4' },
      ])
      await expect.poll(() => caps.configPuts).toEqual([{ max_tokens: 2048 }])

      // Retry: only the pending config is sent; the already-applied model
      // settings (including the credential) must not be resent.
      await saveChangesButton(page).click()
      await expect.poll(() => caps.configPuts.length).toBe(2)
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toHaveLength(1)
      expect(caps.configPuts).toEqual([{ max_tokens: 2048 }, { max_tokens: 2048 }])
      for (const payload of caps.configPuts) {
        expect(payload).not.toHaveProperty('custom_api_key')
        expect(payload).not.toHaveProperty('custom_base_url')
      }
    })
  })

  test.describe('normalization parity with egress.NormalizeBaseURL', () => {
    // Each pair: input typed in the detail page → the exact form the Go
    // backend produces and the frontend must send (discovery + save).
    const cases: [string, string][] = [
      ['https://api.exemplo.com/v1/', 'https://api.exemplo.com/v1'],
      ['https://api.exemplo.com/v1///', 'https://api.exemplo.com/v1'],
      ['https://API.Exemplo.COM:8443/v1', 'https://API.Exemplo.COM:8443/v1'],
      ['http://localhost:11434/api/', 'http://localhost:11434/api'],
      ['https://api.exemplo.com/v1%2Fopenai', 'https://api.exemplo.com/v1%2Fopenai'],
      ['https://api.exemplo.com/v1%ff', 'https://api.exemplo.com/v1%ff'],
      ["https://api.exemplo.com/v1!x'y(z)[q]*w", "https://api.exemplo.com/v1!x'y(z)[q]*w"],
      ['https://api.exemplo.com/./v1', 'https://api.exemplo.com/./v1'],
    ]

    for (const [input, expected] of cases) {
      test(`sends ${expected} for ${input}`, async ({ page }) => {
        const caps: DetailCaptures = { botPuts: [], configPuts: [] }
        const discovery: Body[] = []
        // Saved URL is a different destination: the edit is a real change and
        // requires the token, so both payloads travel together.
        await mockBotDetail(page, customBot('https://salvo.exemplo.com/v1'), caps)
        await mockCustomModels(page, discovery)
        await openBotDetail(page)

        await detailUrlInput(page).fill(input)
        await detailTokenInput(page).fill('nk-token-1')
        await viewModelsButton(page).click()
        await selectDiscoveredModel(page)
        await expect.poll(() => discovery).toEqual([{ base_url: expected, api_key: 'nk-token-1' }])

        await saveChangesButton(page).click()
        await expect(saveChangesButton(page)).toBeDisabled()
        await expect(caps.botPuts).toEqual([
          { custom_base_url: expected, custom_api_key: 'nk-token-1' },
        ])
        // The custom fields must never leak into the config payload.
        expect(caps.configPuts).toHaveLength(0)
      })
    }
  })
})
