import { test, expect } from '@playwright/test'
import { setupSuperAdminAuth, makeTenant, mockTenantsBackend } from './helpers'

test.describe('Tenants management', () => {
  test.beforeEach(async ({ page }) => {
    await setupSuperAdminAuth(page)
  })

  test('lists tenants with pagination, status filter and search', async ({ page }) => {
    const tenants = Array.from({ length: 20 }, (_, i) =>
      makeTenant({
        id: `t-${i + 1}`,
        name: `Tenant ${String(i + 1).padStart(2, '0')}`,
        slug: `tenant-${String(i + 1).padStart(2, '0')}`,
      })
    )
    tenants.push(
      makeTenant({ id: 't-21', name: 'Zeta Suspended', slug: 'zeta-suspended', status: 'suspended' })
    )
    const backend = await mockTenantsBackend(page, { tenants })

    await page.goto('/tenants')
    await expect(page.getByRole('heading', { name: 'Organizations' })).toBeVisible({ timeout: 15000 })
    await expect(page.getByRole('cell', { name: 'Tenant 01' })).toBeVisible()
    await expect(page.getByRole('columnheader', { name: 'Name' })).toBeVisible()

    await page.getByRole('button', { name: 'Next', exact: true }).click()
    await expect(page.getByRole('cell', { name: 'Zeta Suspended' })).toBeVisible()
    expect(backend.requests.some((r) => r.method === 'GET' && r.query.page === '2')).toBe(true)

    await page.getByRole('combobox', { name: 'Filter by status' }).click()
    await page.getByRole('option', { name: 'Inactive' }).click()
    await expect
      .poll(() =>
        backend.requests.some(
          (r) => r.method === 'GET' && r.query.status === 'suspended' && r.query.page === '1'
        )
      )
      .toBe(true)
    await expect(page.getByRole('cell', { name: 'Zeta Suspended' })).toBeVisible()

    await page.getByPlaceholder('Search by name or slug').fill('zeta-suspended')
    await page.getByPlaceholder('Search by name or slug').press('Enter')
    await expect
      .poll(() =>
        backend.requests.some(
          (r) =>
            r.method === 'GET' &&
            r.query.q === 'zeta-suspended' &&
            r.query.status === 'suspended' &&
            r.query.page === '1'
        )
      )
      .toBe(true)

    await page.getByRole('combobox', { name: 'Filter by status' }).click()
    await page.getByRole('option', { name: 'All statuses' }).click()
    await page.getByPlaceholder('Search by name or slug').fill('Tenant 01')
    await page.getByPlaceholder('Search by name or slug').press('Enter')
    await expect
      .poll(() =>
        backend.requests.some(
          (r) =>
            r.method === 'GET' &&
            r.query.q === 'Tenant 01' &&
            !r.query.status &&
            r.query.page === '1'
        )
      )
      .toBe(true)
    await expect(page.getByRole('cell', { name: 'Tenant 01' })).toBeVisible()
  })

  test('shows empty, error and forbidden states', async ({ page }) => {
    const backend = await mockTenantsBackend(page, { tenants: [] })
    backend.listError = { status: 500, message: 'boom' }
    await page.goto('/tenants')
    await expect(page.getByText('Could not load organizations.')).toBeVisible({ timeout: 15000 })

    backend.listError = null
    await page.getByRole('button', { name: 'Retry' }).click()
    await expect(page.getByText('No organizations found')).toBeVisible()

    backend.listError = { status: 403, message: 'Forbidden' }
    await page.getByRole('button', { name: 'Refresh' }).click()
    await expect(page.getByText('Access denied', { exact: true })).toBeVisible()
  })

  test('creates a tenant, highlights slug conflict and shows 400 errors', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [makeTenant({ id: 't-1', name: 'Existing', slug: 'taken' })],
    })
    await page.goto('/tenants')
    await expect(page.getByRole('cell', { name: 'Existing' })).toBeVisible({ timeout: 15000 })

    await page.getByRole('button', { name: 'New organization' }).click()
    const dialog = page.getByRole('dialog', { name: 'New organization' })
    await expect(dialog).toBeVisible()
    await dialog.locator('#tenant-name').fill('Empresa Nova')
    await dialog.locator('#tenant-slug').fill('taken')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog.getByText('This slug is already in use')).toBeVisible()
    expect(backend.tenants).toHaveLength(1)

    await dialog.locator('#tenant-name').fill('a'.repeat(256))
    await dialog.locator('#tenant-slug').fill('empresa-nova')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog.getByText('name is too long')).toBeVisible()

    await dialog.locator('#tenant-name').fill('Empresa Nova')
    await dialog.getByRole('button', { name: 'Add setting' }).click()
    await dialog.getByLabel('Key').fill('tier')
    await dialog.getByLabel('Value').fill('gold')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toBeHidden()

    const post = backend.requests
      .filter((r) => r.method === 'POST' && r.path === '/admin/tenants')
      .pop()
    expect(post?.body).toEqual({
      name: 'Empresa Nova',
      slug: 'empresa-nova',
      settings: { tier: 'gold' },
    })
    const created = backend.tenants.find((t) => t.slug === 'empresa-nova')
    expect(created?.plan).toBe('free')
    expect(created?.status).toBe('active')
    await expect(page.getByRole('cell', { name: 'Empresa Nova' })).toBeVisible()
  })

  test('edits name, status and settings without sending the slug', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [
        makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme', settings: { region: 'br' } }),
      ],
    })
    await page.goto('/tenants')
    const row = page.getByRole('row').filter({ hasText: 'Acme Corp' })
    await expect(row).toBeVisible({ timeout: 15000 })
    await row.getByRole('button', { name: 'Edit' }).click()

    const dialog = page.getByRole('dialog', { name: 'Edit organization' })
    await expect(dialog.locator('#tenant-slug')).toHaveValue('acme')
    await expect(dialog.locator('#tenant-slug')).toBeDisabled()
    await dialog.locator('#tenant-name').fill('Acme Renamed')
    await dialog.getByRole('combobox').click()
    await page.getByRole('option', { name: 'Suspended', exact: true }).click()
    await dialog.getByLabel('Value').fill('us')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toBeHidden()

    const put = backend.requests.filter((r) => r.method === 'PUT').pop()
    expect(put?.path).toBe('/admin/tenants/t-1')
    expect(put?.body).toEqual({
      name: 'Acme Renamed',
      status: 'suspended',
      settings: { region: 'us' },
    })
    await expect(
      page.getByRole('row').filter({ hasText: 'Acme Renamed' }).getByText('Suspended')
    ).toBeVisible()
  })

  test('edits only the changed fields', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [
        makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme', settings: { region: 'br' } }),
      ],
    })
    await page.goto('/tenants')
    const row = page.getByRole('row').filter({ hasText: 'Acme Corp' })
    await expect(row).toBeVisible({ timeout: 15000 })
    await row.getByRole('button', { name: 'Edit' }).click()

    const dialog = page.getByRole('dialog', { name: 'Edit organization' })
    await dialog.locator('#tenant-name').fill('Acme 2')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toBeHidden()

    const put = backend.requests.filter((r) => r.method === 'PUT').pop()
    expect(put?.body).toEqual({ name: 'Acme 2' })
  })

  test('inactivates and reactivates a tenant after confirmation', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme', status: 'active' })],
    })
    await page.goto('/tenants')
    const row = page.getByRole('row').filter({ hasText: 'Acme Corp' })
    await expect(row).toBeVisible({ timeout: 15000 })

    await row.getByRole('button', { name: 'Deactivate' }).click()
    const offDialog = page.getByRole('alertdialog')
    await expect(offDialog.getByText('Deactivate organization', { exact: true })).toBeVisible()
    await offDialog.getByRole('button', { name: 'Deactivate' }).click()
    await expect(offDialog).toBeHidden()
    await expect(row.getByText('Suspended', { exact: true })).toBeVisible()
    expect(backend.requests.filter((r) => r.method === 'PUT').pop()?.body).toEqual({
      status: 'suspended',
    })

    await row.getByRole('button', { name: 'Reactivate' }).click()
    const onDialog = page.getByRole('alertdialog')
    await expect(onDialog.getByText('Reactivate organization', { exact: true })).toBeVisible()
    await onDialog.getByRole('button', { name: 'Reactivate' }).click()
    await expect(onDialog).toBeHidden()
    await expect(row.getByText('Active', { exact: true })).toBeVisible()
    expect(backend.requests.filter((r) => r.method === 'PUT').pop()?.body).toEqual({
      status: 'active',
    })
  })
})