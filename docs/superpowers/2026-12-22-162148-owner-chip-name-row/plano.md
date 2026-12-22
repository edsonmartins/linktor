# Chip de Status do Owner na Linha do Nome — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Mover o `<Badge>` de status (`Ativo`/`Inativo`) do card do owner da linha dos botões de ação para a linha do nome do owner, alinhado à direita.

**Architecture:** Duas mudanças de arquivo, em ordem TDD. Primeiro, um novo teste Playwright em `e2e/tenants-owner.spec.ts` mede os bounding boxes de chip, nome, e-mail e botões com o backend mockado, nos estados ativo e inativo (fica vermelho contra o layout atual). Depois, alteração exclusivamente de markup/Tailwind dentro do card do owner em `owner-section.tsx`: o card deixa de ser uma linha flex (identidade + ações) e passa a ser uma coluna (`space-y-3`): bloco de identidade com uma linha flex `justify-between` contendo nome (truncável) e badge (`shrink-0`), seguida do e-mail; depois o grupo de botões existente, sem mudanças de handler, texto ou variante. O teste fica verde.

**Tech Stack:** Next.js 16 + React 19 + TypeScript + Tailwind CSS + shadcn/ui (`Badge`, `Button`); verificação com `tsc` e Playwright (Chromium).

## Global Constraints

- Alterar somente o layout do card do owner em `web/admin/src/app/(dashboard)/tenants/components/owner-section.tsx` e adicionar cobertura de posicionamento em `web/admin/e2e/tenants-owner.spec.ts`; os 5 testes existentes do e2e permanecem inalterados.
- O `<Badge>` de status sai do grupo de botões e passa a compartilhar a linha do nome (`<p className="font-medium">{owner.name}</p>`), alinhado à direita; o e-mail permanece logo abaixo do nome.
- Os botões de ação (Editar, Redefinir senha, Desativar/Reativar) formam o grupo abaixo, sem alteração de comportamento.
- Variantes do badge permanecem `success` quando ativo e `secondary` quando inativo; os toggles Desativar/Reativar permanecem idênticos em comportamento.
- Nenhum outro elemento do modal ou da página é alterado; não alterar comportamento, textos, i18n ou rotas.
- Tailwind consistente com o arquivo existente; sem novas dependências.
- Comandos de verificação rodam a partir de `web/admin`; baseline atual: `npx tsc --noEmit` limpo e `npx playwright test e2e/tenants-owner.spec.ts` com 5/5 passando. Ao final, o spec deve ter 6/6 passando.
- Não commitar nem fazer push: o implementador deixa as alterações não commitadas e o main agent commiteia.
- Não commitar o protótipo HTML externo ao repositório (`E:\projetos\linktor\prototipo-owner-chip.html`).

---

## Phase 1: Cobertura e2e de posicionamento

> **Execution:** non-blocking — level 1 of the dependency graph. 1 task, one subagent, dispatched immediately.

### Task 1: Teste e2e de posicionamento do chip (bounding boxes)

**Depends on:** []

**Files:**
- Modify: `web/admin/e2e/tenants-owner.spec.ts` — adiciona `type Locator` ao import, dois helpers após `openEditDialog` e um novo teste ao final do `test.describe`; único arquivo escrito por esta task.

**Verify:** a partir de `web/admin`:
- `npx tsc --noEmit` — expected: sem saída/erros.
- `npx playwright test e2e/tenants-owner.spec.ts` — expected: `5 passed, 1 failed`; a única falha é o novo teste de posicionamento, pois o layout atual mantém o chip no grupo de botões (red esperado; os 5 testes existentes continuam passando).

**Interfaces:**
- Consumes: helpers existentes `setupSuperAdminAuth`, `makeTenant`, `makeOwner`, `mockTenantsBackend`, `openEditDialog`, e os textos em inglês do locale fixado (`Dona Maria`, `maria@empresa.com`, `Active`, `Inactive`, `Edit`, `Reset password`, `Deactivate`, `Reactivate`).
- Produces: `boxOf(locator: Locator)` e `expectOwnerLayout(dialog: Locator, status: 'Active' | 'Inactive')`; teste `places the status chip on the owner name row in active and inactive states`. A Task 2 valida contra esse teste.

- [ ] **Step 1: Registrar a baseline**

Run (em `web/admin`):
```powershell
npx tsc --noEmit
npx playwright test e2e/tenants-owner.spec.ts
```
Expected: `tsc` sem saída; Playwright `5 passed`. Se já houver falha, registrá-la antes de editar.

- [ ] **Step 2: Adicionar o tipo `Locator` ao import**

Em `web/admin/e2e/tenants-owner.spec.ts`, linha 1, trocar:

```ts
import { test, expect, type Page } from '@playwright/test'
```

por:

```ts
import { test, expect, type Locator, type Page } from '@playwright/test'
```

- [ ] **Step 3: Adicionar os helpers de layout após `openEditDialog`**

Inserir imediatamente após o fechamento de `openEditDialog` (linha 15) e antes de `test.describe`:

```ts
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
```

- [ ] **Step 4: Adicionar o novo teste ao final do `test.describe`**

Inserir ao final de `test.describe('Tenant owner management', ...)`, após o teste `deactivates and reactivates the owner with confirmation` (linha 167), antes do fechamento `})`:

```ts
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
```

- [ ] **Step 5: Rodar e registrar o red esperado**

Run (em `web/admin`):
```powershell
npx tsc --noEmit
npx playwright test e2e/tenants-owner.spec.ts
```
Expected: `tsc` sem saída; Playwright `5 passed, 1 failed`. A falha deve ser no teste `places the status chip on the owner name row in active and inactive states` (asserção de posição do chip contra o layout atual). Se a falha for por outro motivo (ex.: seletor inexistente), corrigir o teste antes de encerrar a task.

- [ ] **Step 6: Reportar e deixar as alterações não commitadas**

Não executar `git commit` nem `git push`. Reportar a saída do Step 5.

---

## Phase 2: Card do owner

> **Execution:** non-blocking — level 2 of the dependency graph. 1 task, one subagent, dispatched as soon as Task 1 is approved and committed.

### Task 2: Badge de status na linha do nome do owner

**Depends on:** [1] — só inicia depois que o teste de posicionamento da Task 1 existe no branch; a alteração de layout precisa deixá-lo verde.

**Files:**
- Modify: `web/admin/src/app/(dashboard)/tenants/components/owner-section.tsx:229-280` — único arquivo escrito por esta task.

**Verify:** a partir de `web/admin`:
- `npx tsc --noEmit` — expected: sem saída/erros.
- `npx playwright test e2e/tenants-owner.spec.ts` — expected: `6 passed` (os 5 testes existentes + o teste de posicionamento da Task 1 nos estados ativo e inativo).

**Interfaces:**
- Consumes: `OwnerSection({ tenantId }: { tenantId: string })`, `Badge` de `@/components/ui/badge`, `Button` de `@/components/ui/button`, `isActive = owner.status === 'active'`, chaves de tradução `t('statusActive')`, `t('statusInactive')`, `t('resetPassword')`, `t('deactivate')`, `t('reactivate')` e `tCommon('edit')`; o teste `places the status chip on the owner name row in active and inactive states` da Task 1.
- Produces: mesmo export `OwnerSection({ tenantId }: { tenantId: string })`; nenhum símbolo novo.

- [ ] **Step 1: Confirmar o red da Task 1**

Run (em `web/admin`):
```powershell
npx tsc --noEmit
npx playwright test e2e/tenants-owner.spec.ts
```
Expected: `tsc` sem saída; Playwright `5 passed, 1 failed` (falha no teste de posicionamento). Se já estiver `6 passed`, o layout já está aplicado — não reaplicar.

- [ ] **Step 2: Substituir o card do owner (linhas 229-280)**

No arquivo `web/admin/src/app/(dashboard)/tenants/components/owner-section.tsx`, substituir o bloco atual:

```tsx
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-md border p-3">
        <div className="min-w-0">
          <p className="font-medium">{owner.name}</p>
          <p className="text-sm text-muted-foreground">{owner.email}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant={isActive ? 'success' : 'secondary'}>
            {isActive ? t('statusActive') : t('statusInactive')}
          </Badge>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              setEditName(owner.name)
              setEditEmail(owner.email)
              setEditError('')
              setEditOpen(true)
            }}
          >
            <Pencil className="mr-2 h-4 w-4" />
            {tCommon('edit')}
          </Button>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              setNewPassword('')
              setResetError('')
              setResetOpen(true)
            }}
          >
            <KeyRound className="mr-2 h-4 w-4" />
            {t('resetPassword')}
          </Button>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => setConfirmStatusOpen(true)}
            disabled={statusMutation.isPending}
          >
            {isActive ? (
              <UserX className="mr-2 h-4 w-4" />
            ) : (
              <UserCheck className="mr-2 h-4 w-4" />
            )}
            {isActive ? t('deactivate') : t('reactivate')}
          </Button>
        </div>
      </div>
```

pelo bloco:

```tsx
      <div className="space-y-3 rounded-md border p-3">
        <div className="min-w-0">
          <div className="flex items-center justify-between gap-3">
            <p className="min-w-0 truncate font-medium">{owner.name}</p>
            <Badge className="shrink-0" variant={isActive ? 'success' : 'secondary'}>
              {isActive ? t('statusActive') : t('statusInactive')}
            </Badge>
          </div>
          <p className="text-sm text-muted-foreground">{owner.email}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              setEditName(owner.name)
              setEditEmail(owner.email)
              setEditError('')
              setEditOpen(true)
            }}
          >
            <Pencil className="mr-2 h-4 w-4" />
            {tCommon('edit')}
          </Button>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              setNewPassword('')
              setResetError('')
              setResetOpen(true)
            }}
          >
            <KeyRound className="mr-2 h-4 w-4" />
            {t('resetPassword')}
          </Button>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => setConfirmStatusOpen(true)}
            disabled={statusMutation.isPending}
          >
            {isActive ? (
              <UserX className="mr-2 h-4 w-4" />
            ) : (
              <UserCheck className="mr-2 h-4 w-4" />
            )}
            {isActive ? t('deactivate') : t('reactivate')}
          </Button>
        </div>
      </div>
```

- [ ] **Step 3: Verificar o green**

Run (em `web/admin`):
```powershell
npx tsc --noEmit
npx playwright test e2e/tenants-owner.spec.ts
```
Expected: `tsc` sem saída; Playwright `6 passed`, incluindo o teste de bounding boxes nos estados ativo e inativo.

- [ ] **Step 4: Reportar e deixar as alterações não commitadas**

Não executar `git commit` nem `git push`. Reportar a saída do Step 3.
