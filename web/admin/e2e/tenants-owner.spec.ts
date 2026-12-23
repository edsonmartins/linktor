import { test, expect, type Locator, type Page } from '@playwright/test'
import { setupSuperAdminAuth, makeTenant, makeOwner, mockTenantsBackend } from './helpers'

async function openEditDialog(page: Page) {
  await page.goto('/tenants')
  await expect(page.getByRole('heading', { name: 'Organizations' })).toBeVisible({ timeout: 15000 })
  await page
    .getByRole('row')
    .filter({ hasText: 'Acme Corp' })
    .getByRole('button', { name: 'Edit' })
    .click()
  const dialog = page.getByRole('dialog', { name: 'Edit organization' })
  await expect(dialog).toBeVisible()
  return dialog
}

async function boxOf(locator: Locator) {
  await expect(locator).toBeVisible()
  const box = await locator.boundingBox()
  if (!box) throw new Error('Expected element to have a bounding box')
  return box
}

async function expectOwnerLayout(dialog: Locator, status: 'Active' | 'Inactive') {
  const ownerSection = dialog.getByRole('region', { name: 'Owner' })
  const name = ownerSection.getByText('Dona Maria', { exact: true })
  const email = ownerSection.getByText('maria@empresa.com', { exact: true })
  const chip = ownerSection.getByText(status, { exact: true })
  const edit = ownerSection.getByRole('button', { name: 'Edit' })
  const reset = ownerSection.getByRole('button', { name: 'Reset password' })
  const toggle = ownerSection.getByRole('button', {
    name: status === 'Active' ? 'Deactivate' : 'Reactivate',
  })

  // O diálogo já está visível enquanto o zoom e o deslocamento de abertura ainda alteram as coordenadas.
  await dialog.evaluate(async (element) => {
    await Promise.all(element.getAnimations().map((animation) => animation.finished))
  })

  const nameBox = await boxOf(name)
  const chipBox = await boxOf(chip)
  const emailBox = await boxOf(email)
  const editBox = await boxOf(edit)
  const resetBox = await boxOf(reset)
  const toggleBox = await boxOf(toggle)
  const nameRowBox = await boxOf(chip.locator('xpath=..'))
  const actionsRowBox = await boxOf(edit.locator('xpath=..'))

  const centerY = (box: { y: number; height: number }) => box.y + box.height / 2
  const right = (box: { x: number; width: number }) => box.x + box.width

  // Chip na mesma linha do nome, alinhado à direita da linha.
  expect(Math.abs(centerY(chipBox) - centerY(nameBox))).toBeLessThanOrEqual(2)
  expect(chipBox.x).toBeGreaterThanOrEqual(right(nameBox))
  expect(Math.abs(right(chipBox) - right(nameRowBox))).toBeLessThanOrEqual(2)

  // E-mail logo abaixo do nome.
  expect(emailBox.y).toBeGreaterThanOrEqual(nameRowBox.y + nameRowBox.height - 1)
  expect(emailBox.y).toBeLessThan(actionsRowBox.y)

  // Botões de ação na linha seguinte, abaixo do e-mail.
  for (const buttonBox of [editBox, resetBox, toggleBox]) {
    expect(buttonBox.y).toBeGreaterThanOrEqual(emailBox.y + emailBox.height - 1)
  }
}

test.describe('Tenant owner management', () => {
  test.beforeEach(async ({ page }) => {
    await setupSuperAdminAuth(page)
  })

  test('creates the tenant owner when none exists', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme' })],
    })

    const dialog = await openEditDialog(page)
    const ownerSection = dialog.getByRole('region', { name: 'Owner' })
    await expect(ownerSection.getByText('This organization has no owner yet')).toBeVisible()

    await ownerSection.locator('#owner-name').fill('Dona Maria')
    await ownerSection.locator('#owner-email').fill('maria@empresa.com')
    await ownerSection.locator('#owner-password').fill('short')
    await ownerSection.getByRole('button', { name: 'Create owner' }).click()
    await expect(ownerSection.getByText('Password must be at least 8 characters')).toBeVisible()
    expect(
      backend.requests.some(
        (r) => r.method === 'POST' && r.path === '/admin/tenants/t-1/owner'
      )
    ).toBe(false)

    await ownerSection.locator('#owner-password').fill('senha-inicial')
    await ownerSection.getByRole('button', { name: 'Create owner' }).click()
    await expect(ownerSection.getByText('maria@empresa.com')).toBeVisible()
    await expect(ownerSection.getByText('Dona Maria')).toBeVisible()
    await expect(ownerSection.getByText('Active', { exact: true })).toBeVisible()

    const post = backend.requests
      .filter((r) => r.method === 'POST' && r.path === '/admin/tenants/t-1/owner')
      .pop()
    expect(post?.body).toEqual({
      name: 'Dona Maria',
      email: 'maria@empresa.com',
      password: 'senha-inicial',
    })
    await expect(ownerSection.locator('#owner-password')).toHaveCount(0)
    await expect(page.getByText('senha-inicial')).toHaveCount(0)
  })

  test('shows a conflict when the owner email is already in use', async ({ page }) => {
    await mockTenantsBackend(page, {
      tenants: [
        makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme' }),
        makeTenant({ id: 't-2', name: 'Beta LLC', slug: 'beta-llc' }),
      ],
      owners: {
        't-2': makeOwner({ tenant_id: 't-2', name: 'Dona Maria', email: 'maria@empresa.com' }),
      },
    })

    const dialog = await openEditDialog(page)
    const ownerSection = dialog.getByRole('region', { name: 'Owner' })
    await ownerSection.locator('#owner-name').fill('Outro Owner')
    await ownerSection.locator('#owner-email').fill('maria@empresa.com')
    await ownerSection.locator('#owner-password').fill('senha-inicial')
    await ownerSection.getByRole('button', { name: 'Create owner' }).click()

    await expect(ownerSection.getByText('This email is already in use')).toBeVisible()
  })

  test('shows a conflict when the tenant already has an owner on the server', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme' })],
    })

    const dialog = await openEditDialog(page)
    const ownerSection = dialog.getByRole('region', { name: 'Owner' })
    await expect(ownerSection.getByText('This organization has no owner yet')).toBeVisible()
    backend.owners['t-1'] = makeOwner({
      tenant_id: 't-1',
      name: 'Dona Maria',
      email: 'maria@empresa.com',
    })

    await ownerSection.locator('#owner-name').fill('Outra Pessoa')
    await ownerSection.locator('#owner-email').fill('outra@empresa.com')
    await ownerSection.locator('#owner-password').fill('senha-inicial')
    await ownerSection.getByRole('button', { name: 'Create owner' }).click()

    await expect(ownerSection.getByText('This organization already has an owner')).toBeVisible()
  })

  test('resets the owner password', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme' })],
      owners: {
        't-1': makeOwner({ tenant_id: 't-1', name: 'Dona Maria', email: 'maria@empresa.com' }),
      },
    })

    const dialog = await openEditDialog(page)
    const ownerSection = dialog.getByRole('region', { name: 'Owner' })
    await expect(ownerSection.getByText('maria@empresa.com')).toBeVisible()
    await ownerSection.getByRole('button', { name: 'Reset password' }).click()

    const resetDialog = page.getByRole('dialog', { name: 'Reset owner password' })
    await expect(resetDialog).toBeVisible()
    await resetDialog.locator('#owner-new-password').fill('abc')
    await resetDialog.getByRole('button', { name: 'Reset password' }).click()
    await expect(resetDialog.getByText('Password must be at least 8 characters')).toBeVisible()
    expect(
      backend.requests.some((r) => r.method === 'PUT' && r.path.endsWith('/owner/password'))
    ).toBe(false)

    await resetDialog.locator('#owner-new-password').fill('nova-senha-1')
    await resetDialog.getByRole('button', { name: 'Reset password' }).click()
    await expect(resetDialog).toBeHidden()

    const put = backend.requests
      .filter((r) => r.method === 'PUT' && r.path.endsWith('/owner/password'))
      .pop()
    expect(put?.body).toEqual({ password: 'nova-senha-1' })
    await expect(page.getByText('nova-senha-1')).toHaveCount(0)
    await expect(ownerSection.locator('#owner-new-password')).toHaveCount(0)
  })

  test('deactivates and reactivates the owner with confirmation', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme' })],
      owners: {
        't-1': makeOwner({ tenant_id: 't-1', name: 'Dona Maria', email: 'maria@empresa.com' }),
      },
    })

    const dialog = await openEditDialog(page)
    const ownerSection = dialog.getByRole('region', { name: 'Owner' })
    await expect(ownerSection.getByText('Active', { exact: true })).toBeVisible()

    await ownerSection.getByRole('button', { name: 'Deactivate' }).click()
    const confirmOff = page.getByRole('alertdialog')
    await expect(confirmOff.getByText('Deactivate owner', { exact: true })).toBeVisible()
    await confirmOff.getByRole('button', { name: 'Deactivate' }).click()
    await expect(confirmOff).toBeHidden()
    await expect(ownerSection.getByText('Inactive', { exact: true })).toBeVisible()

    await ownerSection.getByRole('button', { name: 'Reactivate' }).click()
    const confirmOn = page.getByRole('alertdialog')
    await expect(confirmOn.getByText('Reactivate owner', { exact: true })).toBeVisible()
    await confirmOn.getByRole('button', { name: 'Reactivate' }).click()
    await expect(confirmOn).toBeHidden()
    await expect(ownerSection.getByText('Active', { exact: true })).toBeVisible()

    const statusPuts = backend.requests
      .filter((r) => r.method === 'PUT' && r.path.endsWith('/owner/status'))
      .map((r) => r.body)
    expect(statusPuts).toEqual([{ status: 'inactive' }, { status: 'active' }])
  })

  test('places the status chip on the owner name row in active and inactive states', async ({ page }) => {
    await mockTenantsBackend(page, {
      tenants: [makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme' })],
      owners: {
        't-1': makeOwner({ tenant_id: 't-1', name: 'Dona Maria', email: 'maria@empresa.com' }),
      },
    })

    const dialog = await openEditDialog(page)
    await expectOwnerLayout(dialog, 'Active')

    const ownerSection = dialog.getByRole('region', { name: 'Owner' })
    await ownerSection.getByRole('button', { name: 'Deactivate' }).click()
    const confirm = page.getByRole('alertdialog')
    await confirm.getByRole('button', { name: 'Deactivate' }).click()
    await expect(confirm).toBeHidden()
    await expect(ownerSection.getByText('Inactive', { exact: true })).toBeVisible()

    await expectOwnerLayout(dialog, 'Inactive')
  })

  test('truncates a long owner name without pushing the status chip out of the row', async ({ page }) => {
    const longName =
      'Maria Aparecida de Oliveira Albuquerque dos Santos Ferreira Nascimento Silva'
    await mockTenantsBackend(page, {
      tenants: [makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme' })],
      owners: {
        't-1': makeOwner({ tenant_id: 't-1', name: longName, email: 'maria@empresa.com' }),
      },
    })

    const dialog = await openEditDialog(page)
    const ownerSection = dialog.getByRole('region', { name: 'Owner' })
    const name = ownerSection.getByText(longName, { exact: true })
    const chip = ownerSection.getByText('Active', { exact: true })
    const nameRow = chip.locator('xpath=..')

    await dialog.evaluate(async (element) => {
      await Promise.all(element.getAnimations().map((animation) => animation.finished))
    })

    const nameBox = await boxOf(name)
    const chipBox = await boxOf(chip)
    const rowBox = await boxOf(nameRow)

    const textStyle = await name.evaluate((el) => {
      const style = getComputedStyle(el)
      return {
        overflow: style.overflow,
        textOverflow: style.textOverflow,
        whiteSpace: style.whiteSpace,
        truncated: el.scrollWidth > el.clientWidth,
      }
    })
    expect(textStyle).toEqual({
      overflow: 'hidden',
      textOverflow: 'ellipsis',
      whiteSpace: 'nowrap',
      truncated: true,
    })

    const centerY = (box: { y: number; height: number }) => box.y + box.height / 2
    const right = (box: { x: number; width: number }) => box.x + box.width
    expect(Math.abs(centerY(chipBox) - centerY(nameBox))).toBeLessThanOrEqual(2)
    expect(chipBox.x).toBeGreaterThanOrEqual(right(nameBox))
    expect(Math.abs(right(chipBox) - right(rowBox))).toBeLessThanOrEqual(2)
  })
})
