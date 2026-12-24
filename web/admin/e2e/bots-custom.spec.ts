import { test, expect, type Page, type Route, type Locator } from '@playwright/test'
import type { Bot } from '../src/types'
import { setupAuth } from './helpers'

// "Modelo custom por bot": the admin lets a bot point at an operator-owned
// OpenAI-compatible endpoint and pick the API style (Chat Completions |
// Responses) that routes inference and the [Validar] probe. The detail page
// normalizes the URL with a ~130-line JS mirror of the backend's
// egress.NormalizeBaseURL (internal/egress/policy.go) and compares normalized
// forms to decide "destination changed" — a divergence would send a 400 or
// silently reuse a credential for a new destination.
//
// Expected URL values below are the real egress.NormalizeBaseURL outputs,
// captured with `go test` against internal/egress when this spec was written.
// Wire contracts differ by design:
// - [Validate] (both pages): sends the trimmed input verbatim; the backend
//   normalizes it and answers 400 when it is invalid; a custom validation
//   always carries api_style, so style-less requests are never explicit
//   probes;
// - opening a custom bot lists models with discovery-only /ai/custom-models
//   (GET /models upstream): no inference probe runs on open;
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

const customBot = (customBaseUrl: string, apiStyle?: 'chat_completions' | 'responses'): Bot => ({
  id: 'bot-1',
  tenant_id: 'tenant-1',
  name: 'Bot Custom',
  type: 'customer_service',
  provider: 'custom',
  model: 'modelo-1',
  status: 'active',
  channels: [],
  config: {
    ...baseConfig,
    custom_base_url: customBaseUrl,
    custom_api_key: '__redacted__',
    ...(apiStyle ? { custom_api_style: apiStyle } : {}),
  },
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-15T00:00:00Z',
})

const openaiBot: Bot = {
  ...customBot(''),
  provider: 'openai',
  model: 'gpt-4',
  config: { ...baseConfig },
}

const openaiBotWithDormantResponses: Bot = {
  ...openaiBot,
  config: { ...baseConfig, custom_api_style: 'responses' },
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
// token (bot_id) is only accepted for that same destination — a different one
// needs a typed api_key or tokenless.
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
      const storedTokenAtOtherDestination =
        body.bot_id !== undefined &&
        withoutTrailingSlash(baseUrl) !== withoutTrailingSlash(storedUrl) &&
        !body.api_key &&
        body.tokenless !== true
      if (backendWouldReject(baseUrl) || storedTokenAtOtherDestination) {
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
// Custom auto-load is discovery-only (POST /ai/custom-models, GET /models
// upstream — never the inference probe): captures land in `autoModels` and the
// response lists `models` (default: none).
async function mockBotDetail(
  page: Page,
  bot: Bot,
  caps: DetailCaptures,
  autoModels: Body[] = [],
  models: string[] = [],
) {
  // List first: Playwright matches the most recently registered route first,
  // so the specific routes below take precedence.
  await page.route('**/api/v1/bots**', (route) =>
    fulfillJson(route, { success: true, data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 } }),
  )
  await page.route('**/api/v1/ai/custom-models', (route) => {
    autoModels.push(JSON.parse(route.request().postData() ?? '{}') as Body)
    return fulfillJson(route, { success: true, data: { models: models.map((id) => ({ id })) } })
  })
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

// Opens the bot detail and waits for its auto-load: a custom bot discovers
// models through /ai/custom-models; any other provider auto-validates. Waits
// for that request and drops it, so the assertions only see what [Validate]
// sends.
async function openBotDetail(page: Page, bot: Bot, validate: Body[], autoModels: Body[]) {
  await page.goto('/bots/bot-1')
  // Rendered only once the bot is loaded (loading state shows skeletons).
  await expect(page.getByRole('button', { name: 'Save Changes' })).toBeVisible({ timeout: 15000 })
  if (bot.provider === 'custom') {
    await expect
      .poll(() => autoModels.at(-1))
      .toEqual({ bot_id: 'bot-1', base_url: (bot.config.custom_base_url ?? '').trim() })
    autoModels.length = 0
  } else {
    await settleAutoLoad(validate, { provider: bot.provider, bot_id: 'bot-1' })
  }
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

    // The modal has two comboboxes (Bot type and AI provider); the provider
    // trigger is identified by the label it currently shows. The match is
    // anchored so "Custom" does not also hit "Customer Service" (Bot type).
    // Switching provider lists models on its own; the auto-load request is
    // settled so the assertions only see what [Validate] sends.
    async function pickProvider(
      page: Page,
      dialog: Locator,
      current: string,
      target: string,
      discovery: Body[],
    ) {
      await dialog.getByRole('combobox').filter({ hasText: new RegExp(`^${current}$`) }).click()
      await page.getByRole('option', { name: target, exact: true }).click()
      const targetProvider = PROVIDERS.find((p) => p.label === target)?.name
      await settleAutoLoad(discovery, { provider: targetProvider })
    }

    const apiStyleGroup = (dialog: Locator) => dialog.getByRole('radiogroup', { name: 'API style' })

    test('shows the API style only for custom, defaults to Chat Completions and navigates by keyboard', async ({ page }) => {
      const discovery: Body[] = []
      await mockProviders(page, discovery)
      const dialog = await openCreateDialog(page)
      await expect(apiStyleGroup(dialog)).toHaveCount(0)

      await pickProvider(page, dialog, 'OpenAI', 'Custom', discovery)
      await expect(apiStyleGroup(dialog)).toBeVisible()
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'false')

      // Click changes the selection (visible label of the Radix radio item).
      await dialog.getByText('Responses', { exact: true }).click()
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')

      await pickProvider(page, dialog, 'Custom', 'OpenAI', discovery)
      await expect(apiStyleGroup(dialog)).toHaveCount(0)

      // Switching back to custom resets the style to Chat Completions.
      await pickProvider(page, dialog, 'OpenAI', 'Custom', discovery)
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')

      // Radix RadioGroup: Tab from the provider trigger focuses the checked
      // radio (visible focus ring on the label) and ArrowRight selects Responses.
      await dialog.getByRole('combobox').filter({ hasText: /^Custom$/ }).focus()
      await page.keyboard.press('Tab')
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toBeFocused()
      const chatLabel = dialog.locator('label').filter({ hasText: 'Chat Completions' })
      await expect(chatLabel).toHaveClass(/focus-within:ring-2/)
      await page.keyboard.press('ArrowRight')
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'false')
    })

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
      await pickProvider(page, dialog, 'OpenAI', 'Custom', discovery)
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1/')
      await dialog.getByLabel('Provider token').fill('nk-token-4')
      await validateButton(dialog).click()

      // The create dialog sends the trimmed input verbatim; the backend
      // normalizes it before storing (…/v1/ → …/v1, verified in Go). The new
      // bot validates and saves with the Chat Completions style (default).
      await expect.poll(() => discovery).toEqual([
        {
          provider: 'custom',
          base_url: 'https://api.exemplo.com/v1/',
          api_key: 'nk-token-4',
          api_style: 'chat_completions',
        },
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
          custom_api_style: 'chat_completions',
        },
      ])
      await expect(page.getByRole('dialog')).toHaveCount(0)
    })

    test('changing the API style clears models and validates the chosen style', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await page.route('**/api/v1/bots', async (route) => {
        if (route.request().method() === 'POST') {
          created.push(JSON.parse(route.request().postData() ?? '{}'))
          await fulfillJson(route, { success: true, data: customBot('https://api.exemplo.com/v1', 'responses') }, 201)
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
      await pickProvider(page, dialog, 'OpenAI', 'Custom', discovery)
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await dialog.getByLabel('Provider token').fill('nk-token-5')
      await validateButton(dialog).click()
      await selectDiscoveredModel(page, dialog)

      await dialog.getByText('Responses', { exact: true }).click()
      // Changing the style clears both the listed models and the selection.
      await expect(modelTrigger(dialog)).toHaveText('Select a model')
      await modelTrigger(dialog).click()
      await expect(page.getByText('No models found')).toBeVisible()
      await page.keyboard.press('Escape')

      await validateButton(dialog).click()
      await expect.poll(() => discovery).toHaveLength(2)
      expect(discovery[1]).toEqual({
        provider: 'custom',
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-5',
        api_style: 'responses',
      })
      await selectDiscoveredModel(page, dialog)
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect(created).toHaveLength(1)
      expect(created[0]).toMatchObject({
        provider: 'custom',
        model: 'modelo-2',
        custom_api_style: 'responses',
      })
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
      await pickProvider(page, dialog, 'OpenAI', 'Custom', discovery)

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
      expect(discovery).toEqual(rejected.map((base_url) => ({ provider: 'custom', base_url, api_style: 'chat_completions' })))

      // No discovered model: submit is blocked and nothing is created.
      await expect(dialog.getByRole('button', { name: 'Create Bot' })).toBeDisabled()
      expect(created).toHaveLength(0)
    })
  })

  test.describe('edit detail', () => {
    const maxTokensCases: { name: string; maxTokens?: number; expected: string }[] = [
      { name: 'zero', maxTokens: 0, expected: '64000' },
      { name: 'absent', expected: '64000' },
      { name: 'positive', maxTokens: 512, expected: '512' },
    ]
    for (const tc of maxTokensCases) {
      test(`displays ${tc.expected} for ${tc.name} max_tokens`, async ({ page }) => {
        const caps: DetailCaptures = { botPuts: [], configPuts: [] }
        const discovery: Body[] = []
        const autoModels: Body[] = []
        const bot = customBot('https://api.exemplo.com/v1')
        if (tc.maxTokens === undefined) {
          delete (bot.config as Partial<Bot['config']>).max_tokens
        } else {
          bot.config.max_tokens = tc.maxTokens
        }
        await mockBotDetail(page, bot, caps, autoModels)
        await openBotDetail(page, bot, discovery, autoModels)

        await expect(page.locator('input[type="number"]').first()).toHaveValue(tc.expected)
      })
    }

    test('clearing and typing a new max_tokens keeps editing and saves the override', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps, autoModels)
      await openBotDetail(page, bot, discovery, autoModels)

      const maxTokens = page.locator('input[type="number"]').first()
      await expect(maxTokens).toHaveValue('1024')
      await maxTokens.fill('')
      await expect(maxTokens).toHaveValue('')
      await maxTokens.pressSequentially('512')
      await expect(maxTokens).toHaveValue('512')
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.configPuts).toEqual([{ max_tokens: 512 }])
    })

    test('legacy custom bot loads Chat Completions and saves the chosen style in PUT /bots/:id', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps, autoModels)
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await openBotDetail(page, bot, discovery, autoModels)

      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'false')
      await expect(
        page.getByText('Bot saved without an API style: keeps Chat Completions (compatibility).'),
      ).toBeVisible()

      await page.getByText('Responses', { exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()

      await validateButton(page).click()
      await expect.poll(() => discovery).toEqual([
        { provider: 'custom', base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' },
      ])
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{
        custom_api_style: 'responses',
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: '',
        custom_api_key_revision: 0,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('changed API style stays unsavable after a 502 probe and unlocks after a successful one', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps, autoModels)
      // Registry first; the style-aware route below shadows the default
      // validate handler (last registered route wins).
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        if (!('api_style' in body)) {
          await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
          return
        }
        discovery.push({ provider: 'custom', ...body })
        await fulfillJson(
          route,
          { success: false, error: { code: '502', message: 'custom endpoint returned an unexpected response' } },
          502,
        )
      })
      await openBotDetail(page, bot, discovery, autoModels)

      await page.getByText('Responses', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()

      await validateButton(page).click()
      await expect(tokenRejected(page)).toBeVisible()
      await expect.poll(() => discovery).toHaveLength(1)
      expect(discovery[0]).toEqual({ provider: 'custom', base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' })
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)
    })

    test('saved Responses bot loads Responses without the legacy note', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1', 'responses')
      await mockBotDetail(page, bot, caps, autoModels)
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await openBotDetail(page, bot, discovery, autoModels)

      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'false')
      await expect(page.getByText(/Bot saved without an API style/)).toHaveCount(0)
    })

    test('opening a custom bot discovers models without running the inference probe', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const autoModels: Body[] = []
      const probes: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps, autoModels, ['modelo-1', 'modelo-2'])
      // Registry first; the probe-capturing route below shadows the default
      // validate handler (last registered route wins).
      await mockProviders(page, probes, bot.config.custom_base_url)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        probes.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(
          route,
          { success: false, error: { code: '502', message: 'custom endpoint returned an unexpected response' } },
          502,
        )
      })
      await page.goto('/bots/bot-1')
      await expect(page.getByRole('button', { name: 'Save Changes' })).toBeVisible({ timeout: 15000 })

      await expect.poll(() => autoModels).toEqual([{ bot_id: 'bot-1', base_url: 'https://api.exemplo.com/v1' }])
      expect(probes).toHaveLength(0)
      // Discovery still populates the model list even if a probe would fail.
      await modelTrigger(page).click()
      await expect(page.getByRole('option')).toHaveText(['modelo-1', 'modelo-2'])
      await page.keyboard.press('Escape')
    })

    test('redaction marker is not a probe credential and cannot unlock save for a new destination', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const savedBaseUrl = 'https://api.exemplo.com/v1'
      const bot = customBot(savedBaseUrl)
      await mockBotDetail(page, bot, caps, autoModels)
      await mockProviders(page, discovery, savedBaseUrl)
      await openBotDetail(page, bot, discovery, autoModels)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('__redacted__')
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect(tokenRejected(page)).toBeVisible()
      await expect.poll(() => discovery).toHaveLength(1)
      // Treated like the backend PUT: keep the stored token, so no literal
      // marker is sent and the stored token cannot validate the new host (400).
      expect(discovery[0]).toEqual({
        provider: 'custom',
        base_url: 'https://novo.exemplo.com/v2',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toHaveLength(0)

      // Back on the stored destination the marker validates the stored token
      // and the save echoes the revision instead of sending the marker.
      await detailUrlInput(page).fill(savedBaseUrl)
      await validateButton(page).click()
      await expect.poll(() => discovery).toHaveLength(2)
      expect(discovery[1]).toEqual({
        provider: 'custom',
        base_url: savedBaseUrl,
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([{
        original_custom_base_url: savedBaseUrl,
        original_custom_api_style: '',
        custom_api_key_revision: 0,
      }])
      expect(caps.botPuts[0]).not.toHaveProperty('custom_api_key')
      expect(caps.configPuts).toHaveLength(0)
    })

    test('save carries the probed endpoint snapshots and a concurrent change returns 409', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, initial, caps, autoModels)
      await mockProviders(page, discovery, initial.config.custom_base_url)
      let concurrentChanged = false
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() !== 'PUT') {
          await route.fallback()
          return
        }
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        caps.botPuts.push(body)
        const storedUrl = concurrentChanged ? 'https://outro.exemplo.com/v1' : (initial.config.custom_base_url ?? '')
        const storedStyle = concurrentChanged ? 'chat_completions' : (initial.config.custom_api_style ?? '')
        if (body.original_custom_base_url !== storedUrl || body.original_custom_api_style !== storedStyle) {
          await fulfillJson(route, {
            success: false,
            error: { code: '409', message: 'bot or custom endpoint changed; reload before saving' },
          }, 409)
          return
        }
        await fulfillJson(route, { success: true, data: initial })
      })
      await openBotDetail(page, initial, discovery, autoModels)

      await page.getByText('Responses', { exact: true }).click()
      await detailTokenInput(page).fill('nk-token-9')
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery).toEqual([
        {
          provider: 'custom',
          base_url: 'https://api.exemplo.com/v1',
          api_key: 'nk-token-9',
          bot_id: 'bot-1',
          api_style: 'responses',
        },
      ])
      await expect(saveChangesButton(page)).toBeEnabled()

      concurrentChanged = true
      await saveChangesButton(page).click()
      await expect(page.getByText('bot or custom endpoint changed; reload before saving').first()).toBeVisible()
      expect(caps.botPuts).toEqual([{
        custom_api_style: 'responses',
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: '',
        custom_api_key: 'nk-token-9',
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('a refetch between validation and Save keeps the probed snapshot baseline', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1')
      const concurrent = customBot('https://outro.exemplo.com/v1')
      concurrent.config.custom_api_key_revision = 1
      let refetched = false
      let reads = 0
      await mockBotDetail(page, initial, caps, autoModels)
      await mockProviders(page, discovery, initial.config.custom_base_url)
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() === 'GET') {
          reads += 1
          await fulfillJson(route, { success: true, data: refetched ? concurrent : initial })
          return
        }
        if (route.request().method() !== 'PUT') {
          await route.fallback()
          return
        }
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        caps.botPuts.push(body)
        const storedUrl = refetched ? concurrent.config.custom_base_url : initial.config.custom_base_url
        if (body.original_custom_base_url !== storedUrl) {
          await fulfillJson(route, {
            success: false,
            error: { code: '409', message: 'bot or custom endpoint changed; reload before saving' },
          }, 409)
          return
        }
        await fulfillJson(route, { success: true, data: initial })
      })
      await page.clock.install()
      await openBotDetail(page, initial, discovery, autoModels)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-9')
      await validateButton(page).click()
      await expect.poll(() => discovery).toHaveLength(1)
      await expect(saveChangesButton(page)).toBeEnabled()

      // Another session's URL arrives through a focus refetch while the
      // explicitly edited URL keeps the probe key valid.
      refetched = true
      await page.clock.fastForward('01:30')
      await page.evaluate(() => {
        window.dispatchEvent(new Event('visibilitychange'))
      })
      await expect.poll(() => reads, { timeout: 5000 }).toBeGreaterThan(1)
      await expect(detailUrlInput(page)).toHaveValue('https://novo.exemplo.com/v2')
      await expect(saveChangesButton(page)).toBeEnabled()

      await saveChangesButton(page).click()
      await expect(page.getByText('bot or custom endpoint changed; reload before saving').first()).toBeVisible()
      expect(caps.botPuts).toEqual([{
        custom_base_url: 'https://novo.exemplo.com/v2',
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: '',
        custom_api_key: 'nk-token-9',
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('a refetch switching the stored style after a preserve-token probe still 409s with the unchanged revision', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1', 'chat_completions')
      initial.config.custom_api_key_revision = 1
      const concurrent = customBot('https://api.exemplo.com/v1', 'responses')
      concurrent.name = 'Bot Custom Atualizado'
      concurrent.config.custom_api_key_revision = 1
      let refetched = false
      let reads = 0
      await mockBotDetail(page, initial, caps, autoModels)
      await mockProviders(page, discovery, initial.config.custom_base_url)
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() === 'GET') {
          reads += 1
          await fulfillJson(route, { success: true, data: refetched ? concurrent : initial })
          return
        }
        if (route.request().method() !== 'PUT') {
          await route.fallback()
          return
        }
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        caps.botPuts.push(body)
        // Backend guard arms only on echoed snapshots; the credential revision
        // is unchanged (1 on both rows), so only the endpoint snapshots 409.
        const storedUrl = refetched ? concurrent.config.custom_base_url : initial.config.custom_base_url
        const storedStyle = refetched ? concurrent.config.custom_api_style : initial.config.custom_api_style
        if (
          (body.original_custom_base_url !== undefined && body.original_custom_base_url !== storedUrl) ||
          (body.original_custom_api_style !== undefined && body.original_custom_api_style !== storedStyle)
        ) {
          await fulfillJson(route, {
            success: false,
            error: { code: '409', message: 'bot or custom endpoint changed; reload before saving' },
          }, 409)
          return
        }
        await fulfillJson(route, { success: true, data: refetched ? concurrent : initial })
      })
      await page.clock.install()
      await openBotDetail(page, initial, discovery, autoModels)

      // Explicit Chat Completions draft restored to the saved style, probed
      // with the stored credential (preserve-token path, no endpoint edit).
      await page.getByText('Responses', { exact: true }).click()
      await page.getByText('Chat Completions', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery).toEqual([
        { provider: 'custom', base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])
      await expect(saveChangesButton(page)).toBeEnabled()

      // Another session switches the bot to Responses without touching the
      // credential; a focus refetch brings that row in.
      refetched = true
      await page.clock.fastForward('01:30')
      await page.evaluate(() => {
        window.dispatchEvent(new Event('visibilitychange'))
      })
      await expect.poll(() => reads, { timeout: 5000 }).toBeGreaterThan(1)
      await expect(page.getByRole('heading', { level: 1, name: 'Bot Custom Atualizado' })).toBeVisible()
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeEnabled()

      await saveChangesButton(page).click()
      await expect(page.getByText('bot or custom endpoint changed; reload before saving').first()).toBeVisible()
      expect(caps.botPuts).toEqual([{
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: 'chat_completions',
        custom_api_key_revision: 1,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('a refetch preserves the typed custom token only for an equivalent destination', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      const newUrl = 'https://novo.exemplo.com/v1'
      await mockBotDetail(page, bot, caps, autoModels)
      await mockProviders(page, discovery, newUrl)
      await page.clock.install()
      await openBotDetail(page, bot, discovery, autoModels)
      await detailTokenInput(page).fill('nk-token-9')

      // Change only the row returned by the mock, leaving the URL input untouched.
      const refetchUrl = async (url: string) => {
        bot.config.custom_base_url = url
        await page.clock.fastForward('01:30')
        await page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')))
        await expect(detailUrlInput(page)).toHaveValue(url)
      }
      await refetchUrl('https://api.exemplo.com/v1/')
      await expect(detailTokenInput(page)).toHaveValue('nk-token-9')
      await refetchUrl(newUrl)
      await expect(detailTokenInput(page)).toHaveValue('')

      await validateButton(page).click()
      await expect.poll(() => discovery).toEqual([
        { provider: 'custom', base_url: newUrl, bot_id: 'bot-1', api_style: 'chat_completions' },
      ])
      await expect(tokenAccepted(page)).toBeVisible()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([{
        original_custom_base_url: newUrl,
        original_custom_api_style: '',
        custom_api_key_revision: 0,
      }])
      expect(caps.configPuts).toHaveLength(0)
      expect(autoModels).toHaveLength(0)
    })

    test('a refetch switching the provider discards the token typed for custom', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1')
      const concurrent: Bot = { ...openaiBot }
      let refetched = false
      let reads = 0
      await mockBotDetail(page, initial, caps, autoModels)
      await mockProviders(page, discovery, initial.config.custom_base_url)
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() === 'GET') {
          reads += 1
          await fulfillJson(route, { success: true, data: refetched ? concurrent : initial })
          return
        }
        if (route.request().method() !== 'PUT') {
          await route.fallback()
          return
        }
        caps.botPuts.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, { success: true, data: concurrent })
      })
      await page.clock.install()
      await openBotDetail(page, initial, discovery, autoModels)

      await detailTokenInput(page).fill('nk-token-9')
      await expect(saveChangesButton(page)).toBeDisabled()

      // Another session converts the bot to OpenAI; a focus refetch brings
      // that row in. The token typed while the page showed custom must not
      // become an OpenAI credential on [Validar] or Save.
      refetched = true
      await page.clock.fastForward('01:30')
      await page.evaluate(() => {
        window.dispatchEvent(new Event('visibilitychange'))
      })
      await expect.poll(() => reads, { timeout: 5000 }).toBeGreaterThan(1)
      await expect.poll(() => discovery).toEqual([{ provider: 'openai', bot_id: 'bot-1' }])
      discovery.length = 0
      await expect(detailTokenInput(page)).toHaveValue('')
      await expect(saveChangesButton(page)).toBeEnabled()

      await validateButton(page).click()
      await expect.poll(() => discovery).toEqual([{ provider: 'openai', bot_id: 'bot-1' }])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)
    })

    test('reconverts an existing custom bot after switching provider away and back, requiring validation', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1', 'responses')
      await mockBotDetail(page, bot, caps, autoModels)
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await openBotDetail(page, bot, discovery, autoModels)

      await page.getByRole('combobox').filter({ hasText: 'Custom' }).click()
      await page.getByRole('option', { name: 'OpenAI', exact: true }).click()
      // The switch to OpenAI auto-loads its models; returning to custom must
      // not fire any automatic request (discovery-only open already happened).
      await expect.poll(() => discovery).toEqual([{ provider: 'openai', bot_id: 'bot-1' }])
      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      expect(autoModels).toHaveLength(0)

      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()

      await validateButton(page).click()
      await expect.poll(() => discovery).toEqual([
        { provider: 'openai', bot_id: 'bot-1' },
        { provider: 'custom', base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' },
      ])
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: 'responses',
        custom_api_key_revision: 0,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('reconverts an existing custom bot restoring the saved style after a divergent draft', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1', 'responses')
      await mockBotDetail(page, bot, caps, autoModels)
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await openBotDetail(page, bot, discovery, autoModels)

      // Unsaved draft style diverges from the saved Responses style.
      await page.getByText('Chat Completions', { exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')

      await page.getByRole('combobox').filter({ hasText: 'Custom' }).click()
      await page.getByRole('option', { name: 'OpenAI', exact: true }).click()
      await expect.poll(() => discovery).toEqual([{ provider: 'openai', bot_id: 'bot-1' }])
      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      expect(autoModels).toHaveLength(0)

      // Returning to custom restores the saved style, not the abandoned draft.
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'false')
      await expect(saveChangesButton(page)).toBeDisabled()

      await validateButton(page).click()
      await expect.poll(() => discovery).toEqual([
        { provider: 'openai', bot_id: 'bot-1' },
        { provider: 'custom', base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' },
      ])
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('unchanged destination keeps the stored token', async ({ page }) => {
      // Stored form carries a trailing slash; the edit appends another one.
      // Both normalize to the saved destination, so discovery must reuse the
      // stored credential (bot_id) and save must not resend URL or token — the
      // backend keeps them.
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1/')
      await mockBotDetail(page, bot, caps, autoModels)
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await openBotDetail(page, bot, discovery, autoModels)

      await detailUrlInput(page).fill('https://api.exemplo.com/v1//')
      await validateButton(page).click()
      await selectDiscoveredModel(page)
      await expect.poll(() => discovery).toEqual([
        { provider: 'custom', base_url: 'https://api.exemplo.com/v1//', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])

      await saveChangesButton(page).click()
      // Save completes (button re-disabled); the bot PUT carries no URL/token.
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toEqual([{
        model: 'modelo-2',
        original_custom_base_url: 'https://api.exemplo.com/v1/',
        original_custom_api_style: '',
        custom_api_key_revision: 0,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('changed destination requires re-auth and sends the normalized URL', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps, autoModels)
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await openBotDetail(page, bot, discovery, autoModels)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      // New destination with no typed credential: the backend refuses to use
      // the stored token there and nothing is listed.
      await validateButton(page).click()
      await expect(tokenRejected(page)).toBeVisible()
      await expectNoDiscoveredModels(page)

      await detailTokenInput(page).fill('nk-token-2')
      await validateButton(page).click()
      await selectDiscoveredModel(page)
      // With a typed token the request no longer leans on the stored one.
      await expect.poll(() => discovery).toEqual([
        { provider: 'custom', base_url: 'https://novo.exemplo.com/v2', bot_id: 'bot-1', api_style: 'chat_completions' },
        {
          provider: 'custom',
          base_url: 'https://novo.exemplo.com/v2',
          bot_id: 'bot-1',
          api_style: 'chat_completions',
          api_key: 'nk-token-2',
        },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(caps.botPuts).toEqual([
        {
          model: 'modelo-2',
          custom_base_url: 'https://novo.exemplo.com/v2',
          original_custom_base_url: 'https://api.exemplo.com/v1',
          original_custom_api_style: '',
          custom_api_key: 'nk-token-2',
        },
      ])
    })

    test('invalid URLs are rejected and list no models', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps, autoModels)
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await openBotDetail(page, bot, discovery, autoModels)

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
        rejected.map((base_url) => ({
          provider: 'custom',
          base_url,
          bot_id: 'bot-1',
          api_style: 'chat_completions',
        })),
      )
    })

    test('invalid URLs block saving instead of being dropped', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps, autoModels)
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await openBotDetail(page, bot, discovery, autoModels)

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
      const autoModels: Body[] = []
      await mockBotDetail(page, openaiBot, caps, autoModels)
      await mockProviders(page, discovery)
      await openBotDetail(page, openaiBot, discovery, autoModels)

      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      // Converting to custom fires no automatic request: the user must click
      // [Validar] explicitly for the displayed style.
      expect(autoModels).toHaveLength(0)
      expect(discovery).toHaveLength(0)
      await expect(detailUrlInput(page)).toBeVisible()
      await expect(page.getByRole('radiogroup', { name: 'API style' })).toBeVisible()
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()

      await detailUrlInput(page).fill('https://api.exemplo.com/v1/')
      await detailTokenInput(page).fill('nk-token-3')
      await validateButton(page).click()
      await selectDiscoveredModel(page)
      await expect.poll(() => discovery).toEqual([
        {
          provider: 'custom',
          base_url: 'https://api.exemplo.com/v1/',
          api_key: 'nk-token-3',
          bot_id: 'bot-1',
          api_style: 'chat_completions',
        },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(caps.botPuts).toEqual([
        {
          provider: 'custom',
          model: 'modelo-2',
          custom_base_url: 'https://api.exemplo.com/v1',
          custom_api_style: 'chat_completions',
          original_custom_base_url: '',
          original_custom_api_style: '',
          custom_api_key: 'nk-token-3',
        },
      ])
    })

    test('converts an openai bot with dormant responses style requiring explicit validation', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      await mockBotDetail(page, openaiBotWithDormantResponses, caps, autoModels)
      await mockProviders(page, discovery)
      await openBotDetail(page, openaiBotWithDormantResponses, discovery, autoModels)

      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()

      await detailUrlInput(page).fill('https://api.exemplo.com/v1')
      await detailTokenInput(page).fill('nk-token-6')
      await validateButton(page).click()
      await selectDiscoveredModel(page)
      await expect.poll(() => discovery).toEqual([
        {
          provider: 'custom',
          base_url: 'https://api.exemplo.com/v1',
          api_key: 'nk-token-6',
          bot_id: 'bot-1',
          api_style: 'responses',
        },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(caps.botPuts).toEqual([
        {
          provider: 'custom',
          model: 'modelo-2',
          custom_base_url: 'https://api.exemplo.com/v1',
          custom_api_style: 'responses',
          original_custom_base_url: '',
          original_custom_api_style: 'responses',
          custom_api_key: 'nk-token-6',
        },
      ])
    })

    test('empty model list still unlocks save after a successful validation', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps, autoModels)
      // Registry first; the empty-list route below shadows the default
      // validate handler (last registered route wins).
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        discovery.push({ provider: 'custom', ...body })
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page, bot, discovery, autoModels)

      await page.getByText('Responses', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery).toEqual([
        { provider: 'custom', base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' },
      ])
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{
        custom_api_style: 'responses',
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: '',
        custom_api_key_revision: 0,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('editing URL before the first successful validation blocks save after 400 and editing inputs re-blocks save', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const savedBaseUrl = 'https://api.exemplo.com/v1'
      const bot = customBot(savedBaseUrl)
      await mockBotDetail(page, bot, caps, autoModels)
      await mockProviders(page, discovery, savedBaseUrl)
      await openBotDetail(page, bot, discovery, autoModels)

      // Change only the URL: neither the saved legacy style nor the provider
      // changes, and no successful validation precedes this edit.
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      expect(discovery).toHaveLength(0)
      await detailUrlInput(page).fill('https://api.exemplo.com/v2')
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      const rejection = page.waitForResponse((response) =>
        response.url().endsWith('/ai/providers/custom/validate') && response.status() === 400,
      )
      await validateButton(page).click()
      await rejection
      expect(discovery).toHaveLength(1)
      expect(discovery[0]).toEqual({
        provider: 'custom',
        base_url: 'https://api.exemplo.com/v2',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      await expect(tokenRejected(page)).toBeVisible()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)

      await detailTokenInput(page).fill('nk-token-7')
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery).toHaveLength(2)
      expect(discovery[1]).toEqual({
        provider: 'custom',
        base_url: 'https://api.exemplo.com/v2',
        api_key: 'nk-token-7',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      await expect(saveChangesButton(page)).toBeEnabled()

      // Editing the token also invalidates the successful validation.
      await detailTokenInput(page).fill('nk-token-8')
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery).toHaveLength(3)
      expect(discovery[2]).toEqual({ ...discovery[1], api_key: 'nk-token-8' })
      await expect(saveChangesButton(page)).toBeEnabled()

      await detailUrlInput(page).fill('https://api.exemplo.com/v3')
      await expect(saveChangesButton(page)).toBeDisabled()
    })

    test('editing token after a successful validation re-blocks save without a style change', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1', 'responses')
      await mockBotDetail(page, bot, caps, autoModels)
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await openBotDetail(page, bot, discovery, autoModels)

      // Save starts disabled (no changes); an unrelated config edit (max
      // tokens) enables it without touching style or provider.
      await expect(saveChangesButton(page)).toBeDisabled()
      await page.locator('input[type="number"]').first().fill('2048')
      await expect(saveChangesButton(page)).toBeEnabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()

      // Validate the existing custom bot without changing style or provider,
      // and wait for the first probe to succeed before editing the token.
      await validateButton(page).click()
      await expect.poll(() => discovery).toEqual([
        { provider: 'custom', base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' },
      ])
      await expect(tokenAccepted(page)).toBeVisible()
      await expect(saveChangesButton(page)).toBeEnabled()

      // Editing the token invalidates that probe even though the saved-model
      // fallback still provides a valid model and Test Bot uses the persisted bot.
      await detailTokenInput(page).fill('nk-token-9')
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      await validateButton(page).click()
      await expect.poll(() => discovery).toEqual([
        { provider: 'custom', base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' },
        {
          provider: 'custom',
          base_url: 'https://api.exemplo.com/v1',
          api_key: 'nk-token-9',
          bot_id: 'bot-1',
          api_style: 'responses',
        },
      ])
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('stale credential revision surfaces 409 and requires a new probe after reload', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const baseUrl = 'https://api.exemplo.com/v1'
      const bot = customBot(baseUrl, 'chat_completions')
      bot.config.custom_api_key_revision = 3
      await mockBotDetail(page, bot, caps, autoModels)
      await mockProviders(page, discovery, baseUrl)
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() !== 'PUT') {
          await route.fallback()
          return
        }
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        caps.botPuts.push(body)
        if (body.custom_api_key_revision !== bot.config.custom_api_key_revision) {
          await fulfillJson(route, {
            success: false,
            error: { code: '409', message: 'bot or custom endpoint changed; reload before saving' },
          }, 409)
          return
        }
        if (body.custom_api_style === 'responses') bot.config.custom_api_style = 'responses'
        await fulfillJson(route, { success: true, data: bot })
      })
      await openBotDetail(page, bot, discovery, autoModels)

      const probe = { provider: 'custom', base_url: baseUrl, bot_id: 'bot-1', api_style: 'responses' }
      const switchAndValidate = async (count: number) => {
        await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
        await page.getByText('Responses', { exact: true }).click()
        await expect(saveChangesButton(page)).toBeDisabled()
        expect(discovery).toHaveLength(count - 1)
        await validateButton(page).click()
        await expect.poll(() => discovery).toEqual(Array(count).fill(probe))
        await expect(saveChangesButton(page)).toBeEnabled()
      }
      await switchAndValidate(1)
      bot.config.custom_api_key_revision = 4 // Another session replaces the token after validation.
      await saveChangesButton(page).click()
      await expect(page.getByText('bot or custom endpoint changed; reload before saving').first()).toBeVisible()
      const stale = {
        custom_api_style: 'responses',
        original_custom_base_url: baseUrl,
        original_custom_api_style: 'chat_completions',
        custom_api_key_revision: 3,
      }
      expect(caps.botPuts).toEqual([stale])
      expect(caps.configPuts).toHaveLength(0)

      await page.reload()
      await switchAndValidate(2)
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([stale, { ...stale, custom_api_key_revision: 4 }])
      await expect(saveChangesButton(page)).toBeDisabled()
      await page.reload()
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      expect(caps.configPuts).toHaveLength(0)
    })

    test('empty list validation keeps bot_id with typed token', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps, autoModels)
      // Registry first; the empty-list route below shadows the default
      // validate handler (last registered route wins).
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        discovery.push({ provider: 'custom', ...body })
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page, bot, discovery, autoModels)

      await page.getByText('Responses', { exact: true }).click()
      await detailTokenInput(page).fill('nk-token-7')
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery).toEqual([
        {
          provider: 'custom',
          base_url: 'https://api.exemplo.com/v1',
          api_key: 'nk-token-7',
          bot_id: 'bot-1',
          api_style: 'responses',
        },
      ])
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('empty list validation keeps bot_id with tokenless', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps, autoModels)
      // Registry first; the empty-list route below shadows the default
      // validate handler (last registered route wins).
      await mockProviders(page, discovery, bot.config.custom_base_url)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        discovery.push({ provider: 'custom', ...body })
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page, bot, discovery, autoModels)

      await page.getByText('Responses', { exact: true }).click()
      await page.getByRole('switch').click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery).toEqual([
        {
          provider: 'custom',
          base_url: 'https://api.exemplo.com/v1',
          tokenless: true,
          bot_id: 'bot-1',
          api_style: 'responses',
        },
      ])
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('partial save sends style with URL/token in the first PUT and retry does not resend them', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const autoModels: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1')
      let saved: Bot = initial
      let configRequests = 0
      await mockBotDetail(page, initial, caps, autoModels)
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
              custom_api_key_revision:
                (saved.config.custom_api_key_revision ?? 0) + (typeof body.custom_api_key === 'string' ? 1 : 0),
              ...(typeof body.custom_api_style === 'string'
                ? { custom_api_style: body.custom_api_style as 'chat_completions' | 'responses' }
                : {}),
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
      await openBotDetail(page, initial, discovery, autoModels)

      // Bot/credential change (first PUT) plus a pending general config change.
      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-4')
      await page.getByText('Responses', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery).toEqual([
        {
          provider: 'custom',
          base_url: 'https://novo.exemplo.com/v2',
          api_key: 'nk-token-4',
          bot_id: 'bot-1',
          api_style: 'responses',
        },
      ])
      await page.locator('input[type="number"]').first().fill('2048')

      await saveChangesButton(page).click()
      await expect(
        page.getByText('Model settings saved. Retry saving the remaining settings.').first(),
      ).toBeVisible()
      await expect(saveChangesButton(page)).toBeEnabled()
      await expect.poll(() => caps.botPuts).toEqual([
        {
          custom_base_url: 'https://novo.exemplo.com/v2',
          custom_api_style: 'responses',
          original_custom_base_url: 'https://api.exemplo.com/v1',
          original_custom_api_style: '',
          custom_api_key: 'nk-token-4',
        },
      ])
      await expect.poll(() => caps.configPuts).toEqual([{ max_tokens: 2048 }])

      // Retry: only the pending config is sent; the already-applied model
      // settings (including the credential) must not be resent. The retry is
      // rebased on the first PUT: it echoes the new credential revision only.
      await saveChangesButton(page).click()
      await expect.poll(() => caps.configPuts.length).toBe(2)
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toHaveLength(2)
      expect(caps.botPuts[1]).toEqual({ custom_api_key_revision: 1 })
      expect(caps.configPuts).toEqual([{ max_tokens: 2048 }, { max_tokens: 2048 }])
      for (const payload of caps.configPuts) {
        expect(payload).not.toHaveProperty('custom_api_key')
        expect(payload).not.toHaveProperty('custom_base_url')
        expect(payload).not.toHaveProperty('custom_api_style')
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
        const autoModels: Body[] = []
        // Saved URL is a different destination: the edit is a real change and
        // requires the token, so both payloads travel together.
        const bot = customBot('https://salvo.exemplo.com/v1')
        await mockBotDetail(page, bot, caps, autoModels)
        await mockProviders(page, discovery, bot.config.custom_base_url)
        await openBotDetail(page, bot, discovery, autoModels)

        await detailUrlInput(page).fill(input)
        await detailTokenInput(page).fill('nk-token-1')
        await validateButton(page).click()
        await selectDiscoveredModel(page)
        await expect.poll(() => discovery).toEqual([
          { provider: 'custom', base_url: input, api_key: 'nk-token-1', bot_id: 'bot-1', api_style: 'chat_completions' },
        ])

        await saveChangesButton(page).click()
        await expect(saveChangesButton(page)).toBeDisabled()
        await expect(caps.botPuts).toEqual([
          {
            model: 'modelo-2',
            custom_base_url: expected,
            original_custom_base_url: 'https://salvo.exemplo.com/v1',
            original_custom_api_style: '',
            custom_api_key: 'nk-token-1',
          },
        ])
        // The custom fields must never leak into the config payload.
        expect(caps.configPuts).toHaveLength(0)
      })
    }
  })
})
