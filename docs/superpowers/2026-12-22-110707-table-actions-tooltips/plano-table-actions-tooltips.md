# Table Actions Tooltips Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Mostrar um tooltip com o nome da ação em todo botão só-ícone da coluna AÇÕES das 5 data-tables de `web/admin`, mantendo/criando `aria-label` igual ao rótulo do tooltip.

**Architecture:** Cinco mudanças de UI independentes, uma por arquivo, sem componente compartilhado e sem chaves i18n novas, mais uma task de e2e (`e2e/roles.spec.ts`) que atualiza dois seletores para o nome acessível `Edit` depois da mudança de Roles. Cada botão existente é envolvido inline em `SimpleTooltip` de `@/components/ui/tooltip` (o `TooltipProvider` global com `delayDuration={300}` já existe em `src/components/providers.tsx`; nenhum provider novo). Canned responses e Roles adicionam `const tCommon = useTranslations('common')` no componente da lista; Roles remove o `title` nativo errado do `Pencil`; Canned responses e Roles ganham `aria-label`; Knowledge Items mantém inglês fixo. Nada fora da coluna AÇÕES muda (exceto os 2 seletores de e2e decididos pelo usuário).

**Tech Stack:** Next.js 16 (App Router, client components), React 19, TypeScript 5.7, next-intl 4.8, lucide-react 0.468, Radix Tooltip via `SimpleTooltip`, Tailwind CSS, Playwright 1.58 (e2e), npm.

## Global Constraints

- Todo ícone da coluna AÇÕES das data-tables: **1.** Mostra tooltip com o nome da ação via `SimpleTooltip` (componente existente; sem criar abstração nova). **2.** Carrega `aria-label` igual ao rótulo do tooltip (nome acessível preservado). **3.** O rótulo usa chaves i18n **existentes** (sem chaves novas), exceto Knowledge Items, que mantém inglês fixo como o restante do arquivo.
- `SimpleTooltip` vem de `@/components/ui/tooltip`; o `TooltipProvider` global (`delayDuration={300}`) já está em `src/components/providers.tsx` — não adicionar provider novo, não alterar `tooltip.tsx` nem `providers.tsx`.
- Chaves i18n reutilizadas (confirmadas em `en.json`, `pt-BR.json` e `es.json`): `common.edit` / `common.delete` (Canned responses e Roles), `tenants.actions.edit` / `tenants.actions.deactivate` / `tenants.actions.reactivate` (Tenants), `sandboxAllowlist.remove` via `t('remove')` (Sandbox allowlist). Nenhuma chave nova.
- Knowledge Items (`knowledge-item-table.tsx`): manter inglês fixo — tooltip `content="Edit"` / `content="Delete"` e `aria-label="Edit"` / `aria-label="Delete"`.
- Canned responses (`canned-responses/page.tsx`): adicionar `const tCommon = useTranslations('common')` em `CannedResponsesPage` (hoje só `const t = useTranslations('canned')`), envolver os 2 botões com `SimpleTooltip` (`tCommon('edit')` / `tCommon('delete')`) e **adicionar `aria-label`** nos 2 botões.
- Roles (`roles/page.tsx`): adicionar `const tCommon = useTranslations('common')` em `RolesPage` (hoje só `const t = useTranslations('roles')`), **remover o `title` nativo errado** do `Pencil` (`title={r.is_system ? t('systemReadonly') : t('save')}`), envolver os 2 botões com `SimpleTooltip` (`tCommon('edit')` / `tCommon('delete')`) e **adicionar `aria-label`** nos 2 botões. O nome acessível do `Pencil` passa a ser `Edit` (e do `Trash2`, `Delete`); a Task 6 atualiza os dois seletores de `e2e/roles.spec.ts` que dependiam do `title` antigo.
- Tenants (`tenants/page.tsx`): envolver os 3 botões com `SimpleTooltip content={t('actions.edit' | 'actions.deactivate' | 'actions.reactivate')}`; `aria-label` existente preservado (é o mesmo rótulo).
- Sandbox allowlist (`sandbox-allowlist/page.tsx`): envolver o botão `Trash2` com `SimpleTooltip content={t('remove')}`; `aria-label={t('remove')}` existente preservado.
- Fora de escopo (não tocar): demais controles só-ícone fora da coluna AÇÕES (refresh, filter, eye, copy, menus "..." de cards, etc.); chevron de navegação de `campaigns/page.tsx`; componente compartilhado (ex.: `IconAction`) — a abordagem é inline; `web/landing`; `web/passkey-extension`.
- e2e intacto EXCETO os dois seletores de `e2e/roles.spec.ts` atualizados para o nome acessível `Edit` (decisão do usuário, 2026-12-22; spec emendada em `e950dd8`): nenhum outro arquivo de `web/admin/e2e/` é criado ou alterado; `e2e/tenants.spec.ts` e `e2e/knowledge-base.spec.ts` devem permanecer verdes com os nomes acessíveis inalterados; a asserção `System roles cannot be edited` dentro do diálogo (`e2e/roles.spec.ts`, ~linha 257) é mantida.
- Sem testes unitários: `web/admin` não tem infraestrutura de unit tests (só Playwright e2e); nenhum teste novo é criado.
- `npm run build` (Next) é a verificação final obrigatória de typecheck da spec. Build e e2e de fechamento ficam no `## Final Verification (controller only)`; as Tasks 1-5 (código) não sobem dev server porque rodam em paralelo e compartilham `.next`. Só a Task 6 (e2e, depois da Task 4 commitada) e o Final Verification rodam Playwright, sempre em porta livre (3200; a 3000 está ocupada neste host) com config temporária fora do repo.
- Só o controlador commita, e apenas o arquivo único listado em `Files:` de cada task; o arquivo deste plano não entra nos commits das tasks.
- `tsconfig.json` não ativa `noUnusedLocals` e `web/admin` não tem ESLint instalado/configurado; cada task confere os imports manualmente (o único import novo é `SimpleTooltip`, e deve estar usado).

## Verification Baseline (observado em 2026-12-22 na branch `feat/table-actions-tooltips`, HEAD `e950dd8f`; código inalterado desde `09817e84`)

- `npx tsc --noEmit` em `web/admin`: exit 0, sem saída.
- `npm run build` em `web/admin` com `NEXT_PUBLIC_API_URL=http://localhost:8081/api/v1` e `NEXT_PUBLIC_WS_URL=ws://localhost:8081/api/v1/ws` (valores do `.env.example`; `next.config.ts` exige ambos em build de produção): exit 0, `✓ Compiled successfully in 2.9s`, `Finished TypeScript in 8.1s`, `Generating static pages ... (29/29)`.
- Porta 3000 ocupada neste host (listener PID 49632, container local de deploy); portas 3100 e 3200 livres. Baselines e2e obtidos com dev server em `--port 3200` via config temporária FORA do repo em `%TEMP%\linktor-pw-tooltips\playwright.port3200.cjs` (conteúdo no Final Verification), `reuseExistingServer: false`, `env: { ...process.env, NEXT_PUBLIC_SHOW_DEMO_CREDENTIALS: 'true' }`.
- Baselines e2e nessa config: `e2e/tenants.spec.ts` = `6 passed`; `e2e/knowledge-base.spec.ts` = `4 passed`; juntos = `10 passed (26.1s)`. Specs extras afetados: `e2e/canned-responses.spec.ts` = `6 passed`; `e2e/sandbox-allowlist.spec.ts` = `4 passed`; `e2e/roles.spec.ts` = `7 passed` (os três juntos: `17 passed (29.1s)`). O baseline de `roles.spec.ts` foi com os seletores antigos baseados no `title` e o código antigo; após a Task 6 os mesmos 7 testes devem passar com `{ name: 'Edit' }` contra o código novo (ver seção seguinte).
- Observação operacional: `next dev`/`npm run build` reescrevem o arquivo rastreado `web/admin/next-env.d.ts` (troca `.next/dev/types` por `.next/types`). Após os baselines foi restaurado com `git checkout -- web/admin/next-env.d.ts`. O controlador deve restaurá-lo antes de commitar se aparecer modificado e nunca commitá-lo.
- Sem testes unitários no admin (só Playwright e2e); nenhum comando de unit test foi executado porque não existe.

## Decisão do usuário para `e2e/roles.spec.ts` (spec emendada em `e950dd8`)

A Task 4 cumpre a spec: remove o `title` do `Pencil` e expõe `aria-label` `Edit`/`Delete` via `common.edit`/`common.delete`. Por precedência de nome acessível, `aria-label` substitui o `title` removido. O `e2e/roles.spec.ts` antigo localizava o `Pencil` por nomes que vinham só do `title`:

- linhas 216-217: `page.getByRole('row', { name: 'Support Agent' }).getByRole('button', { name: 'Save' }).click()` (teste `edits permissions of a custom role`)
- linhas 251-254: `page.getByRole('row', { name: 'Administrator' }).getByRole('button', { name: 'System roles cannot be edited' }).click()` (teste `system role opens read-only without save button`)

Decisão do usuário (2026-12-22, emenda da spec em `e950dd8`): atualizar esses dois seletores em `web/admin/e2e/roles.spec.ts` para o nome acessível novo `Edit` (Task 6, que tem `Depends on: [4]`), mantendo todas as demais asserções — inclusive `dialog.getByText('System roles cannot be edited')` (~linha 257), `{ name: 'Save', exact: true }` nos botões do diálogo (~linhas 230 e 259) e os `.getByRole('button').last()` (~linhas 286 e 306). Baseline atual com os seletores antigos e o código antigo: `7 passed`. Contra o código novo (Task 4) com os seletores antigos, a expectativa é `2 failed, 5 passed` (os dois testes acima); depois da Task 6, a expectativa é `7 passed`. O controlador roda `e2e/roles.spec.ts` no Final Verification junto com `tenants` e `knowledge-base`. Nenhum outro arquivo de e2e é tocado.

---

## Phase 1: Tooltips na coluna AÇÕES das 5 tabelas

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 5 tasks, one subagent each, dispatched as they become available.

### Task 1: Tenants — tooltip nos 3 botões de ação

**Depends on:** []

**Files:**
- Modify: `web/admin/src/app/(dashboard)/tenants/page.tsx` (imports lines 17-53; ações cell lines 234-267, botões internos 235-266)

**Verify:** Em `web/admin`: `npx tsc --noEmit` + o probe PowerShell read-only do Step 1 (não escreve arquivo). Esperado após a mudança: tsc exit 0 sem saída e `PROBE OK`; antes da mudança o probe falha (`probe failed: import { SimpleTooltip } ...`) e o tsc passa. O e2e `e2e/tenants.spec.ts` roda no Final Verification (controller).

**Commit (controller only):** O implementer deixa as mudanças sem commit. O controlador commita somente `web/admin/src/app/(dashboard)/tenants/page.tsx` após o retorno do implementer, antes do review da task.

**Interfaces:**
- Consumes: `SimpleTooltip` de `@/components/ui/tooltip` (props `{ content: React.ReactNode; children: React.ReactNode; side?: 'top' | 'right' | 'bottom' | 'left'; delayDuration?: number }`, já existente); chaves `tenants.actions.edit`, `tenants.actions.deactivate`, `tenants.actions.reactivate`.
- Produces: nenhuma mudança de API exportada. `TenantsPage` mantém o default export, os handlers (`setEditing`/`setFormOpen`/`setStatusTarget`) e os nomes acessíveis `Edit` / `Deactivate` / `Reactivate` (en) via `aria-label`, agora iguais ao texto do tooltip.

- [ ] **Step 1: Rodar os checks e registrar o baseline**

Run em `web/admin`:

```powershell
npx tsc --noEmit
$s = Get-Content -Raw -LiteralPath 'src/app/(dashboard)/tenants/page.tsx'
$needles = @(
  "import { SimpleTooltip } from '@/components/ui/tooltip'",
  "SimpleTooltip content={t('actions.edit')}",
  "SimpleTooltip content={t('actions.deactivate')}",
  "SimpleTooltip content={t('actions.reactivate')}",
  "aria-label={t('actions.edit')}",
  "aria-label={t('actions.deactivate')}",
  "aria-label={t('actions.reactivate')}"
)
foreach ($n in $needles) {
  if (([regex]::Matches($s, [regex]::Escape($n))).Count -ne 1) { throw "probe failed: $n" }
}
if (([regex]::Matches($s, [regex]::Escape('</SimpleTooltip>'))).Count -ne 3) { throw 'probe failed: expected 3 </SimpleTooltip>' }
'PROBE OK'
```

Expected: `npx tsc --noEmit` exit 0 sem saída; probe FAIL com `probe failed: import { SimpleTooltip } from '@/components/ui/tooltip'` (os wrappers ainda não existem). É um refactor visual preservando comportamento; não há red de teste existente — registre este baseline.

- [ ] **Step 2: Adicionar o import de `SimpleTooltip`**

Em `web/admin/src/app/(dashboard)/tenants/page.tsx`, depois da linha `import { EmptyArt } from '@/components/ui/empty-art'` (linha 47), adicione:

```tsx
import { SimpleTooltip } from '@/components/ui/tooltip'
```

- [ ] **Step 3: Envolver os 3 botões da célula AÇÕES**

No mesmo arquivo, substitua o conteúdo do `<div className="flex justify-end gap-1">` da célula AÇÕES (linhas 235-266) por:

```tsx
                            <div className="flex justify-end gap-1">
                              <SimpleTooltip content={t('actions.edit')}>
                                <Button
                                  variant="ghost"
                                  size="icon"
                                  aria-label={t('actions.edit')}
                                  onClick={() => {
                                    setEditing(tenant)
                                    setFormOpen(true)
                                  }}
                                >
                                  <Pencil className="h-4 w-4" />
                                </Button>
                              </SimpleTooltip>
                              {tenant.status === 'active' ? (
                                <SimpleTooltip content={t('actions.deactivate')}>
                                  <Button
                                    variant="ghost"
                                    size="icon"
                                    aria-label={t('actions.deactivate')}
                                    onClick={() => setStatusTarget(tenant)}
                                  >
                                    <Ban className="h-4 w-4" />
                                  </Button>
                                </SimpleTooltip>
                              ) : (
                                <SimpleTooltip content={t('actions.reactivate')}>
                                  <Button
                                    variant="ghost"
                                    size="icon"
                                    aria-label={t('actions.reactivate')}
                                    onClick={() => setStatusTarget(tenant)}
                                  >
                                    <RotateCcw className="h-4 w-4" />
                                  </Button>
                                </SimpleTooltip>
                              )}
                            </div>
```

O `<TableCell className="text-right">` (linha 234) e os `aria-label`/handlers permanecem iguais; só muda o envolvimento por `SimpleTooltip`.

- [ ] **Step 4: Rodar typecheck e probe**

Run em `web/admin`:

```powershell
npx tsc --noEmit
$s = Get-Content -Raw -LiteralPath 'src/app/(dashboard)/tenants/page.tsx'
$needles = @(
  "import { SimpleTooltip } from '@/components/ui/tooltip'",
  "SimpleTooltip content={t('actions.edit')}",
  "SimpleTooltip content={t('actions.deactivate')}",
  "SimpleTooltip content={t('actions.reactivate')}",
  "aria-label={t('actions.edit')}",
  "aria-label={t('actions.deactivate')}",
  "aria-label={t('actions.reactivate')}"
)
foreach ($n in $needles) {
  if (([regex]::Matches($s, [regex]::Escape($n))).Count -ne 1) { throw "probe failed: $n" }
}
if (([regex]::Matches($s, [regex]::Escape('</SimpleTooltip>'))).Count -ne 3) { throw 'probe failed: expected 3 </SimpleTooltip>' }
'PROBE OK'
```

Expected: tsc exit 0 sem saída e `PROBE OK`. Conferência manual de imports (sem ESLint/`noUnusedLocals`): `SimpleTooltip` é usado 3 vezes; nenhum outro import mudou.

- [ ] **Step 5: Reportar e deixar sem commit**

Reporte a saída do tsc e do probe. Não commite; o controlador commita só `web/admin/src/app/(dashboard)/tenants/page.tsx`.

### Task 2: Knowledge items — tooltip nos 2 botões de ação

**Depends on:** []

**Files:**
- Modify: `web/admin/src/app/(dashboard)/knowledge-base/components/knowledge-item-table.tsx` (imports lines 3-16; ações cell lines 131-146, botões internos 132-145)

**Verify:** Em `web/admin`: `npx tsc --noEmit` + o probe PowerShell read-only do Step 1 (não escreve arquivo). Esperado após a mudança: tsc exit 0 sem saída e `PROBE OK`; antes da mudança o probe falha (`probe failed: import { SimpleTooltip } ...`) e o tsc passa. O `e2e/knowledge-base.spec.ts` existente cobre só a lista `/knowledge-base` (não renderiza `KnowledgeItemTable`, usada em `/knowledge-base/[id]`); roda como não-regressão no Final Verification e a inspeção de hover fica lá também.

**Commit (controller only):** O implementer deixa as mudanças sem commit. O controlador commita somente `web/admin/src/app/(dashboard)/knowledge-base/components/knowledge-item-table.tsx` após o retorno do implementer, antes do review da task.

**Interfaces:**
- Consumes: `SimpleTooltip` de `@/components/ui/tooltip` (já existente); literais ingleses `"Edit"` / `"Delete"` (convenção do arquivo).
- Produces: nenhuma mudança de API exportada. `KnowledgeItemTable` mantém `KnowledgeItemTableProps` (`items`, `isLoading`, `searchQuery`, `onSearchChange`, `page`, `totalPages`, `onPageChange`, `onEdit`, `onDelete`); os 2 botões mantêm `aria-label` `"Edit"`/`"Delete"` e ganham tooltip com o mesmo texto.

- [ ] **Step 1: Rodar os checks e registrar o baseline**

Run em `web/admin`:

```powershell
npx tsc --noEmit
$s = Get-Content -Raw -LiteralPath 'src/app/(dashboard)/knowledge-base/components/knowledge-item-table.tsx'
$needles = @(
  "import { SimpleTooltip } from '@/components/ui/tooltip'",
  'SimpleTooltip content="Edit"',
  'SimpleTooltip content="Delete"',
  'aria-label="Edit"',
  'aria-label="Delete"'
)
foreach ($n in $needles) {
  if (([regex]::Matches($s, [regex]::Escape($n))).Count -ne 1) { throw "probe failed: $n" }
}
if (([regex]::Matches($s, [regex]::Escape('</SimpleTooltip>'))).Count -ne 2) { throw 'probe failed: expected 2 </SimpleTooltip>' }
'PROBE OK'
```

Expected: `npx tsc --noEmit` exit 0 sem saída; probe FAIL com `probe failed: import { SimpleTooltip } from '@/components/ui/tooltip'`. Regra de refactor visual: registre o baseline passante do tsc.

- [ ] **Step 2: Adicionar o import de `SimpleTooltip`**

Em `web/admin/src/app/(dashboard)/knowledge-base/components/knowledge-item-table.tsx`, depois do bloco `} from '@/components/ui/table'` (linha 15), adicione:

```tsx
import { SimpleTooltip } from '@/components/ui/tooltip'
```

- [ ] **Step 3: Envolver os 2 botões da célula AÇÕES**

No mesmo arquivo, substitua o `<div className="flex justify-end gap-1">` da célula AÇÕES (linhas 132-145) por:

```tsx
                    <div className="flex justify-end gap-1">
                      <SimpleTooltip content="Edit">
                        <Button variant="ghost" size="icon" onClick={() => onEdit(item)} aria-label="Edit">
                          <Pencil className="h-4 w-4" />
                        </Button>
                      </SimpleTooltip>
                      <SimpleTooltip content="Delete">
                        <Button
                          variant="ghost"
                          size="icon"
                          onClick={() => onDelete(item)}
                          aria-label="Delete"
                          className="text-destructive"
                        >
                          <Trash2 className="h-4 w-4" />
                        </Button>
                      </SimpleTooltip>
                    </div>
```

O `<TableCell>` (linha 131) e os handlers/classes permanecem iguais; os textos continuam em inglês fixo.

- [ ] **Step 4: Rodar typecheck e probe**

Run em `web/admin`:

```powershell
npx tsc --noEmit
$s = Get-Content -Raw -LiteralPath 'src/app/(dashboard)/knowledge-base/components/knowledge-item-table.tsx'
$needles = @(
  "import { SimpleTooltip } from '@/components/ui/tooltip'",
  'SimpleTooltip content="Edit"',
  'SimpleTooltip content="Delete"',
  'aria-label="Edit"',
  'aria-label="Delete"'
)
foreach ($n in $needles) {
  if (([regex]::Matches($s, [regex]::Escape($n))).Count -ne 1) { throw "probe failed: $n" }
}
if (([regex]::Matches($s, [regex]::Escape('</SimpleTooltip>'))).Count -ne 2) { throw 'probe failed: expected 2 </SimpleTooltip>' }
'PROBE OK'
```

Expected: tsc exit 0 sem saída e `PROBE OK`. Conferência manual de imports: `SimpleTooltip` é usado 2 vezes; nenhum outro import mudou.

- [ ] **Step 5: Reportar e deixar sem commit**

Reporte a saída do tsc e do probe. Não commite; o controlador commita só `web/admin/src/app/(dashboard)/knowledge-base/components/knowledge-item-table.tsx`.

### Task 3: Canned responses — tooltip, `aria-label` e namespace `common`

**Depends on:** []

**Files:**
- Modify: `web/admin/src/app/(dashboard)/canned-responses/page.tsx` (imports lines 3-42; `CannedResponsesPage` lines 44-47; ações cell lines 131-140)

**Verify:** Em `web/admin`: `npx tsc --noEmit` + o probe PowerShell read-only do Step 1 (não escreve arquivo). Esperado após a mudança: tsc exit 0 sem saída e `PROBE OK`; antes da mudança o probe falha (`probe failed: import { SimpleTooltip } ...`) e o tsc passa. O e2e `e2e/canned-responses.spec.ts` usa seletores posicionais (`row.getByRole('button').first()` / `.nth(1)`) e roda como não-regressão no Final Verification.

**Commit (controller only):** O implementer deixa as mudanças sem commit. O controlador commita somente `web/admin/src/app/(dashboard)/canned-responses/page.tsx` após o retorno do implementer, antes do review da task.

**Interfaces:**
- Consumes: `SimpleTooltip` de `@/components/ui/tooltip` (já existente); `useTranslations` de `next-intl` (já importado); chaves `common.edit` e `common.delete`.
- Produces: nenhuma mudança de API exportada. `CannedResponsesPage` mantém o default export e o `CannedDialog` (que continua com o próprio `useTranslations('canned')`); os 2 botões da tabela passam a expor nome acessível `tCommon('edit')`/`tCommon('delete')` e tooltip com o mesmo rótulo.

- [ ] **Step 1: Rodar os checks e registrar o baseline**

Run em `web/admin`:

```powershell
npx tsc --noEmit
$s = Get-Content -Raw -LiteralPath 'src/app/(dashboard)/canned-responses/page.tsx'
$needles = @(
  "import { SimpleTooltip } from '@/components/ui/tooltip'",
  "const tCommon = useTranslations('common')",
  "SimpleTooltip content={tCommon('edit')}",
  "SimpleTooltip content={tCommon('delete')}",
  "aria-label={tCommon('edit')}",
  "aria-label={tCommon('delete')}"
)
foreach ($n in $needles) {
  if (([regex]::Matches($s, [regex]::Escape($n))).Count -ne 1) { throw "probe failed: $n" }
}
if (([regex]::Matches($s, [regex]::Escape('</SimpleTooltip>'))).Count -ne 2) { throw 'probe failed: expected 2 </SimpleTooltip>' }
'PROBE OK'
```

Expected: `npx tsc --noEmit` exit 0 sem saída; probe FAIL com `probe failed: import { SimpleTooltip } from '@/components/ui/tooltip'`. Regra de refactor visual: registre o baseline passante do tsc.

- [ ] **Step 2: Adicionar o import de `SimpleTooltip`**

Em `web/admin/src/app/(dashboard)/canned-responses/page.tsx`, depois do bloco `} from '@/components/ui/table'` (linha 38), adicione:

```tsx
import { SimpleTooltip } from '@/components/ui/tooltip'
```

- [ ] **Step 3: Adicionar `tCommon` em `CannedResponsesPage`**

Na mesma função, substitua as linhas 44-47:

```tsx
export default function CannedResponsesPage() {
  const t = useTranslations('canned')
  const { toast } = useToast()
  const queryClient = useQueryClient()
```

por:

```tsx
export default function CannedResponsesPage() {
  const t = useTranslations('canned')
  const tCommon = useTranslations('common')
  const { toast } = useToast()
  const queryClient = useQueryClient()
```

Não adicione `tCommon` em `CannedDialog` (função na linha 184), que mantém apenas `const t = useTranslations('canned')`.

- [ ] **Step 4: Envolver os 2 botões e adicionar `aria-label`**

No mesmo arquivo, substitua a célula AÇÕES (linhas 131-140) por:

```tsx
                    <TableCell>
                      <div className="flex justify-end gap-1">
                        <SimpleTooltip content={tCommon('edit')}>
                          <Button
                            variant="ghost"
                            size="icon"
                            onClick={() => setEditing(c)}
                            aria-label={tCommon('edit')}
                          >
                            <Pencil className="h-4 w-4" />
                          </Button>
                        </SimpleTooltip>
                        <SimpleTooltip content={tCommon('delete')}>
                          <Button
                            variant="ghost"
                            size="icon"
                            onClick={() => setDeleting(c)}
                            aria-label={tCommon('delete')}
                          >
                            <Trash2 className="h-4 w-4 text-red-600 dark:text-red-400" />
                          </Button>
                        </SimpleTooltip>
                      </div>
                    </TableCell>
```

- [ ] **Step 5: Rodar typecheck e probe**

Run em `web/admin`:

```powershell
npx tsc --noEmit
$s = Get-Content -Raw -LiteralPath 'src/app/(dashboard)/canned-responses/page.tsx'
$needles = @(
  "import { SimpleTooltip } from '@/components/ui/tooltip'",
  "const tCommon = useTranslations('common')",
  "SimpleTooltip content={tCommon('edit')}",
  "SimpleTooltip content={tCommon('delete')}",
  "aria-label={tCommon('edit')}",
  "aria-label={tCommon('delete')}"
)
foreach ($n in $needles) {
  if (([regex]::Matches($s, [regex]::Escape($n))).Count -ne 1) { throw "probe failed: $n" }
}
if (([regex]::Matches($s, [regex]::Escape('</SimpleTooltip>'))).Count -ne 2) { throw 'probe failed: expected 2 </SimpleTooltip>' }
'PROBE OK'
```

Expected: tsc exit 0 sem saída e `PROBE OK`. Conferência manual de imports: `SimpleTooltip` é usado 2 vezes; `useTranslations` já era usado; nenhum outro import mudou.

- [ ] **Step 6: Reportar e deixar sem commit**

Reporte a saída do tsc e do probe. Não commite; o controlador commita só `web/admin/src/app/(dashboard)/canned-responses/page.tsx`.

### Task 4: Roles — tooltip, `aria-label`, remoção do `title` e namespace `common`

**Depends on:** []

**Files:**
- Modify: `web/admin/src/app/(dashboard)/roles/page.tsx` (imports lines 3-42; `RolesPage` lines 48-51; ações cell lines 125-141)

**Verify:** Em `web/admin`: `npx tsc --noEmit` + o probe PowerShell read-only do Step 1 (não escreve arquivo). Esperado após a mudança: tsc exit 0 sem saída e `PROBE OK`; antes da mudança o probe falha (`probe failed: import { SimpleTooltip } ...`) e o tsc passa. O e2e `e2e/roles.spec.ts` é atualizado na Task 6 (que depende desta task) e rodado lá e no Final Verification; a inspeção de hover fica no Final Verification.

**Commit (controller only):** O implementer deixa as mudanças sem commit. O controlador commita somente `web/admin/src/app/(dashboard)/roles/page.tsx` após o retorno do implementer, antes do review da task.

**Interfaces:**
- Consumes: `SimpleTooltip` de `@/components/ui/tooltip` (já existente); `useTranslations` de `next-intl` (já importado); chaves `common.edit` e `common.delete`.
- Produces: nenhuma mudança de API exportada. `RolesPage` mantém o default export e `RoleDialog` intacto; o botão `Pencil` perde o `title` nativo e ambos os botões passam a expor `aria-label` `tCommon('edit')`/`tCommon('delete')` com tooltip igual. A Task 6 atualiza os 2 seletores de `e2e/roles.spec.ts` (linhas 216-217 e 251-254) que dependiam do `title` (`Save` / `System roles cannot be edited`) para `{ name: 'Edit' }`.

- [ ] **Step 1: Rodar os checks e registrar o baseline**

Run em `web/admin`:

```powershell
npx tsc --noEmit
$s = Get-Content -Raw -LiteralPath 'src/app/(dashboard)/roles/page.tsx'
$needles = @(
  "import { SimpleTooltip } from '@/components/ui/tooltip'",
  "const tCommon = useTranslations('common')",
  "SimpleTooltip content={tCommon('edit')}",
  "SimpleTooltip content={tCommon('delete')}",
  "aria-label={tCommon('edit')}",
  "aria-label={tCommon('delete')}"
)
foreach ($n in $needles) {
  if (([regex]::Matches($s, [regex]::Escape($n))).Count -ne 1) { throw "probe failed: $n" }
}
if (([regex]::Matches($s, [regex]::Escape('</SimpleTooltip>'))).Count -ne 2) { throw 'probe failed: expected 2 </SimpleTooltip>' }
if (([regex]::Matches($s, [regex]::Escape('title={r.is_system'))).Count -ne 0) { throw 'probe failed: native title still present' }
'PROBE OK'
```

Expected: `npx tsc --noEmit` exit 0 sem saída; probe FAIL com `probe failed: import { SimpleTooltip } from '@/components/ui/tooltip'` (e `title={r.is_system` ainda presente). Registre este baseline.

- [ ] **Step 2: Adicionar o import de `SimpleTooltip`**

Em `web/admin/src/app/(dashboard)/roles/page.tsx`, depois do bloco `} from '@/components/ui/table'` (linha 38), adicione:

```tsx
import { SimpleTooltip } from '@/components/ui/tooltip'
```

- [ ] **Step 3: Adicionar `tCommon` em `RolesPage`**

Na mesma função, substitua as linhas 48-51:

```tsx
export default function RolesPage() {
  const t = useTranslations('roles')
  const { toast } = useToast()
  const queryClient = useQueryClient()
```

por:

```tsx
export default function RolesPage() {
  const t = useTranslations('roles')
  const tCommon = useTranslations('common')
  const { toast } = useToast()
  const queryClient = useQueryClient()
```

Não adicione `tCommon` em `RoleDialog` (função na linha 187), que mantém apenas `const t = useTranslations('roles')`.

- [ ] **Step 4: Remover o `title`, envolver os 2 botões e adicionar `aria-label`**

No mesmo arquivo, substitua a célula AÇÕES (linhas 125-141) por:

```tsx
                    <TableCell>
                      <div className="flex justify-end gap-1">
                        <SimpleTooltip content={tCommon('edit')}>
                          <Button
                            variant="ghost"
                            size="icon"
                            onClick={() => setEditing(r)}
                            aria-label={tCommon('edit')}
                          >
                            <Pencil className="h-4 w-4" />
                          </Button>
                        </SimpleTooltip>
                        {!r.is_system && (
                          <SimpleTooltip content={tCommon('delete')}>
                            <Button
                              variant="ghost"
                              size="icon"
                              onClick={() => setDeleting(r)}
                              aria-label={tCommon('delete')}
                            >
                              <Trash2 className="h-4 w-4 text-red-600 dark:text-red-400" />
                            </Button>
                          </SimpleTooltip>
                        )}
                      </div>
                    </TableCell>
```

O `title={r.is_system ? t('systemReadonly') : t('save')}` do `Pencil` é removido; `t('systemReadonly')` continua usado só no aviso do `RoleDialog` (linha 247) e `t('save')` no botão de salvar do dialog (linha 313), então os imports/uso de `t` permanecem válidos.

- [ ] **Step 5: Rodar typecheck e probe**

Run em `web/admin`:

```powershell
npx tsc --noEmit
$s = Get-Content -Raw -LiteralPath 'src/app/(dashboard)/roles/page.tsx'
$needles = @(
  "import { SimpleTooltip } from '@/components/ui/tooltip'",
  "const tCommon = useTranslations('common')",
  "SimpleTooltip content={tCommon('edit')}",
  "SimpleTooltip content={tCommon('delete')}",
  "aria-label={tCommon('edit')}",
  "aria-label={tCommon('delete')}"
)
foreach ($n in $needles) {
  if (([regex]::Matches($s, [regex]::Escape($n))).Count -ne 1) { throw "probe failed: $n" }
}
if (([regex]::Matches($s, [regex]::Escape('</SimpleTooltip>'))).Count -ne 2) { throw 'probe failed: expected 2 </SimpleTooltip>' }
if (([regex]::Matches($s, [regex]::Escape('title={r.is_system'))).Count -ne 0) { throw 'probe failed: native title still present' }
'PROBE OK'
```

Expected: tsc exit 0 sem saída e `PROBE OK`. Conferência manual de imports: `SimpleTooltip` é usado 2 vezes; `useTranslations` já era usado; nenhum outro import mudou; nenhum `title=` restou em botões da tabela (`title=` só aparece nos `<Header title={t('title')}>` do próprio arquivo).

- [ ] **Step 6: Reportar e deixar sem commit**

Reporte a saída do tsc e do probe. Não commite; o controlador commita só `web/admin/src/app/(dashboard)/roles/page.tsx`.

### Task 5: Sandbox allowlist — tooltip no botão remover

**Depends on:** []

**Files:**
- Modify: `web/admin/src/app/(dashboard)/sandbox-allowlist/page.tsx` (imports lines 5-35; botão Trash2 lines 218-226)

**Verify:** Em `web/admin`: `npx tsc --noEmit` + o probe PowerShell read-only do Step 1 (não escreve arquivo). Esperado após a mudança: tsc exit 0 sem saída e `PROBE OK`; antes da mudança o probe falha (`probe failed: import { SimpleTooltip } ...`) e o tsc passa. O e2e `e2e/sandbox-allowlist.spec.ts` localiza o botão pelo nome acessível `/Remover|Remove/i` vindo do `aria-label` preservado e roda como não-regressão no Final Verification.

**Commit (controller only):** O implementer deixa as mudanças sem commit. O controlador commita somente `web/admin/src/app/(dashboard)/sandbox-allowlist/page.tsx` após o retorno do implementer, antes do review da task.

**Interfaces:**
- Consumes: `SimpleTooltip` de `@/components/ui/tooltip` (já existente); chave `sandboxAllowlist.remove` via `t('remove')` (namespace `useTranslations('sandboxAllowlist')` já no arquivo).
- Produces: nenhuma mudança de API exportada. `SandboxAllowlistPage` mantém o default export; o botão `Trash2` mantém `aria-label={t('remove')}` e ganha tooltip com o mesmo rótulo.

- [ ] **Step 1: Rodar os checks e registrar o baseline**

Run em `web/admin`:

```powershell
npx tsc --noEmit
$s = Get-Content -Raw -LiteralPath 'src/app/(dashboard)/sandbox-allowlist/page.tsx'
$needles = @(
  "import { SimpleTooltip } from '@/components/ui/tooltip'",
  "SimpleTooltip content={t('remove')}",
  "aria-label={t('remove')}"
)
foreach ($n in $needles) {
  if (([regex]::Matches($s, [regex]::Escape($n))).Count -ne 1) { throw "probe failed: $n" }
}
if (([regex]::Matches($s, [regex]::Escape('</SimpleTooltip>'))).Count -ne 1) { throw 'probe failed: expected 1 </SimpleTooltip>' }
'PROBE OK'
```

Expected: `npx tsc --noEmit` exit 0 sem saída; probe FAIL com `probe failed: import { SimpleTooltip } from '@/components/ui/tooltip'`. Registre o baseline.

- [ ] **Step 2: Adicionar o import de `SimpleTooltip`**

Em `web/admin/src/app/(dashboard)/sandbox-allowlist/page.tsx`, depois do bloco `} from '@/components/ui/table'` (linha 20), adicione:

```tsx
import { SimpleTooltip } from '@/components/ui/tooltip'
```

- [ ] **Step 3: Envolver o botão `Trash2` da coluna AÇÕES**

No mesmo arquivo, substitua o `<Button ...>` das linhas 218-226 por:

```tsx
                    <SimpleTooltip content={t('remove')}>
                      <Button
                        variant="ghost"
                        size="icon"
                        className="text-destructive"
                        onClick={() => setToRemove(entry)}
                        aria-label={t('remove')}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </SimpleTooltip>
```

O `<TableCell className="text-right">` (linha 217) e o `aria-label={t('remove')}` permanecem iguais.

- [ ] **Step 4: Rodar typecheck e probe**

Run em `web/admin`:

```powershell
npx tsc --noEmit
$s = Get-Content -Raw -LiteralPath 'src/app/(dashboard)/sandbox-allowlist/page.tsx'
$needles = @(
  "import { SimpleTooltip } from '@/components/ui/tooltip'",
  "SimpleTooltip content={t('remove')}",
  "aria-label={t('remove')}"
)
foreach ($n in $needles) {
  if (([regex]::Matches($s, [regex]::Escape($n))).Count -ne 1) { throw "probe failed: $n" }
}
if (([regex]::Matches($s, [regex]::Escape('</SimpleTooltip>'))).Count -ne 1) { throw 'probe failed: expected 1 </SimpleTooltip>' }
'PROBE OK'
```

Expected: tsc exit 0 sem saída e `PROBE OK`. Conferência manual de imports: `SimpleTooltip` é usado 1 vez; nenhum outro import mudou.

- [ ] **Step 5: Reportar e deixar sem commit**

Reporte a saída do tsc e do probe. Não commite; o controlador commita só `web/admin/src/app/(dashboard)/sandbox-allowlist/page.tsx`.

---

## Phase 2: Atualização do e2e de Roles

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 6: Roles e2e — seletores do Pencil para o nome acessível `Edit`

**Depends on:** [4]

**Files:**
- Modify: `web/admin/e2e/roles.spec.ts` (linhas ~216-217 e ~251-254)

**Verify:** Em `web/admin`, com o código da Task 4 já commitado e a config temporária da porta 3200 (Step 1): antes do update, `npx playwright test --config (Join-Path $env:TEMP 'linktor-pw-tooltips\playwright.port3200.cjs') e2e/roles.spec.ts` deve dar `2 failed, 5 passed` (os 2 testes que usam os nomes antigos via `title`); depois do update, o mesmo comando deve dar `7 passed` (baseline do arquivo com os seletores antigos e código antigo: `7 passed`), e `npx tsc --noEmit` exit 0 sem saída antes e depois. O controlador repete `e2e/roles.spec.ts` no Final Verification junto com `tenants` e `knowledge-base`.

**Commit (controller only):** O implementer deixa as mudanças sem commit. O controlador commita somente `web/admin/e2e/roles.spec.ts` após o retorno do implementer, antes do review da task.

**Interfaces:**
- Consumes: `RolesPage` da Task 4 — `Pencil` sem `title` e com `aria-label={tCommon('edit')}` (`"Edit"` em `en.json`, `"Editar"` em `pt-BR.json`/`es.json`), `Trash2` com `aria-label={tCommon('delete')}`; o `RoleDialog` de role de sistema continua exibindo `t('systemReadonly')` (`"System roles cannot be edited"` em `en.json`).
- Produces: `e2e/roles.spec.ts` com os 2 seletores do `Pencil` nas rows `Support Agent` (custom) e `Administrator` (system) usando `{ name: 'Edit' }`; todos os outros seletores e asserções preservados (7 testes no total).

- [ ] **Step 1: Criar a config temporária da porta 3200, rodar o baseline e registrar o vermelho**

Run em `web/admin` (a porta 3000 está ocupada pelo container local; a config fica fora do repo em `%TEMP%`):

```powershell
$dir = Join-Path $env:TEMP 'linktor-pw-tooltips'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
$cfg = @'
module.exports = {
  testDir: 'E:/projetos/linktor/web/admin/e2e',
  fullyParallel: true,
  retries: 0,
  reporter: 'list',
  use: { baseURL: 'http://localhost:3200', trace: 'on-first-retry' },
  projects: [{ name: 'chromium' }],
  webServer: {
    command: 'npx next dev -p 3200',
    cwd: 'E:/projetos/linktor/web/admin',
    url: 'http://localhost:3200',
    reuseExistingServer: false,
    timeout: 120000,
    env: { ...process.env, NEXT_PUBLIC_SHOW_DEMO_CREDENTIALS: 'true' },
  },
}
'@
Set-Content -Path (Join-Path $dir 'playwright.port3200.cjs') -Value $cfg -Encoding UTF8
npx tsc --noEmit
npx playwright test --config (Join-Path $dir 'playwright.port3200.cjs') e2e/roles.spec.ts
```

Expected: `npx tsc --noEmit` exit 0 sem saída; Playwright `2 failed, 5 passed` — falham `edits permissions of a custom role` (linha 217 procura botão `Save`; com a Task 4 o Pencil tem `aria-label` `Edit` e o `title` foi removido) e `system role opens read-only without save button` (linha 253 procura botão `System roles cannot be edited`; agora o nome é `Edit`). Se `web/admin/next-env.d.ts` ficar modificado após o Playwright, rode `git checkout -- next-env.d.ts` em `web/admin`.

- [ ] **Step 2: Atualizar o seletor do Pencil no teste `edits permissions of a custom role`**

Em `web/admin/e2e/roles.spec.ts`, substitua as linhas 216-217:

```ts
    // Pencil button on a custom role gets accessible name "Save" via title attr.
    await page.getByRole('row', { name: 'Support Agent' }).getByRole('button', { name: 'Save' }).click()
```

por:

```ts
    // Pencil button on a custom role gets accessible name "Edit" via aria-label.
    await page.getByRole('row', { name: 'Support Agent' }).getByRole('button', { name: 'Edit' }).click()
```

- [ ] **Step 3: Atualizar o seletor do Pencil no teste `system role opens read-only without save button`**

No mesmo arquivo, substitua as linhas 251-254:

```ts
    await page
      .getByRole('row', { name: 'Administrator' })
      .getByRole('button', { name: 'System roles cannot be edited' })
      .click()
```

por:

```ts
    await page
      .getByRole('row', { name: 'Administrator' })
      .getByRole('button', { name: 'Edit' })
      .click()
```

A asserção seguinte `await expect(dialog.getByText('System roles cannot be edited')).toBeVisible()` (~linha 257) e todo o resto do arquivo ficam inalterados (`{ name: 'Save', exact: true }` nos botões do diálogo ~linhas 230/259; `.getByRole('button').last()` ~linhas 286/306).

- [ ] **Step 4: Rodar typecheck, probe read-only e o e2e**

Run em `web/admin`:

```powershell
npx tsc --noEmit
$s = Get-Content -Raw -LiteralPath 'e2e/roles.spec.ts'
$must = @{
  "getByRole('button', { name: 'Edit' })" = 2
  "getByRole('row', { name: 'Support Agent' }).getByRole('button', { name: 'Edit' })" = 1
  "dialog.getByText('System roles cannot be edited')).toBeVisible()" = 1
  "name: 'Save', exact: true" = 2
}
foreach ($k in $must.Keys) {
  if (([regex]::Matches($s, [regex]::Escape($k))).Count -ne $must[$k]) { throw "probe failed: $k" }
}
$mustNot = @(
  "getByRole('button', { name: 'Save' })",
  "getByRole('button', { name: 'System roles cannot be edited' })"
)
foreach ($k in $mustNot) {
  if (([regex]::Matches($s, [regex]::Escape($k))).Count -ne 0) { throw "probe failed (still present): $k" }
}
if (-not ($s -match "(?s)row', \{ name: 'Administrator' \}\)\s*\.getByRole\('button', \{ name: 'Edit' \}\)")) { throw 'probe failed: Administrator Edit selector missing' }
'PROBE OK'
npx playwright test --config (Join-Path $env:TEMP 'linktor-pw-tooltips\playwright.port3200.cjs') e2e/roles.spec.ts
```

Expected: `npx tsc --noEmit` exit 0 sem saída; `PROBE OK`; Playwright `7 passed`. Se `web/admin/next-env.d.ts` ficar modificado após o Playwright, rode `git checkout -- next-env.d.ts` em `web/admin`.

- [ ] **Step 5: Reportar e deixar sem commit**

Reporte a saída do tsc, do probe e do Playwright (vermelho do Step 1 e verde do Step 4). Não commite; o controlador commita só `web/admin/e2e/roles.spec.ts`.

---

## Final Verification (controller only)

Executado pelo controlador depois que as 6 tasks forem aprovadas e commitadas. Não é uma Task e não cria arquivo no repo (a config temporária do Playwright fica em `%TEMP%`). Fecha a seção Verificação da spec.

- [ ] **Step 1: Production build (gate obrigatório de typecheck da spec)**

Run em `web/admin` (valores do `.env.example`; `next.config.ts` falha o build sem ambos):

```powershell
$env:NEXT_PUBLIC_API_URL='http://localhost:8081/api/v1'
$env:NEXT_PUBLIC_WS_URL='ws://localhost:8081/api/v1/ws'
npm run build
```

Expected (baseline observado): exit 0 com `✓ Compiled successfully`, `Finished TypeScript` sem erros e `Generating static pages ... (29/29)`. Se `web/admin/next-env.d.ts` aparecer modificado depois, rode `git checkout -- web/admin/next-env.d.ts` (não commitar).

- [ ] **Step 2: E2E gate (spec) na porta livre 3200**

A porta 3000 do host está ocupada (container local de deploy). Crie a config temporária fora do repo (conteúdo testado no baseline) e rode os 3 specs do gate (tenants, knowledge-base e roles):

```powershell
$dir = Join-Path $env:TEMP 'linktor-pw-tooltips'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
$cfg = @'
module.exports = {
  testDir: 'E:/projetos/linktor/web/admin/e2e',
  fullyParallel: true,
  retries: 0,
  reporter: 'list',
  use: { baseURL: 'http://localhost:3200', trace: 'on-first-retry' },
  projects: [{ name: 'chromium' }],
  webServer: {
    command: 'npx next dev -p 3200',
    cwd: 'E:/projetos/linktor/web/admin',
    url: 'http://localhost:3200',
    reuseExistingServer: false,
    timeout: 120000,
    env: { ...process.env, NEXT_PUBLIC_SHOW_DEMO_CREDENTIALS: 'true' },
  },
}
'@
Set-Content -Path (Join-Path $dir 'playwright.port3200.cjs') -Value $cfg -Encoding UTF8
npx playwright test --config (Join-Path $dir 'playwright.port3200.cjs') e2e/tenants.spec.ts e2e/knowledge-base.spec.ts e2e/roles.spec.ts
```

Run em `web/admin`. Expected: `17 passed` (6 de `e2e/tenants.spec.ts` + 4 de `e2e/knowledge-base.spec.ts` + 7 de `e2e/roles.spec.ts`; baselines individuais: `6 passed`, `4 passed` e `7 passed`). Se a porta 3000 estiver livre no ambiente, também é válido rodar o comando padrão `npx playwright test e2e/tenants.spec.ts e2e/knowledge-base.spec.ts e2e/roles.spec.ts`.

- [ ] **Step 3: E2E não-regressão das outras tabelas tocadas (read-only, não é gate da spec)**

Run em `web/admin` com a mesma config da porta 3200:

```powershell
npx playwright test --config (Join-Path $env:TEMP 'linktor-pw-tooltips\playwright.port3200.cjs') e2e/canned-responses.spec.ts e2e/sandbox-allowlist.spec.ts
```

Expected (baseline observado): `10 passed` (6 de `e2e/canned-responses.spec.ts` + 4 de `e2e/sandbox-allowlist.spec.ts`). `e2e/roles.spec.ts` é gate no Step 2 (já atualizado pela Task 6). Se `web/admin/next-env.d.ts` ficar modificado após o Playwright, restaure com `git checkout -- web/admin/next-env.d.ts`.

- [ ] **Step 4: Inspeção visual com hover nos 10 botões da coluna AÇÕES (5 tabelas)**

Suba o dev server em porta livre (3000 ocupada): `npx next dev -p 3200` em `web/admin` (ou `npm run dev` se a 3000 estiver livre), abra as páginas com linhas renderizadas (backend local com dados ou Playwright descartável fora do repo interceptando as mesmas rotas dos specs de e2e) e faça hover em **cada um dos 10 botões** da coluna AÇÕES, confirmando o tooltip e que o `aria-label` exposto é o mesmo texto. Em Tenants são precisas linhas com tenant ativo (`Ban`) e com tenant suspenso/cancelado (`RotateCcw`); em Roles, tanto uma linha de role custom (`Pencil` + `Trash2`) quanto uma linha de role de sistema (só `Pencil`). Os e2e fixam o cookie `locale=en`; se a inspeção manual usar outro locale, os rótulos esperados são os da tabela por locale (en / pt-BR / es):

| # | Tabela (rota) | Estado/linha | Ícone | Tooltip esperado: en / pt-BR / es |
|---|---|---|---|---|
| 1 | Tenants (`/tenants`) | qualquer linha | `Pencil` | `Edit` / `Editar` / `Editar` (`tenants.actions.edit`) |
| 2 | Tenants (`/tenants`) | tenant ativo | `Ban` | `Deactivate` / `Inativar` / `Desactivar` (`tenants.actions.deactivate`) |
| 3 | Tenants (`/tenants`) | tenant suspenso ou cancelado | `RotateCcw` | `Reactivate` / `Reativar` / `Reactivar` (`tenants.actions.reactivate`) |
| 4 | Knowledge items (`/knowledge-base/[id]`) | linha de item | `Pencil` | `Edit` (inglês fixo, em qualquer locale) |
| 5 | Knowledge items (`/knowledge-base/[id]`) | linha de item | `Trash2` | `Delete` (inglês fixo, em qualquer locale) |
| 6 | Canned responses (`/canned-responses`) | linha da tabela | `Pencil` | `Edit` / `Editar` / `Editar` (`common.edit`) |
| 7 | Canned responses (`/canned-responses`) | linha da tabela | `Trash2` | `Delete` / `Excluir` / `Eliminar` (`common.delete`) |
| 8 | Roles (`/roles`) | role custom | `Pencil` | `Edit` / `Editar` / `Editar` (`common.edit`) |
| 9 | Roles (`/roles`) | role de sistema (ex.: `Administrator`) | `Pencil` | `Edit` / `Editar` / `Editar` (`common.edit`) |
| 10 | Roles (`/roles`) | role custom | `Trash2` | `Delete` / `Excluir` / `Eliminar` (`common.delete`) |
| 11 | Sandbox allowlist (`/sandbox-allowlist`) | entrada na lista | `Trash2` | `Remove` / `Remover` / `Eliminar` (`sandboxAllowlist.remove`) |

Expected: os 10 botões do inventário (3+2+2+2+1) mostram tooltip com o nome da ação; o `Pencil` de Roles é conferido nos dois tipos de linha (custom e de sistema, linhas #8 e #9, por isso 11 hovers no total); na linha de role de sistema não existe `Trash2` (oculto por `!r.is_system`). Em `/roles` não aparece mais o tooltip nativo do navegador com o texto antigo do `title` (`Save`/`System roles cannot be edited`) em nenhum dos dois Pencils; nenhum erro de `TooltipProvider` no console. Hover não é coberto por e2e automatizado existente — registrar o resultado observado. Encerre o dev server ao final.

- [ ] **Step 5: Higiene antes do merge**

- Confirme que, no diff do branch contra `main`, o único arquivo de `web/admin/e2e/` alterado é `web/admin/e2e/roles.spec.ts`:

```powershell
git diff --name-only main...HEAD -- web/admin/e2e
```

Expected: somente `web/admin/e2e/roles.spec.ts` (nenhum outro arquivo de e2e).

- Se `web/admin/next-env.d.ts` estiver modificado por build/dev, restaure com `git checkout -- web/admin/next-env.d.ts`.
- O controlador mantém a ordem definida nas tasks, por task: o implementer deixa o arquivo da task sem commit → o controlador commita somente esse arquivo (scoped) → review da task (incluindo `web/admin/e2e/roles.spec.ts` na Task 6). O arquivo deste plano é commitado separadamente; resubmeta ao `revisor-senior` antes do merge. Não há exigência de working tree limpo ao final: o gate é que cada commit de task contenha apenas o arquivo dessa task.
