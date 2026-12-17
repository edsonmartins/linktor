import { test, expect, type Page } from '@playwright/test'
import { setupAuth } from './helpers'

const conv = {
  id: 'conv-1',
  channel_id: 'ch-1',
  contact_id: 'contact-1',
  status: 'open',
  priority: 'normal',
  unread_count: 0,
  created_at: '2026-12-17T10:00:00Z',
  updated_at: '2026-12-17T12:00:00Z',
  last_message_at: '2026-12-17T12:00:00Z',
  contact: { id: 'contact-1', name: 'Cliente Limite', phone: '+5511999999999' },
  channel: { id: 'ch-1', type: 'whatsapp_official' },
}

const limitMessage =
  '"foto.png" (7,2 MB) excede o limite de 5 MB para imagens no canal WhatsApp Official'

function latch() {
  let open!: () => void
  const ready = new Promise<void>((resolve) => { open = resolve })
  return { ready, open }
}

type SendMode = 'reject' | { intercepted: () => void; release: Promise<void> }

async function mockConversation(page: Page, sendMode: SendMode) {
  await page.route('**/api/v1/conversations**', async (route) => {
    const url = route.request().url()
    const method = route.request().method()
    if (url.includes('/attachments') && method === 'POST') {
      await route.fulfill({
        status: 201,
        contentType: 'application/json',
        body: JSON.stringify({
          success: true,
          data: {
            url: 'https://cdn.example/foto.png',
            type: 'image',
            filename: 'foto.png',
            mime_type: 'image/png',
            size_bytes: 7549747, // ~7,2 MiB: justifica a mensagem de 5 MB
          },
        }),
      })
      return
    }
    if (url.includes('/messages') && method === 'POST') {
      if (sendMode !== 'reject') {
        sendMode.intercepted()
        await sendMode.release
        await route.fulfill({
          status: 201,
          contentType: 'application/json',
          body: JSON.stringify({
            success: true,
            data: {
              id: 'msg-new',
              conversation_id: 'conv-1',
              sender_type: 'user',
              content_type: 'image',
              content: 'primeira',
              status: 'pending',
              attachments: [
                {
                  id: 'att-1',
                  message_id: 'msg-new',
                  type: 'image',
                  url: 'https://cdn.example/foto.png',
                  filename: 'foto.png',
                  mime_type: 'image/png',
                  size_bytes: 7549747,
                  position: 0,
                  delivery_status: 'pending',
                  created_at: '2026-12-17T12:00:00Z',
                },
              ],
              created_at: '2026-12-17T12:00:00Z',
            },
          }),
        })
        return
      }
      await route.fulfill({
        status: 400,
        contentType: 'application/json',
        body: JSON.stringify({
          success: false,
          error: { code: 'VALIDATION_ERROR', message: limitMessage },
        }),
      })
      return
    }
    if (url.includes('/messages')) {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ success: true, data: [] }),
      })
      return
    }
    if (/\/conversations\/conv-1(\?|$)/.test(url)) {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ success: true, data: conv }),
      })
      return
    }
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ success: true, data: [conv] }),
    })
  })
  await page.route('**/api/v1/conversations/conv-1/escalation-context', async (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ success: true, data: {} }) })
  )
  await page.route('**/api/v1/users**', async (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ success: true, data: [] }) })
  )
  await page.route('**/api/v1/channels**', async (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ success: true, data: [] }) })
  )
}

test.describe('Attachment limit feedback in chat composer', () => {
  test('shows the API limit message and keeps the draft and attachment', async ({ page }) => {
    await setupAuth(page, 'admin')
    await mockConversation(page, 'reject')

    await page.goto('/conversations')
    await page.getByRole('button').filter({ hasText: 'Cliente Limite' }).first().click()

    await page.locator('input[type="file"]').setInputFiles({
      name: 'foto.png',
      mimeType: 'image/png',
      buffer: Buffer.from('fake-image-bytes'),
    })
    await expect(page.getByText('foto.png')).toBeVisible()

    const input = page.getByPlaceholder('Type a message...')
    await input.fill('minha legenda')
    // Enter no composer: o botão de enviar fica sob o botão flutuante do React
    // Query Devtools, que o server de dev renderiza por cima do canto inferior.
    await input.press('Enter')

    await expect(page.getByText(limitMessage).last()).toBeVisible()
    await expect(input).toHaveValue('minha legenda')
    // exato: a própria mensagem de limite cita "foto.png" e criaria ambiguidade.
    await expect(page.getByText('foto.png', { exact: true })).toBeVisible()
  })

  test('preserves editor changes made while a delayed send is in flight', async ({ page }) => {
    await setupAuth(page, 'admin')
    const intercepted = latch()
    const release = latch()
    await mockConversation(page, { intercepted: intercepted.open, release: release.ready })

    await page.goto('/conversations')
    await page.getByRole('button').filter({ hasText: 'Cliente Limite' }).first().click()

    await page.locator('input[type="file"]').setInputFiles({
      name: 'foto.png',
      mimeType: 'image/png',
      buffer: Buffer.from('fake-image-bytes'),
    })
    await expect(page.getByText('foto.png')).toBeVisible()

    const input = page.getByPlaceholder('Type a message...')
    await input.fill('primeira')
    const responsePromise = page.waitForResponse(
      (response) => response.url().includes('/messages') && response.request().method() === 'POST'
    )
    try {
      await input.press('Enter')
      await intercepted.ready
      await input.fill('segunda')
    } finally {
      release.open()
    }
    await responsePromise

    await expect(input).toHaveValue('segunda', { timeout: 5000 })
    await expect(page.getByText('foto.png')).toHaveCount(0)
  })
})
