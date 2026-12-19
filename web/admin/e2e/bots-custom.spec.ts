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
// - [Validate] (both pages): sends the trimmed input verbatim; the backend
//   normalizes it and answers 400 when it is invalid;
// - detail page save: sends the normalized form;
// - create dialog save: sends the trimmed input verbatim; the backend
//   normalizes before storing (validateCustomBotConfig/normalizeCustomConfig).

type Body = Record<string, unknown>

const DISCOVERY_MODELS = ['modelo-1', 'modelo-2']

const provider = (name: string, label: string, credential_policy: 'required' | 'optional') => ({
  name,
  label,
  credential_policy,
  available: true,
  global_credential: name !== 'custom',
  configured: name !== 'custom',
  source: name === 'custom' ? 'none' : 'env',
  has_stored_token: false,
})

const PROVIDERS = [provider('openai', 'OpenAI', 'required'), provider('custom', 'Custom', 'optional')]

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
// call): scheme, query, fragment, userinfo and '..' segments (raw or
// %2E-encoded).
function backendWouldReject(raw: string): boolean {
  if (!/^https?:\/\//i.test(raw)) return true
  if (raw.includes('?') || raw.includes('#')) return true
  const authority = raw.slice(raw.indexOf('://') + 3).split(/[/?#]/)[0]
  if (authority.includes('@')) return true
  return /(^|\/)(\.\.|%2e%2e)(\/|$)/i.test(raw)
}

const withoutTrailingSlash = (url: string) => url.replace(/\/+$/, '')

// Mocks the provider registry and POST /ai/providers/:provider/validate.
// `storedUrl` is the bot's saved endpoint: like the real handler, its stored
// token (bot_id) is only accepted for that same destination.
async function mockProviders(page: Page, captures: Body[], storedUrl = '') {
  await page.route('**/api/v1/ai/providers', (route) =>
    fulfillJson(route, { success: true, data: { providers: PROVIDERS } }),
  )
  await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
    const name = new URL(route.request().url()).pathname.split('/').at(-2)
    const body = JSON.parse(route.request().postData() ?? '{}') as Body
    captures.push({ provider: name, ...body })
    if (name === 'custom') {
      const baseUrl = String(body.base_url ?? '')
      const tokenForOtherDestination =
        body.bot_id !== undefined && withoutTrailingSlash(baseUrl) !== withoutTrailingSlash(storedUrl)
      if (backendWouldReject(baseUrl) || tokenForOtherDestination) {
        await fulfillJson(route, { success: false, error: { code: '400', message: 'invalid base_url' } }, 400)
        return
      }
    }
    const models = name === 'custom' ? DISCOVERY_MODELS : ['gpt-4']
    await fulfillJson(route, { success: true, data: { provider: name, models } })
  })
}

// Opening a form or switching provider lists models on its own. Waits for that
// request and drops it, so the assertions only see what [Validate] sends.
async function settleAutoLoad(captures: Body[], expected: Body) {
  await expect.poll(() => captures.at(-1)).toEqual(expected)
  captures.length = 0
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

async function openBotDetail(page: Page, discovery: Body[], bot: Bot) {
  await page.goto('/bots/bot-1')
  // Rendered only once the bot is loaded (loading state shows skeletons).
  await expect(page.getByRole('button', { name: 'Save Changes' })).toBeVisible({ timeout: 15000 })
  await settleAutoLoad(discovery, {
    provider: bot.provider,
    bot_id: 'bot-1',
    ...(bot.provider === 'custom' ? { base_url: bot.config.custom_base_url } : {}),
  })
}

const detailUrlInput = (page: Page) => page.getByPlaceholder('https://api.exemplo.com/v1')
const detailTokenInput = (page: Page) => page.getByPlaceholder('Leave blank to keep the current token')
const validateButton = (scope: Page | Locator) => scope.getByRole('button', { name: 'Validate', exact: true })
const modelTrigger = (scope: Page | Locator) => scope.locator('button[aria-haspopup="listbox"]')
const tokenAccepted = (page: Page) => page.getByText('Token accepted by the provider', { exact: true }).first()
const tokenRejected = (page: Page) => page.getByText('Token not accepted by the provider', { exact: true }).first()
const saveChangesButton = (page: Page) => page.getByRole('button', { name: 'Save Changes' })

// modelo-2 is never the saved model, so it is only offered after a successful
// listing.
async function selectDiscoveredModel(page: Page, scope: Page | Locator = page) {
  await modelTrigger(scope).click()
  await page.getByRole('option', { name: 'modelo-2' }).click()
  await expect(modelTrigger(scope)).toHaveText('modelo-2')
}

// The bot's saved model stays available, but nothing was listed.
async function expectNoDiscoveredModels(page: Page) {
  await modelTrigger(page).click()
  await expect(page.getByRole('option')).toHaveText(['modelo-1'])
  await page.keyboard.press('Escape')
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

    async function pickCustomProvider(page: Page, dialog: Locator, discovery: Body[]) {
      await dialog.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      await settleAutoLoad(discovery, { provider: 'custom' })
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
      await mockProviders(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickCustomProvider(page, dialog, discovery)
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1/')
      await dialog.getByLabel('Provider token').fill('nk-token-4')
      await validateButton(dialog).click()

      // The create dialog sends the trimmed input verbatim; the backend
      // normalizes it before storing (…/v1/ → …/v1, verified in Go).
      await expect.poll(() => discovery).toEqual([
        { provider: 'custom', base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-4' },
      ])
      await expect(tokenAccepted(page)).toBeVisible()
      await selectDiscoveredModel(page, dialog)
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect.poll(() => created).toEqual([
        {
          name: 'Bot Custom Novo',
          type: 'customer_service',
          provider: 'custom',
          model: 'modelo-2',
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
      await mockProviders(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickCustomProvider(page, dialog, discovery)

      // The backend is the authority on the URL: each one is refused there.
      const rejected = [
        'ftp://api.exemplo.com/v1',
        'https://api.exemplo.com/v1?trace=1',
        'https://api.exemplo.com/v1#frag',
      ]
      for (const [i, bad] of rejected.entries()) {
        await dialog.locator('#custom-base-url').fill(bad)
        await validateButton(dialog).click()
        // Capture first (no race with a still-visible earlier toast), then toast.
        await expect.poll(() => discovery).toHaveLength(i + 1)
        await expect(tokenRejected(page)).toBeVisible()
      }
      expect(discovery).toEqual(rejected.map((base_url) => ({ provider: 'custom', base_url })))

      // No discovered model: submit is blocked and nothing is created.
      await expect(dialog.getByRole('button', { name: 'Create Bot' })).toBeDisabled()
      expect(created).toHaveLength(0)
    })
  })

  test.describe('edit detail', () => {
    test('unchanged destination keeps the stored token', async ({ page }) => {
      // Stored form carries a trailing slash; the edit appends another one.
      // Both normalize to the saved destination, so discovery must reuse the
      // stored credential (bot_id) and save must not resend URL or token — the
      // backend keeps them.
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1/')
      await mockBotDetail(page, bot, caps)
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await openBotDetail(page, discovery, bot)

      await detailUrlInput(page).fill('https://api.exemplo.com/v1//')
      await validateButton(page).click()
      await selectDiscoveredModel(page)
      await expect.poll(() => discovery).toEqual([
        { provider: 'custom', base_url: 'https://api.exemplo.com/v1//', bot_id: 'bot-1' },
      ])

      await saveChangesButton(page).click()
      // Save completes (button re-disabled); the bot PUT carries no URL/token.
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toEqual([{ model: 'modelo-2' }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('changed destination requires re-auth and sends the normalized URL', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps)
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await openBotDetail(page, discovery, bot)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      // New destination with no typed credential: the backend refuses to use
      // the stored token there and nothing is listed.
      await validateButton(page).click()
      await expect(tokenRejected(page)).toBeVisible()
      await expectNoDiscoveredModels(page)

      await detailTokenInput(page).fill('nk-token-2')
      await validateButton(page).click()
      await selectDiscoveredModel(page)
      // With a typed token the request no longer references the stored one.
      await expect.poll(() => discovery).toEqual([
        { provider: 'custom', base_url: 'https://novo.exemplo.com/v2', bot_id: 'bot-1' },
        { provider: 'custom', base_url: 'https://novo.exemplo.com/v2', api_key: 'nk-token-2' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(caps.botPuts).toEqual([
        { model: 'modelo-2', custom_base_url: 'https://novo.exemplo.com/v2', custom_api_key: 'nk-token-2' },
      ])
    })

    test('invalid URLs are rejected and list no models', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps)
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await openBotDetail(page, discovery, bot)

      const rejected = [
        'https://api.exemplo.com/v1?trace=1',
        'https://api.exemplo.com/v1/../v2',
        'https://api.exemplo.com/%2E%2E/v1',
        'ftp://api.exemplo.com/v1',
      ]
      for (const [i, bad] of rejected.entries()) {
        await detailUrlInput(page).fill(bad)
        await validateButton(page).click()
        // Capture first (no race with a still-visible earlier toast), then toast.
        await expect.poll(() => discovery).toHaveLength(i + 1)
        await expect(tokenRejected(page)).toBeVisible()
        await expectNoDiscoveredModels(page)
      }
      expect(discovery).toEqual(
        rejected.map((base_url) => ({ provider: 'custom', base_url, bot_id: 'bot-1' })),
      )
    })

    test('invalid URLs block saving instead of being dropped', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps)
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await openBotDetail(page, discovery, bot)

      // Positive control: the pending change alone enables saving.
      await page.locator('input[type="number"]').first().fill('2048')
      await expect(saveChangesButton(page)).toBeEnabled()

      for (const bad of ['ftp://api.exemplo.com/v1', 'https://api.exemplo.com/v1?trace=1', '']) {
        await detailUrlInput(page).fill(bad)
        await expect(saveChangesButton(page)).toBeDisabled()
      }

      await detailUrlInput(page).fill('https://api.exemplo.com/v1')
      await expect(saveChangesButton(page)).toBeEnabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)
    })

    test('converts an openai bot to custom', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBot, caps)
      await mockProviders(page, discovery)
      await openBotDetail(page, discovery, openaiBot)

      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      await expect(detailUrlInput(page)).toBeVisible()
      await settleAutoLoad(discovery, { provider: 'custom', base_url: '', bot_id: 'bot-1' })

      await detailUrlInput(page).fill('https://api.exemplo.com/v1/')
      await detailTokenInput(page).fill('nk-token-3')
      await validateButton(page).click()
      await selectDiscoveredModel(page)
      await expect.poll(() => discovery).toEqual([
        { provider: 'custom', base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-3' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(caps.botPuts).toEqual([
        {
          provider: 'custom',
          model: 'modelo-2',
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
      await mockProviders(page, discovery, initial.config.custom_base_url)
      await openBotDetail(page, discovery, initial)

      // Bot/credential change (first PUT) plus a pending general config change.
      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-4')
      await validateButton(page).click()
      await selectDiscoveredModel(page)
      await page.locator('input[type="number"]').first().fill('2048')

      await saveChangesButton(page).click()
      await expect(
        page.getByText('Model settings saved. Retry saving the remaining settings.'),
      ).toBeVisible()
      await expect(saveChangesButton(page)).toBeEnabled()
      await expect.poll(() => caps.botPuts).toEqual([
        { model: 'modelo-2', custom_base_url: 'https://novo.exemplo.com/v2', custom_api_key: 'nk-token-4' },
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
    // backend produces and the frontend must send on save. [Validate] sends
    // the typed input verbatim.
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
        const bot = customBot('https://salvo.exemplo.com/v1')
        await mockBotDetail(page, bot, caps)
        await mockProviders(page, discovery, bot.config.custom_base_url)
        await openBotDetail(page, discovery, bot)

        await detailUrlInput(page).fill(input)
        await detailTokenInput(page).fill('nk-token-1')
        await validateButton(page).click()
        await selectDiscoveredModel(page)
        await expect.poll(() => discovery).toEqual([
          { provider: 'custom', base_url: input, api_key: 'nk-token-1' },
        ])

        await saveChangesButton(page).click()
        await expect(saveChangesButton(page)).toBeDisabled()
        await expect(caps.botPuts).toEqual([
          { model: 'modelo-2', custom_base_url: expected, custom_api_key: 'nk-token-1' },
        ])
        // The custom fields must never leak into the config payload.
        expect(caps.configPuts).toHaveLength(0)
      })
    }
  })
})
