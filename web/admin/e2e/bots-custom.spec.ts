import { test, expect, type Page, type Route, type Locator } from '@playwright/test'
import type { Bot } from '../src/types'
import { setupAuth } from './helpers'

// "Modelo custom por bot": the admin lets a bot point at an operator-owned
// OpenAI-compatible endpoint. [View models] is the only discovery action:
// POST /ai/providers/:provider/validate with the typed token, the bot_id on
// edit and, for custom, base_url/api_style (+ tokenless per the token rules).
// Nothing is fetched on open or provider change; the list stays empty until
// the click. The create dialog sends the trimmed URL verbatim (the backend
// normalizes it); the detail page sends it trimmed on [View models] and the
// normalized form on save (PUT /bots/:id).

type Body = Record<string, unknown>

const MODELS = ['modelo-1', 'modelo-2']

const PROVIDERS = [
  { name: 'openai', label: 'OpenAI', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
  { name: 'anthropic', label: 'Anthropic', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
  { name: 'ollama', label: 'Ollama', credential_policy: 'optional', global_credential: true, configured: false, source: 'none', has_stored_token: false },
  { name: 'custom', label: 'Custom', credential_policy: 'optional', global_credential: false, configured: false, source: 'none', has_stored_token: false },
  { name: 'openrouter', label: 'OpenRouter', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
  { name: 'opencode-go', label: 'Opencode Go', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
  { name: 'opencode-zen', label: 'Opencode Zen', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
]

async function fulfillJson(route: Route, payload: unknown, status = 200) {
  await route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(payload) })
}

async function mockProviders(page: Page) {
  await page.route('**/api/v1/ai/providers', (route) =>
    fulfillJson(route, { success: true, data: { providers: PROVIDERS } }),
  )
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

const openaiBotWithToken: Bot = {
  ...openaiBot,
  config: { ...baseConfig, provider_api_key: '__redacted__' },
}

// Minimal mirror of the real handler's rejection rules (the handler runs
// egress.NormalizeBaseURL on base_url and answers 400 before any upstream
// call): query, fragment, userinfo and '..' segments (raw or %2E-encoded).
function backendWouldReject(raw: string): boolean {
  if (!/^https?:\/\//i.test(raw)) return true
  if (raw.includes('?') || raw.includes('#')) return true
  const authority = raw.slice(raw.indexOf('://') + 3).split(/[/?#]/)[0]
  if (authority.includes('@')) return true
  return /(^|\/)(\.\.|%2e%2e)(\/|$)/i.test(raw)
}

async function mockValidate(page: Page, captures: Body[], savedBaseUrl?: string) {
  await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
    const body = JSON.parse(route.request().postData() ?? '{}') as Body
    captures.push(body)
    if ('base_url' in body && backendWouldReject(String(body.base_url))) {
      await fulfillJson(route, { success: false, error: { code: '400', message: 'invalid base_url' } }, 400)
      return
    }
    if (savedBaseUrl && body.bot_id && body.base_url !== savedBaseUrl && !body.api_key && body.tokenless !== true) {
      await fulfillJson(route, {
        success: false,
        error: { code: '400', message: "base_url differs from the bot's configured endpoint: provide api_key or set tokenless" },
      }, 400)
      return
    }
    await fulfillJson(route, { success: true, data: { provider: 'custom', models: MODELS } })
  })
}

type DetailCaptures = { botPuts: Body[]; configPuts: Body[] }

async function mockBotDetail(page: Page, bot: Bot, caps: DetailCaptures) {
  // List first: Playwright matches the most recently registered route first,
  // so the specific routes below take precedence.
  await page.route('**/api/v1/bots**', (route) =>
    fulfillJson(route, { success: true, data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 } }),
  )
  await page.route('**/api/v1/bots/bot-1', async (route) => {
    if (route.request().method() === 'PUT') {
      caps.botPuts.push(JSON.parse(route.request().postData() ?? '{}') as Body)
    }
    await fulfillJson(route, { success: true, data: bot })
  })
  await page.route('**/api/v1/bots/bot-1/config', async (route) => {
    caps.configPuts.push(JSON.parse(route.request().postData() ?? '{}') as Body)
    await fulfillJson(route, { success: true, data: {} })
  })
  await page.route('**/api/v1/channels**', (route) => fulfillJson(route, { success: true, data: [] }))
  await page.route('**/api/v1/knowledge-bases**', (route) => fulfillJson(route, { success: true, data: [] }))
}

async function openBotDetail(page: Page) {
  await page.goto('/bots/bot-1')
  await expect(page.getByRole('button', { name: 'Save Changes' })).toBeVisible({ timeout: 15000 })
}

const detailUrlInput = (page: Page) => page.getByPlaceholder('https://api.exemplo.com/v1')
const detailTokenInput = (page: Page) => page.getByPlaceholder('type to set/update')
const viewModelsButton = (scope: Page | Locator) => scope.getByRole('button', { name: 'View models' })
const saveChangesButton = (page: Page) => page.getByRole('button', { name: 'Save Changes' })

// Small settle wait for negative assertions (no request / no toast yet).
const settle = (page: Page) => page.waitForTimeout(250)

async function selectModel(page: Page, trigger: Locator, model = 'modelo-1') {
  await trigger.click()
  await page.getByRole('option', { name: model, exact: true }).click()
}

async function mockBotsList(page: Page, onPost?: (body: Body) => void) {
  await page.route('**/api/v1/bots', async (route) => {
    if (route.request().method() === 'POST') {
      const body = JSON.parse(route.request().postData() ?? '{}') as Body
      onPost?.(body)
      await fulfillJson(route, { success: true, data: customBot('https://api.exemplo.com/v1') }, 201)
      return
    }
    await fulfillJson(route, {
      success: true,
      data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 },
    })
  })
}

test.describe('Bots — custom provider', () => {
  test.beforeEach(async ({ page }) => {
    await setupAuth(page)
    await mockProviders(page)
  })

  test.describe('create dialog', () => {
    test.beforeEach(async ({ page }) => {
      await mockBotsList(page)
    })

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
    async function pickProvider(page: Page, dialog: Locator, current: string, target: string) {
      await dialog.getByRole('combobox').filter({ hasText: new RegExp(`^${current}$`) }).click()
      await page.getByRole('option', { name: target, exact: true }).click()
    }

    const modelTrigger = (dialog: Locator) => dialog.getByRole('button', { name: 'Select a model' })
    const apiStyleGroup = (dialog: Locator) => dialog.getByRole('radiogroup', { name: 'API style' })

    test('shows the API style only for custom, defaults to Chat Completions and navigates by keyboard', async ({ page }) => {
      const dialog = await openCreateDialog(page)
      await expect(apiStyleGroup(dialog)).toHaveCount(0)

      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await expect(apiStyleGroup(dialog)).toBeVisible()
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'false')

      // Click changes the selection (visible label of the Radix radio item).
      await dialog.getByText('Responses', { exact: true }).click()
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')

      await pickProvider(page, dialog, 'Custom', 'OpenAI')
      await expect(apiStyleGroup(dialog)).toHaveCount(0)

      // Switching back to custom resets the style to Chat Completions (parent PR 6 default).
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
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

    test('uses the unified token label and places View models beside Model with no automatic request', async ({ page }) => {
      const discovery: Body[] = []
      await mockValidate(page, discovery)
      const dialog = await openCreateDialog(page)

      await expect(dialog.getByLabel('Provider token', { exact: true })).toBeVisible()
      await expect(dialog.getByText('optional', { exact: true })).toHaveCount(0)
      await expect(dialog.getByRole('button', { name: 'Validate' })).toHaveCount(0)
      await expect(dialog.getByPlaceholder('type to set/update')).toBeVisible()

      await pickProvider(page, dialog, 'OpenAI', 'Ollama')
      await expect(dialog.getByLabel('Provider token (optional)', { exact: true })).toBeVisible()
      await settle(page)
      expect(discovery).toEqual([])

      await pickProvider(page, dialog, 'Ollama', 'Anthropic')
      await expect(dialog.getByLabel('Provider token', { exact: true })).toBeVisible()

      await pickProvider(page, dialog, 'Anthropic', 'Custom')
      await expect(dialog.getByLabel('Provider token (optional)', { exact: true })).toBeVisible()
      const model = modelTrigger(dialog)
      const viewModels = viewModelsButton(dialog)
      await expect(viewModels).toBeVisible()
      const modelBox = await model.boundingBox()
      const buttonBox = await viewModels.boundingBox()
      expect(modelBox).not.toBeNull()
      expect(buttonBox).not.toBeNull()
      expect(buttonBox!.x).toBeGreaterThan(modelBox!.x)
      expect(Math.abs(buttonBox!.y - modelBox!.y)).toBeLessThan(8)
      await settle(page)
      expect(discovery).toEqual([])
      // Opening the combobox before the click lists nothing.
      await model.click()
      await expect(page.getByText('No models found')).toBeVisible()
      await page.keyboard.press('Escape')
    })

    test('View models lists models and posts the custom create payload', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await mockBotsList(page, (body) => created.push(body))
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1/')
      await dialog.getByPlaceholder('type to set/update').fill('nk-token-4')
      await settle(page)
      expect(discovery).toEqual([])

      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-4', api_style: 'chat_completions' },
      ])
      await expect(page.getByText('Token accepted by the provider')).toHaveCount(0)
      await selectModel(page, modelTrigger(dialog))
      await expect(dialog.getByRole('button', { name: 'modelo-1' })).toBeVisible()
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect.poll(() => created).toEqual([
        {
          name: 'Bot Custom Novo',
          type: 'customer_service',
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1/',
          custom_api_key: 'nk-token-4',
          custom_api_style: 'chat_completions',
        },
      ])
      await expect(page.getByRole('dialog')).toHaveCount(0)
    })

    test('creates a custom bot without a token as an endpoint without authentication', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await mockBotsList(page, (body) => created.push(body))
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Sem Auth')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ base_url: 'https://api.exemplo.com/v1', api_style: 'chat_completions' })
      expect(discovery[0]).not.toHaveProperty('api_key')
      await selectModel(page, modelTrigger(dialog))
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect.poll(() => created).toEqual([
        {
          name: 'Bot Sem Auth',
          type: 'customer_service',
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1',
          custom_api_key: '',
          custom_api_style: 'chat_completions',
        },
      ])
    })

    test('treats the redaction marker as an empty credential on create', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await mockBotsList(page, (body) => created.push(body))
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Redacted')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await dialog.getByPlaceholder('type to set/update').fill('__redacted__')
      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_style: 'chat_completions',
      })
      expect(discovery[0]).not.toHaveProperty('api_key')
      await selectModel(page, modelTrigger(dialog))
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect.poll(() => created).toHaveLength(1)
      expect(created[0]).toMatchObject({
        provider: 'custom',
        custom_api_key: '',
        custom_api_style: 'chat_completions',
      })
    })

    test('treats the redaction marker as an empty credential on non-custom create', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await mockBotsList(page, (body) => created.push(body))
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot OpenAI Redacted')
      await dialog.getByPlaceholder('type to set/update').fill('__redacted__')
      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({})
      await selectModel(page, modelTrigger(dialog))
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect.poll(() => created).toHaveLength(1)
      expect(created[0]).toEqual({
        name: 'Bot OpenAI Redacted',
        type: 'customer_service',
        provider: 'openai',
        model: 'modelo-1',
      })
    })

    test('non-custom redaction marker does not satisfy the required-credential gating on create', async ({ page }) => {
      const discovery: Body[] = []
      await mockValidate(page, discovery)
      await page.route('**/api/v1/ai/providers', (route) =>
        fulfillJson(route, {
          success: true,
          data: {
            providers: PROVIDERS.map((provider) =>
              provider.name === 'openai' ? { ...provider, configured: false, source: 'none' } : provider,
            ),
          },
        }),
      )

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot OpenAI Redacted')
      const tokenInput = dialog.getByPlaceholder('type to set/update')
      await tokenInput.fill('__redacted__')
      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({})
      await selectModel(page, modelTrigger(dialog))
      await expect(dialog.getByRole('button', { name: 'Create Bot' })).toBeDisabled()

      await tokenInput.fill('sk-real')
      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({ api_key: 'sk-real' })
      await selectModel(page, modelTrigger(dialog))
      await expect(dialog.getByRole('button', { name: 'Create Bot' })).toBeEnabled()
    })

    test('changing the API style clears models and lists the chosen style', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await mockBotsList(page, (body) => created.push(body))
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await dialog.getByPlaceholder('type to set/update').fill('nk-token-5')
      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(1)
      await selectModel(page, modelTrigger(dialog))
      await expect(dialog.getByRole('button', { name: 'modelo-1' })).toBeVisible()

      await dialog.getByText('Responses', { exact: true }).click()
      // Changing the style clears both the listed models and the selection.
      await expect(dialog.getByRole('button', { name: 'Select a model' })).toBeVisible()
      await modelTrigger(dialog).click()
      await expect(page.getByText('No models found')).toBeVisible()
      await page.keyboard.press('Escape')

      await viewModelsButton(dialog).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-5',
        api_style: 'responses',
      })
      await selectModel(page, modelTrigger(dialog))
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect.poll(() => created).toHaveLength(1)
      expect(created[0]).toMatchObject({
        provider: 'custom',
        model: 'modelo-1',
        custom_api_style: 'responses',
      })
    })

    test('keeps the create selection only while the model is still listed', async ({ page }) => {
      const calls: Body[] = []
      let responseModels = ['modelo-1', 'modelo-2']
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        calls.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: responseModels } })
      })

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await viewModelsButton(dialog).click()
      await expect.poll(() => calls.length).toBe(1)
      await selectModel(page, modelTrigger(dialog), 'modelo-1')
      await expect(dialog.getByRole('button', { name: 'modelo-1' })).toBeVisible()

      responseModels = ['modelo-2']
      await viewModelsButton(dialog).click()
      await expect.poll(() => calls.length).toBe(2)
      await expect(modelTrigger(dialog)).toBeVisible()
      await expect(dialog.getByRole('button', { name: 'Create Bot' })).toBeDisabled()
    })

    test('disables View models while a request is in flight and ignores a second click', async ({ page }) => {
      let release: () => void = () => {}
      let calls = 0
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        calls += 1
        await new Promise<void>((resolve) => {
          release = resolve
        })
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: MODELS } })
      })

      const dialog = await openCreateDialog(page)
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      const viewModels = viewModelsButton(dialog)
      await viewModels.click()
      await expect.poll(() => calls).toBe(1)
      await expect(viewModels).toBeDisabled()
      await expect(modelTrigger(dialog)).toBeDisabled()
      await viewModels.evaluate((el: HTMLButtonElement) => el.click())
      await settle(page)
      expect(calls).toBe(1)
      release()
      await expect(viewModels).toBeEnabled()
      await modelTrigger(dialog).click()
      await expect(page.getByRole('option', { name: 'modelo-1', exact: true })).toBeVisible()
    })

    test('rejects invalid URLs, shows the backend error toast and never creates the bot', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await mockBotsList(page, (body) => created.push(body))
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')

      const backendRejected = ['https://api.exemplo.com/v1?trace=1', 'https://api.exemplo.com/v1#frag']
      for (const [i, bad] of backendRejected.entries()) {
        await dialog.locator('#custom-base-url').fill(bad)
        await viewModelsButton(dialog).click()
        await expect.poll(() => discovery.length).toBe(i + 1)
        await expect(page.getByText('Could not list models').first()).toBeVisible()
        await expect(page.getByText('invalid base_url').first()).toBeVisible()
        await expect(page.getByText('Token not accepted by the provider')).toHaveCount(0)
        await expect(modelTrigger(dialog)).toBeVisible()
      }
      expect(discovery).toEqual(
        backendRejected.map((base_url) => ({ base_url, api_style: 'chat_completions' })),
      )
      await expect(dialog.getByRole('button', { name: 'Create Bot' })).toBeDisabled()
      expect(created).toHaveLength(0)
    })

    test('shows the fallback toast description when the failure carries no backend message', async ({ page }) => {
      await page.route('**/api/v1/ai/providers/*/validate', (route) =>
        fulfillJson(route, { success: false, error: { code: '500' } }, 500),
      )

      const dialog = await openCreateDialog(page)
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await viewModelsButton(dialog).click()
      await expect(page.getByText('Could not list models').first()).toBeVisible()
      await expect(page.getByText('Check the token and the endpoint and try again.').first()).toBeVisible()
      await expect(page.getByText(/API Error:/)).toHaveCount(0)
    })

    test('ignores a stale View models response after the inputs change', async ({ page }) => {
      let releaseFirst: () => void = () => {}
      const bodies: Body[] = []
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        bodies.push(body)
        if (bodies.length === 1) {
          await new Promise<void>((resolve) => {
            releaseFirst = resolve
          })
          await fulfillJson(route, { success: false, error: { code: '502', message: 'stale failure' } }, 502)
          return
        }
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: ['modelo-b'] } })
      })

      const dialog = await openCreateDialog(page)
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      const viewModels = viewModelsButton(dialog)
      await viewModels.click()
      await expect.poll(() => bodies.length).toBe(1)
      await expect(viewModels).toBeDisabled()

      // Changing an input invalidates the in-flight generation and re-enables.
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v2')
      await expect(viewModels).toBeEnabled()
      await viewModels.click()
      await expect.poll(() => bodies.length).toBe(2)
      expect(bodies[1]).toEqual({ base_url: 'https://api.exemplo.com/v2', api_style: 'chat_completions' })
      await modelTrigger(dialog).click()
      await expect(page.getByRole('option', { name: 'modelo-b', exact: true })).toBeVisible()
      await page.keyboard.press('Escape')

      const staleDone = page.waitForResponse(
        (response) => response.url().endsWith('/ai/providers/custom/validate') && response.status() === 502,
      )
      releaseFirst()
      await staleDone
      await settle(page)
      await expect(page.getByText('Could not list models')).toHaveCount(0)
      await expect(page.getByText('stale failure')).toHaveCount(0)
      await expect(viewModels).toBeEnabled()
      await modelTrigger(dialog).click()
      await expect(page.getByRole('option', { name: 'modelo-b', exact: true })).toBeVisible()
      await expect(page.getByRole('option', { name: 'modelo-1', exact: true })).toHaveCount(0)
    })

    test('closing the dialog invalidates an in-flight View models request', async ({ page }) => {
      let release: () => void = () => {}
      let calls = 0
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        calls += 1
        await new Promise<void>((resolve) => {
          release = resolve
        })
        await fulfillJson(route, { success: false, error: { code: '502', message: 'stale close failure' } }, 502)
      })

      const dialog = await openCreateDialog(page)
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await viewModelsButton(dialog).click()
      await expect.poll(() => calls).toBe(1)
      await expect(viewModelsButton(dialog)).toBeDisabled()

      await dialog.getByRole('button', { name: 'Cancel' }).click()
      await expect(page.getByRole('dialog')).toHaveCount(0)
      const staleDone = page.waitForResponse(
        (response) => response.url().endsWith('/ai/providers/custom/validate') && response.status() === 502,
      )
      release()
      await staleDone
      await settle(page)
      await expect(page.getByText('Could not list models')).toHaveCount(0)
      await expect(page.getByText('stale close failure')).toHaveCount(0)

      // Reopening starts with an empty list (the stale answer was discarded).
      await page.getByRole('button', { name: 'Create Bot' }).first().click()
      const reopened = page.getByRole('dialog')
      await expect(reopened).toBeVisible({ timeout: 15000 })
      await expect(reopened.getByRole('button', { name: 'Select a model' })).toBeVisible()
      await reopened.getByRole('button', { name: 'Select a model' }).click()
      await expect(page.getByText('No models found')).toBeVisible()
    })
  })

  test.describe('edit detail', () => {
    test('legacy custom bot loads Chat Completions and saves the chosen style in PUT /bots/:id', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'false')
      await expect(
        page.getByText('Bot saved without an API style: keeps Chat Completions (compatibility).'),
      ).toBeVisible()
      await expect(page.getByLabel('Provider token (optional)', { exact: true })).toBeVisible()
      await expect(page.getByRole('button', { name: 'Validate' })).toHaveCount(0)
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toBeVisible()
      await expect(page.getByRole('switch')).toHaveCount(0)
      await expect(page.getByText('Endpoint without authentication')).toHaveCount(0)
      await expect(page.getByPlaceholder('type to set/update')).toBeVisible()

      // View models sits to the right of the Model combobox, on the same row.
      const modelBox = await page.getByRole('button', { name: 'modelo-1' }).boundingBox()
      const viewModelsBox = await viewModelsButton(page).boundingBox()
      expect(modelBox).not.toBeNull()
      expect(viewModelsBox).not.toBeNull()
      expect(viewModelsBox!.x).toBeGreaterThan(modelBox!.x)
      expect(Math.abs(viewModelsBox!.y - modelBox!.y)).toBeLessThan(8)
      await settle(page)
      expect(discovery).toEqual([])

      await page.getByText('Responses', { exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' },
      ])
      await expect(page.getByText('Token accepted by the provider')).toHaveCount(0)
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

    test('uses the required-provider token label on edit and renders no Validate button', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBot, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await expect(page.getByLabel('Provider token', { exact: true })).toBeVisible()
      await expect(page.getByLabel('Provider token (optional)', { exact: true })).toHaveCount(0)
      await expect(page.getByRole('button', { name: 'Validate' })).toHaveCount(0)
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toHaveCount(0)
      await settle(page)
      expect(discovery).toEqual([])
    })

    test('non-custom View models sends bot_id and removing the bot token sends clear_provider_api_key', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBotWithToken, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await expect(page.getByRole('button', { name: 'Remove bot token' })).toBeVisible()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ bot_id: 'bot-1' })
      await expect(saveChangesButton(page)).toBeDisabled()

      await page.getByRole('button', { name: 'Remove bot token' }).click()
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toHaveCount(0)
      // Whitespace is not an effective credential: the pending clear stands.
      await detailTokenInput(page).fill('   ')
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toHaveCount(0)
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([{ clear_provider_api_key: true }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('a typed non-custom token cancels a pending clear and validates with api_key only', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBotWithToken, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await page.getByRole('button', { name: 'Remove bot token' }).click()
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toHaveCount(0)
      await detailTokenInput(page).fill('nk-openai-key')
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toBeVisible()

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ api_key: 'nk-openai-key' })
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([{ provider_api_key: 'nk-openai-key' }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('non-custom View models omits bot_id while clearing the bot token to validate the global credential', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBotWithToken, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await page.getByRole('button', { name: 'Remove bot token' }).click()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      // The stored override is about to be removed: validate without bot_id so
      // the global/env credential the save leaves active is the one tested.
      expect(discovery[0]).toEqual({})
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('non-custom redaction marker does not cancel a pending clear or act as a typed credential', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBotWithToken, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await page.getByRole('button', { name: 'Remove bot token' }).click()
      await detailTokenInput(page).fill('__redacted__')
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toHaveCount(0)
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({})
      expect(discovery[0]).not.toHaveProperty('api_key')
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([{ clear_provider_api_key: true }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('non-custom redaction marker is preservation on View models and save, never an api_key', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBotWithToken, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailTokenInput(page).fill('__redacted__')
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ bot_id: 'bot-1' })
      expect(discovery[0]).not.toHaveProperty('api_key')
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)
    })

    test('non-custom redaction marker does not satisfy the required-credential gating', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      await mockBotDetail(page, openaiBot, caps)
      await page.route('**/api/v1/ai/providers', (route) =>
        fulfillJson(route, {
          success: true,
          data: {
            providers: PROVIDERS.map((provider) =>
              provider.name === 'openai' ? { ...provider, configured: false, source: 'none' } : provider,
            ),
          },
        }),
      )
      await openBotDetail(page)

      await detailTokenInput(page).fill('__redacted__')
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeDisabled()
    })

    test('changed API style stays unsavable after a failing View models and unlocks after a successful one', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      let shouldFail = true
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        discovery.push(body)
        if (shouldFail) {
          await fulfillJson(
            route,
            { success: false, error: { code: '502', message: 'custom endpoint returned an unexpected response' } },
            502,
          )
          return
        }
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: MODELS } })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()

      await viewModelsButton(page).click()
      await expect(page.getByText('Could not list models').first()).toBeVisible()
      await expect(page.getByText('custom endpoint returned an unexpected response').first()).toBeVisible()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' })
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)

      shouldFail = false
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('saved Responses bot loads Responses without the legacy note', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1', 'responses'), caps)
      await openBotDetail(page)

      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'false')
      await expect(page.getByText(/Bot saved without an API style/)).toHaveCount(0)
      await expect(viewModelsButton(page)).toBeVisible()
    })

    test('opening a custom bot lists nothing until View models is clicked', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const customModelsCalls: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await page.route('**/api/v1/ai/custom-models', async (route) => {
        customModelsCalls.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, { success: true, data: { models: [{ id: 'modelo-1' }, { id: 'modelo-2' }] } })
      })
      await openBotDetail(page)

      await settle(page)
      expect(discovery).toEqual([])
      expect(customModelsCalls).toEqual([])
      await page.getByRole('button', { name: 'modelo-1' }).click()
      await expect(page.getByRole('option', { name: 'modelo-1', exact: true })).toBeVisible()
      await expect(page.getByRole('option', { name: 'modelo-2', exact: true })).toHaveCount(0)
      await page.keyboard.press('Escape')

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      expect(customModelsCalls).toEqual([])
      await page.getByRole('button', { name: 'modelo-1' }).click()
      await expect(page.getByRole('option', { name: 'modelo-2', exact: true })).toBeVisible()
    })

    test('View models keeps the saved model offered and drops only a picked model missing from the list', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      let listed = ['modelo-2']
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        discovery.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: listed } })
      })
      await openBotDetail(page)

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      await page.getByRole('button', { name: 'modelo-1' }).click()
      await expect(page.getByRole('option', { name: 'modelo-2', exact: true })).toBeVisible()
      await page.getByRole('option', { name: 'modelo-2', exact: true }).click()
      await expect(page.getByRole('button', { name: 'modelo-2' })).toBeVisible()

      listed = ['modelo-3']
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      // The picked model is gone from the list: falls back to the saved model,
      // which stays offered alongside the fresh listing.
      await expect(page.getByRole('button', { name: 'modelo-1' })).toBeVisible()
      await page.getByRole('button', { name: 'modelo-1' }).click()
      await expect(page.getByRole('option', { name: 'modelo-1', exact: true })).toBeVisible()
      await expect(page.getByRole('option', { name: 'modelo-3', exact: true })).toBeVisible()
      await expect(page.getByRole('option', { name: 'modelo-2', exact: true })).toHaveCount(0)
    })

    test('View models failure clears the listed models and selection and shows the backend message', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      let calls = 0
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        calls += 1
        discovery.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        if (calls === 1) {
          await fulfillJson(route, { success: true, data: { provider: 'custom', models: MODELS } })
          return
        }
        await fulfillJson(route, { success: false, error: { code: '502', message: 'upstream unavailable' } }, 502)
      })
      await openBotDetail(page)

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      await page.getByRole('button', { name: 'modelo-1' }).click()
      await page.getByRole('option', { name: 'modelo-2', exact: true }).click()
      await expect(page.getByRole('button', { name: 'modelo-2' })).toBeVisible()

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      await expect(page.getByText('Could not list models').first()).toBeVisible()
      await expect(page.getByText('upstream unavailable').first()).toBeVisible()
      await expect(page.getByRole('button', { name: 'modelo-1' })).toBeVisible()
      await page.getByRole('button', { name: 'modelo-1' }).click()
      await expect(page.getByRole('option', { name: 'modelo-1', exact: true })).toBeVisible()
      await expect(page.getByRole('option', { name: 'modelo-2', exact: true })).toHaveCount(0)
    })

    test('saving invalidates an in-flight View models request', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      let release: () => void = () => {}
      let calls = 0
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        calls += 1
        await new Promise<void>((resolve) => {
          release = resolve
        })
        await fulfillJson(route, { success: false, error: { code: '502', message: 'stale save failure' } }, 502)
      })
      await openBotDetail(page)

      await page.locator('input[type="number"]').first().fill('2048')
      await expect(saveChangesButton(page)).toBeEnabled()
      await viewModelsButton(page).click()
      await expect.poll(() => calls).toBe(1)
      await expect(viewModelsButton(page)).toBeDisabled()

      await saveChangesButton(page).click()
      await expect.poll(() => caps.configPuts).toEqual([{ max_tokens: 2048 }])
      await expect(saveChangesButton(page)).toBeDisabled()
      const staleDone = page.waitForResponse(
        (response) => response.url().endsWith('/ai/providers/custom/validate') && response.status() === 502,
      )
      release()
      await staleDone
      await settle(page)
      await expect(page.getByText('Could not list models')).toHaveCount(0)
      await expect(page.getByText('stale save failure')).toHaveCount(0)
    })

    test('redaction marker is not a probe credential and falls back to the tokenless or stored-token rules', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const savedBaseUrl = 'https://api.exemplo.com/v1'
      await mockBotDetail(page, customBot(savedBaseUrl), caps)
      await mockValidate(page, discovery, savedBaseUrl)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('__redacted__')
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      // Treated like the backend PUT: the marker is not a credential; on a new
      // destination the empty token means tokenless, never a literal marker.
      expect(discovery[0]).toEqual({
        base_url: 'https://novo.exemplo.com/v2',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
        tokenless: true,
      })
      expect(discovery[0]).not.toHaveProperty('api_key')

      // Back on the stored destination the marker still means "keep stored
      // token": View models uses bot_id and Save echoes the revision.
      await detailUrlInput(page).fill(savedBaseUrl)
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({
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

    test('removing the bot token switches the custom endpoint to tokenless', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await expect(page.getByRole('switch')).toHaveCount(0)
      await expect(page.getByText('Endpoint without authentication')).toHaveCount(0)
      await page.getByRole('button', { name: 'Remove bot token' }).click()
      await expect(page.getByRole('button', { name: 'Remove bot token' })).toHaveCount(0)
      await expect(saveChangesButton(page)).toBeDisabled()

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
        tokenless: true,
      })
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: '',
        tokenless: true,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('whitespace or the redaction marker after removing the bot token keeps tokenless and a typed token cancels it', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await page.getByRole('button', { name: 'Remove bot token' }).click()
      const tokenlessProbe = {
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
        tokenless: true,
      }

      // Whitespace is not an effective credential: the pending clear stands.
      await detailTokenInput(page).fill('   ')
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual(tokenlessProbe)
      expect(discovery[0]).not.toHaveProperty('api_key')

      // The custom redaction marker is not a credential either.
      await detailTokenInput(page).fill('__redacted__')
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual(tokenlessProbe)
      expect(discovery[1]).not.toHaveProperty('api_key')

      // A real typed token cancels the pending clear and wins.
      await detailTokenInput(page).fill('nk-token-x')
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(3)
      expect(discovery[2]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-x',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      expect(discovery[2]).not.toHaveProperty('tokenless')
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([{
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: '',
        custom_api_key: 'nk-token-x',
      }])
      expect(caps.botPuts[0]).not.toHaveProperty('tokenless')
      expect(caps.configPuts).toHaveLength(0)
    })

    test('save carries the probed endpoint snapshots and a concurrent change returns 409', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, initial, caps)
      await mockValidate(page, discovery)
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
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await detailTokenInput(page).fill('nk-token-9')
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-9',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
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
      const initial = customBot('https://api.exemplo.com/v1')
      const concurrent = customBot('https://outro.exemplo.com/v1')
      concurrent.config.custom_api_key_revision = 1
      let refetched = false
      let reads = 0
      await mockBotDetail(page, initial, caps)
      await mockValidate(page, discovery)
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
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-9')
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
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
      const initial = customBot('https://api.exemplo.com/v1', 'chat_completions')
      initial.config.custom_api_key_revision = 1
      const concurrent = customBot('https://api.exemplo.com/v1', 'responses')
      concurrent.name = 'Bot Custom Atualizado'
      concurrent.config.custom_api_key_revision = 1
      let refetched = false
      let reads = 0
      await mockBotDetail(page, initial, caps)
      await mockValidate(page, discovery)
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
      await openBotDetail(page)

      // Explicit Chat Completions draft restored to the saved style, probed
      // with the stored credential (preserve-token path, no endpoint edit).
      await page.getByText('Responses', { exact: true }).click()
      await page.getByText('Chat Completions', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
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

    test('a refetch changing the stored custom URL clears a typed token before View models', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1')
      const concurrent = customBot('https://outro.exemplo.com/v1')
      concurrent.config.custom_api_key_revision = 1
      let refetched = false
      let reads = 0
      await mockBotDetail(page, initial, caps)
      await mockValidate(page, discovery)
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() === 'GET') {
          reads += 1
          await fulfillJson(route, { success: true, data: refetched ? concurrent : initial })
          return
        }
        await route.fallback()
      })
      await page.clock.install()
      await openBotDetail(page)

      await detailTokenInput(page).fill('nk-token-9')
      refetched = true
      await page.clock.fastForward('01:30')
      await page.evaluate(() => {
        window.dispatchEvent(new Event('visibilitychange'))
      })
      await expect.poll(() => reads, { timeout: 5000 }).toBeGreaterThan(1)

      // The persisted destination moved while the user did not edit the URL:
      // the typed token is dropped instead of traveling to the new endpoint.
      await expect(detailUrlInput(page)).toHaveValue('https://outro.exemplo.com/v1')
      await expect(detailTokenInput(page)).toHaveValue('')
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://outro.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      expect(discovery[0]).not.toHaveProperty('api_key')
    })

    test('an immediate View models click on refetch drops the old token and discovery', async ({ page }) => {
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), { botPuts: [], configPuts: [] })
      await mockValidate(page, discovery)
      await page.clock.install()
      await openBotDetail(page)
      await detailTokenInput(page).fill('nk-token-9')
      await viewModelsButton(page).click()
      await expect(saveChangesButton(page)).toBeEnabled()
      await selectModel(page, page.getByRole('button', { name: 'modelo-1' }), 'modelo-2')

      const nextUrl = 'https://outro.exemplo.com/v1'
      await page.route('**/api/v1/bots/bot-1', (route) =>
        fulfillJson(route, { success: true, data: customBot(nextUrl) }),
      )
      await page.clock.fastForward('01:30')
      // Click at the first DOM update, without waiting for React's passive cleanup.
      await detailUrlInput(page).evaluate((input, { button, nextUrl }) => {
        const observer = new MutationObserver(() => {
          if ((input as HTMLInputElement).value !== nextUrl) return
          observer.disconnect()
          if (button instanceof HTMLButtonElement) button.click()
        })
        observer.observe(input, { attributes: true })
        window.dispatchEvent(new Event('visibilitychange'))
      }, { button: await viewModelsButton(page).elementHandle(), nextUrl })
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({ base_url: nextUrl, bot_id: 'bot-1', api_style: 'chat_completions' })
      // Both lists contain modelo-2; only clearing the old discovery resets the pick.
      await expect(saveChangesButton(page)).toBeEnabled()
      await expect(page.getByRole('button', { name: 'modelo-1' })).toBeVisible()
    })

    test('a provider refetch cancels the pending removal of the previous bot token', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const bot = { ...openaiBotWithToken }
      await mockBotDetail(page, bot, caps)
      await mockValidate(page, [])
      await page.clock.install()
      await openBotDetail(page)
      await page.getByRole('button', { name: 'Remove bot token' }).click()

      bot.provider = 'anthropic'
      bot.model = 'claude-3'
      await page.clock.fastForward('01:30')
      await page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')))
      await expect(page.getByRole('combobox').filter({ hasText: 'Anthropic' })).toBeVisible()
      await viewModelsButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'claude-3' }))
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([{ model: 'modelo-1' }])
    })

    test('a custom to openai refetch never sends or saves the previous token', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps)
      await mockValidate(page, discovery)
      await page.clock.install()
      await openBotDetail(page)
      await detailTokenInput(page).fill('nk-custom-key')
      await viewModelsButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'modelo-1' }), 'modelo-2')

      Object.assign(bot, openaiBot)
      await page.clock.fastForward('01:30')
      await page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')))
      await expect(page.getByRole('combobox').filter({ hasText: 'OpenAI' })).toBeVisible()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({ bot_id: 'bot-1' })
      await selectModel(page, page.getByRole('button', { name: 'gpt-4' }))
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([{ model: 'modelo-1' }])
    })

    test('reconverts an existing custom bot after switching provider away and back, requiring validation', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1', 'responses'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await page.getByRole('combobox').filter({ hasText: 'Custom' }).click()
      await page.getByRole('option', { name: 'OpenAI', exact: true }).click()
      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()

      // No automatic request on provider switches: only [View models] lists.
      await settle(page)
      expect(discovery).toEqual([])
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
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
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1', 'responses'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      // Unsaved draft style diverges from the saved Responses style.
      await page.getByText('Chat Completions', { exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')

      await page.getByRole('combobox').filter({ hasText: 'Custom' }).click()
      await page.getByRole('option', { name: 'OpenAI', exact: true }).click()
      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()

      // Returning to custom restores the saved style, not the abandoned draft.
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'false')
      await expect(saveChangesButton(page)).toBeDisabled()

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('unchanged destination keeps the stored token', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1/'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://api.exemplo.com/v1//')
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      await selectModel(page, page.getByRole('button', { name: 'modelo-1' }))
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1//', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{
        original_custom_base_url: 'https://api.exemplo.com/v1/',
        original_custom_api_style: '',
        custom_api_key_revision: 0,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('changed destination with a typed token sends api_key and the normalized URL', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-2')
      await viewModelsButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'modelo-1' }))
      expect(discovery).toEqual([
        { base_url: 'https://novo.exemplo.com/v2', api_key: 'nk-token-2', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([
        {
          custom_base_url: 'https://novo.exemplo.com/v2',
          original_custom_base_url: 'https://api.exemplo.com/v1',
          original_custom_api_style: '',
          custom_api_key: 'nk-token-2',
        },
      ])
    })

    test('changed destination with an empty token runs tokenless on View models and save', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://novo.exemplo.com/v2',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
        tokenless: true,
      })
      expect(discovery[0]).not.toHaveProperty('api_key')
      await expect(saveChangesButton(page)).toBeEnabled()

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{
        custom_base_url: 'https://novo.exemplo.com/v2',
        original_custom_base_url: 'https://api.exemplo.com/v1',
        original_custom_api_style: '',
        tokenless: true,
      }])
      expect(caps.botPuts[0]).not.toHaveProperty('custom_api_key')
      expect(caps.configPuts).toHaveLength(0)
    })

    test('rejects URLs the backend refuses', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://api.exemplo.com/v1?trace=1')
      await viewModelsButton(page).click()
      await expect(page.getByText('Could not list models').first()).toBeVisible()
      await expect(page.getByText('invalid base_url').first()).toBeVisible()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1?trace=1', bot_id: 'bot-1', api_style: 'chat_completions', tokenless: true },
      ])
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)
    })

    test('converts an openai bot to custom', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBot, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      // No automatic request on conversion; a bot without a saved custom
      // style starts on the parent default (Chat Completions) and is not a
      // legacy custom bot, so the normal help line is shown.
      await expect(page.getByRole('radiogroup', { name: 'API style' })).toBeVisible()
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'false')
      await expect(page.getByText('Calls POST /chat/completions')).toBeVisible()
      await expect(page.getByText(/Bot saved without an API style/)).toHaveCount(0)
      await settle(page)
      expect(discovery).toEqual([])

      await detailUrlInput(page).fill('https://api.exemplo.com/v1/')
      await detailTokenInput(page).fill('nk-token-3')
      await viewModelsButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'Select a model' }))
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-3', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([
        {
          provider: 'custom',
          model: 'modelo-1',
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
      await mockBotDetail(page, openaiBotWithDormantResponses, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()
      await settle(page)
      expect(discovery).toEqual([])

      await detailUrlInput(page).fill('https://api.exemplo.com/v1')
      await detailTokenInput(page).fill('nk-token-6')
      await viewModelsButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'Select a model' }))
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1', api_key: 'nk-token-6', bot_id: 'bot-1', api_style: 'responses' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([
        {
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1',
          custom_api_style: 'responses',
          original_custom_base_url: '',
          original_custom_api_style: 'responses',
          custom_api_key: 'nk-token-6',
        },
      ])
    })

    test('empty model list still unlocks save after a successful View models', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        discovery.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' })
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

    test('empty list validation keeps bot_id with tokenless', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        discovery.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await page.getByRole('button', { name: 'Remove bot token' }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        tokenless: true,
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('editing URL before the first successful validation blocks save after 400 and editing inputs re-blocks save', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const savedBaseUrl = 'https://api.exemplo.com/v1'
      await mockBotDetail(page, customBot(savedBaseUrl), caps)
      await mockValidate(page, discovery, savedBaseUrl)
      await openBotDetail(page)

      // Invalid URL: destination changed + empty token sends tokenless, but the
      // backend rejects base_url before any credential check.
      await detailUrlInput(page).fill('https://api.exemplo.com/v1?trace=1')
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1?trace=1',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
        tokenless: true,
      })
      await expect(page.getByText('Could not list models').first()).toBeVisible()
      await expect(page.getByText('invalid base_url').first()).toBeVisible()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)

      await detailUrlInput(page).fill('https://api.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-7')
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({
        base_url: 'https://api.exemplo.com/v2',
        api_key: 'nk-token-7',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      await expect(saveChangesButton(page)).toBeEnabled()

      // Editing the token also invalidates the successful validation.
      await detailTokenInput(page).fill('nk-token-8')
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(3)
      expect(discovery[2]).toEqual({ ...discovery[1], api_key: 'nk-token-8' })
      await expect(saveChangesButton(page)).toBeEnabled()

      await detailUrlInput(page).fill('https://api.exemplo.com/v3')
      await expect(saveChangesButton(page)).toBeDisabled()
    })

    test('editing token after a successful validation re-blocks save without a style change', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1', 'responses'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      // Save starts disabled (no changes); an unrelated config edit (max
      // tokens) enables it without touching style or provider.
      await expect(saveChangesButton(page)).toBeDisabled()
      await page.locator('input[type="number"]').first().fill('2048')
      await expect(saveChangesButton(page)).toBeEnabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()

      // Validate the existing custom bot without changing style or provider,
      // and wait for the first probe to succeed before editing the token.
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(page.getByText('Token accepted by the provider')).toHaveCount(0)
      await expect(saveChangesButton(page)).toBeEnabled()

      // Editing the token invalidates that probe even though the saved-model
      // fallback still provides a valid model and Test Bot uses the persisted bot.
      await detailTokenInput(page).fill('nk-token-9')
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-9',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('stale credential revision surfaces 409 and requires a new probe after reload', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const baseUrl = 'https://api.exemplo.com/v1'
      const bot = customBot(baseUrl, 'chat_completions')
      bot.config.custom_api_key_revision = 3
      await mockBotDetail(page, bot, caps)
      await mockValidate(page, discovery)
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
      await openBotDetail(page)

      const probe = { base_url: baseUrl, bot_id: 'bot-1', api_style: 'responses' }
      const switchAndValidate = async (count: number) => {
        await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
        await page.getByText('Responses', { exact: true }).click()
        await expect(saveChangesButton(page)).toBeDisabled()
        expect(discovery).toHaveLength(count - 1)
        await viewModelsButton(page).click()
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
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        discovery.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await detailTokenInput(page).fill('nk-token-7')
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-7',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('partial save sends style with URL/token in the first PUT and retry does not resend them', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1')
      let saved: Bot = initial
      let configRequests = 0
      await mockBotDetail(page, initial, caps)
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
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-4')
      await page.getByText('Responses', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://novo.exemplo.com/v2', api_key: 'nk-token-4', bot_id: 'bot-1', api_style: 'responses' },
      ])
      await page.locator('input[type="number"]').first().fill('2048')

      await saveChangesButton(page).click()
      await expect(
        page.getByText('Model settings saved. Retry saving the remaining settings.').first(),
      ).toBeVisible()
      await expect(saveChangesButton(page)).toBeEnabled()
      expect(caps.botPuts).toEqual([
        {
          custom_base_url: 'https://novo.exemplo.com/v2',
          custom_api_style: 'responses',
          original_custom_base_url: 'https://api.exemplo.com/v1',
          original_custom_api_style: '',
          custom_api_key: 'nk-token-4',
        },
      ])
      expect(caps.configPuts).toEqual([{ max_tokens: 2048 }])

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

    const maxTokensCases: { name: string; maxTokens?: number; expected: string }[] = [
      { name: 'zero', maxTokens: 0, expected: '64000' },
      { name: 'absent', expected: '64000' },
      { name: 'positive', maxTokens: 512, expected: '512' },
    ]
    for (const tc of maxTokensCases) {
      test(`displays ${tc.expected} for ${tc.name} max_tokens`, async ({ page }) => {
        const caps: DetailCaptures = { botPuts: [], configPuts: [] }
        const bot = customBot('https://api.exemplo.com/v1')
        if (tc.maxTokens === undefined) {
          delete (bot.config as Partial<Bot['config']>).max_tokens
        } else {
          bot.config.max_tokens = tc.maxTokens
        }
        await mockBotDetail(page, bot, caps)
        await openBotDetail(page)

        await expect(page.locator('input[type="number"]').first()).toHaveValue(tc.expected)
      })
    }

    test('clearing and typing a new max_tokens keeps editing and saves the override', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps)
      await openBotDetail(page)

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

    test('a refetch preserves the typed custom token only for an equivalent destination', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      const newUrl = 'https://novo.exemplo.com/v1'
      await mockBotDetail(page, bot, caps)
      await mockValidate(page, discovery)
      await page.clock.install()
      await openBotDetail(page)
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

      await viewModelsButton(page).click()
      await expect.poll(() => discovery).toEqual([
        { base_url: newUrl, bot_id: 'bot-1', api_style: 'chat_completions' },
      ])
      await expect(page.getByText('Token accepted by the provider')).toHaveCount(0)
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([{
        original_custom_base_url: newUrl,
        original_custom_api_style: '',
        custom_api_key_revision: 0,
      }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('a refetch switching the provider discards the token typed for custom', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1')
      const concurrent: Bot = { ...openaiBot }
      let refetched = false
      let reads = 0
      await mockBotDetail(page, initial, caps)
      await mockValidate(page, discovery)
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
      await openBotDetail(page)
      await detailTokenInput(page).fill('nk-token-9')
      await expect(saveChangesButton(page)).toBeDisabled()

      // Another session converts the bot to OpenAI; a focus refetch brings
      // that row in. The token typed while the page showed custom must not
      // become an OpenAI credential on [View models] or Save.
      refetched = true
      await page.clock.fastForward('01:30')
      await page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')))
      await expect.poll(() => reads, { timeout: 5000 }).toBeGreaterThan(1)
      await expect(page.getByRole('combobox').filter({ hasText: 'OpenAI' })).toBeVisible()
      await settle(page)
      expect(discovery).toEqual([])
      await expect(detailTokenInput(page)).toHaveValue('')
      await expect(saveChangesButton(page)).toBeEnabled()

      await viewModelsButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ bot_id: 'bot-1' })

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)
    })

    test('invalid URLs are rejected with an error toast and list no models', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      const rejected = [
        'https://api.exemplo.com/v1?trace=1',
        'https://api.exemplo.com/v1/../v2',
        'https://api.exemplo.com/%2E%2E/v1',
        'ftp://api.exemplo.com/v1',
      ]
      for (const [i, bad] of rejected.entries()) {
        await detailUrlInput(page).fill(bad)
        await viewModelsButton(page).click()
        await expect.poll(() => discovery).toHaveLength(i + 1)
        await expect(page.getByText('Could not list models').first()).toBeVisible()
        await expect(page.getByText('invalid base_url').first()).toBeVisible()
        await expect(page.getByText('Token not accepted by the provider')).toHaveCount(0)
        await page.getByRole('button', { name: 'modelo-1' }).click()
        await expect(page.getByRole('option', { name: 'modelo-1', exact: true })).toBeVisible()
        await expect(page.getByRole('option', { name: 'modelo-2', exact: true })).toHaveCount(0)
        await page.keyboard.press('Escape')
      }
      expect(discovery).toEqual(
        rejected.map((base_url) => ({
          base_url,
          bot_id: 'bot-1',
          api_style: 'chat_completions',
          tokenless: true,
        })),
      )
    })

    test('invalid URLs block saving instead of being dropped', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const bot = customBot('https://api.exemplo.com/v1')
      await mockBotDetail(page, bot, caps)
      await mockValidate(page, [])
      await openBotDetail(page)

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
  })

  test.describe('normalization parity with egress.NormalizeBaseURL', () => {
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
        await mockBotDetail(page, customBot('https://salvo.exemplo.com/v1'), caps)
        await mockValidate(page, discovery)
        await openBotDetail(page)

        await detailUrlInput(page).fill(input)
        await detailTokenInput(page).fill('nk-token-1')
        await viewModelsButton(page).click()
        await expect.poll(() => discovery.length).toBe(1)
        expect(discovery).toEqual([
          { base_url: input, api_key: 'nk-token-1', bot_id: 'bot-1', api_style: 'chat_completions' },
        ])

        await saveChangesButton(page).click()
        await expect(saveChangesButton(page)).toBeDisabled()
        await expect.poll(() => caps.botPuts).toEqual([
          {
            custom_base_url: expected,
            original_custom_base_url: 'https://salvo.exemplo.com/v1',
            original_custom_api_style: '',
            custom_api_key: 'nk-token-1',
          },
        ])
        expect(caps.configPuts).toHaveLength(0)
      })
    }
  })
})
