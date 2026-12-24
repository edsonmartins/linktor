# Table Actions Icons Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Padronizar a coluna AÇÕES das data-tables de Tenants e Knowledge Items em `web/admin` para usar apenas botões de ícone (`Button variant="ghost" size="icon"`), preservando os nomes acessíveis existentes.

**Architecture:** Duas alterações independentes, uma por arquivo, sem componente compartilhado e sem chaves i18n novas. `tenants/page.tsx` troca os botões de texto por ícones lucide (`Pencil`, `Ban`, `RotateCcw`) mantendo handlers e `aria-label` traduzidos. `knowledge-item-table.tsx` remove o `DropdownMenu` de duas ações e renderiza ícones diretos (`Pencil`, `Trash2`) com rótulos fixos em inglês.

**Tech Stack:** Next.js (App Router, client components), React, lucide-react, Tailwind CSS, componentes shadcn-like em `src/components/ui`, next-intl, TypeScript, Playwright (e2e).

## Global Constraints

- Ações na coluna AÇÕES são **apenas ícones**: `Button variant="ghost" size="icon"` com ícone lucide. Botões de texto são proibidos.
- **Máximo 3 ícones** diretos, com as ações mais comuns primeiro (editar, excluir/inativar).
- **Mais de 3 ações**: os 3 primeiros como ícones diretos; as demais em menu "..." (`MoreVertical` + `DropdownMenu`). Nenhuma tabela atual tem mais de 3 ações, então o menu **não é implementado neste change**.
- Todo ícone carrega `aria-label` igual ao rótulo da ação (nome acessível preservado).
- Mapeamento de ícones: Editar = `Pencil` (padrão); Excluir/remover = `Trash2` (`text-destructive`); Inativar = `Ban` (padrão); Reativar = `RotateCcw` (padrão); Overflow "..." = `MoreVertical` (padrão). `Ban`/`RotateCcw` já são usados para as mesmas operações em `campaigns/[id]/page.tsx`.
- Restrição de e2e: `e2e/tenants.spec.ts` clica `getByRole('button', { name: 'Edit' | 'Deactivate' | 'Reactivate' })`. Os `aria-label` existentes preservam esses nomes acessíveis; o e2e não deve ser alterado.
- `knowledge-item-table.tsx` mantém rótulos em inglês fixo (`Edit`, `Delete`), como o restante do arquivo.
- Sem testes unitários: o admin não tem infraestrutura de unit tests (só Playwright e2e); nada a adicionar.
- Fora de escopo (não tocar): `canned-responses`, `roles`, `sandbox-allowlist`, chevron de `campaigns`, tabelas sem coluna de ações, `web/landing`, `web/passkey-extension`, componente compartilhado de overflow "..." e testes novos.
- Não alterar nenhum arquivo de e2e.

## Verification Baseline (observado em 2026-12-22 nesta branch)

- `npx tsc --noEmit` em `web/admin`: `TypeScript: No errors found`.
- `npm run build` em `web/admin` com `NEXT_PUBLIC_API_URL=http://localhost:8081/api/v1` e `NEXT_PUBLIC_WS_URL=ws://localhost:8081/api/v1/ws` (valores do `.env.example`, obrigatórios por `next.config.ts` em builds de produção — o build falha sem eles): `✓ Compiled successfully`, `Finished TypeScript` sem erros, `Generating static pages (29/29)`.
- `npx playwright test e2e/tenants.spec.ts e2e/knowledge-base.spec.ts` em `web/admin`: `10 passed` (6 de `e2e/tenants.spec.ts`, 4 de `e2e/knowledge-base.spec.ts`).
- Neste ambiente a porta 3000 estava ocupada pelo Docker Desktop; o baseline e2e foi obtido rodando o mesmo dev server em `--port 3100` com config temporária fora do repositório. Em ambiente com a porta 3000 livre, os comandos padrão sobem o dev server sozinhos. Se a porta 3000 estiver ocupada, usar a mesma abordagem `--port 3100` (config fora do repo) e registrar; nunca substituir o `npm run build` por `tsc --noEmit`.
- Sem lint de unused imports: `eslint` não está instalado nem configurado em `web/admin` (sem dependência `eslint` no `package.json` e sem arquivo de config), e o `tsconfig.json` não habilita `noUnusedLocals`, então `tsc --noEmit` não detecta imports ociosos. A conferência de imports é passo manual explícito em cada tarefa.
- `npm run build` (Next) é a verificação final obrigatória de typecheck da spec; `tsc --noEmit` e os e2e das tarefas são verificações intermediárias e não o substituem.

---

## Phase 1: Table action icons

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 1: Tenants actions column as icon buttons

**Depends on:** []

**Files:**
- Modify: `web/admin/src/app/(dashboard)/tenants/page.tsx` (lucide imports lines 6-13; actions cell lines 231-264)

**Verify:** Run in `web/admin`: `npx tsc --noEmit` and `npx playwright test e2e/tenants.spec.ts` (existing e2e, read-only). Expected: `TypeScript: No errors found` and `6 passed`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nothing from other tasks.
- Produces: no exported API change; `TenantsPage` keeps its default export, existing handlers (`setEditing`, `setFormOpen`, `setStatusTarget`) and i18n keys `tenants.actions.edit/deactivate/reactivate`.

- [ ] **Step 1: Run the baseline checks and record the passing result**

Run (in `web/admin`):

```powershell
npx tsc --noEmit
npx playwright test e2e/tenants.spec.ts
```

Expected: `TypeScript: No errors found` and `6 passed`. This is a behavior-preserving UI refactor, so there is no red step; record the passing baseline.

- [ ] **Step 2: Add the missing lucide icons to the import**

In `web/admin/src/app/(dashboard)/tenants/page.tsx`, replace the lucide import block (lines 6-13) with:

```tsx
import {
  Ban,
  Building2,
  ChevronLeft,
  ChevronRight,
  Pencil,
  Plus,
  RefreshCw,
  RotateCcw,
  Search,
} from 'lucide-react'
```

- [ ] **Step 3: Replace the text action buttons with icon buttons**

In the same file, replace the actions `<TableCell>` content (lines 231-264) with:

```tsx
<TableCell className="text-right">
  <div className="flex justify-end gap-1">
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
    {tenant.status === 'active' ? (
      <Button
        variant="ghost"
        size="icon"
        aria-label={t('actions.deactivate')}
        onClick={() => setStatusTarget(tenant)}
      >
        <Ban className="h-4 w-4" />
      </Button>
    ) : (
      <Button
        variant="ghost"
        size="icon"
        aria-label={t('actions.reactivate')}
        onClick={() => setStatusTarget(tenant)}
      >
        <RotateCcw className="h-4 w-4" />
      </Button>
    )}
  </div>
</TableCell>
```

The button text is removed; the `TableCell text-right` class, the `div className="flex justify-end gap-1"` wrapper, the handlers and the `aria-label` expressions are preserved.

- [ ] **Step 4: Run typecheck**

Run (in `web/admin`):

```powershell
npx tsc --noEmit
```

Expected: `TypeScript: No errors found` (confirms `Pencil`, `Ban`, `RotateCcw` resolve and the file typechecks). Note: `tsconfig.json` does not enable `noUnusedLocals`, so tsc does not detect unused imports — Step 5 covers that.

- [ ] **Step 5: Check every import against its usage in the file**

No ESLint is installed or configured in `web/admin` (no `eslint` dependency and no config file), and `tsc --noEmit` does not flag unused imports. Open `web/admin/src/app/(dashboard)/tenants/page.tsx` and confirm each name in the modified lucide import block is used, one by one:

- `Ban` → deactivate icon button (`tenant.status === 'active'`)
- `Pencil` → edit icon button
- `RotateCcw` → reactivate icon button (`tenant.status !== 'active'`)
- `Building2` → `EmptyArt` on the empty state
- `ChevronLeft` / `ChevronRight` → pagination buttons
- `Plus` → "New tenant" button
- `RefreshCw` → refresh button
- `Search` → search input icon

Also confirm no identifier was left imported without a usage and no usage was left without its import (the remaining imports `Header`, `Button`, `Input`, `Badge`, `Skeleton`, `Table*`, `Select*`, `AlertDialog*`, `EmptyArt`, toast, `ApiError`/`tenantsApi`, `queryKeys`, `cn`/`formatDate`, types, `TenantFormDialog` are unchanged and still used as before). Expected: every import in the file is referenced in the file body.

- [ ] **Step 6: Run the tenants e2e**

Run (in `web/admin`):

```powershell
npx playwright test e2e/tenants.spec.ts
```

Expected: `6 passed` — buttons are located by accessible name `Edit`, `Deactivate`, `Reactivate` (preserved by `aria-label`).

- [ ] **Step 7: Report the verification result and leave the file uncommitted**

Report the tsc and Playwright output and the import check. Do not commit; the controller commits only `web/admin/src/app/(dashboard)/tenants/page.tsx`.

### Task 2: Knowledge item actions as direct icons

**Depends on:** []

**Files:**
- Modify: `web/admin/src/app/(dashboard)/knowledge-base/components/knowledge-item-table.tsx` (lucide import line 3; dropdown imports lines 16-21; actions cell lines 137-158)

**Verify:** Run in `web/admin`: `npx tsc --noEmit` and `npx playwright test e2e/knowledge-base.spec.ts` (existing e2e, read-only). Expected: `TypeScript: No errors found` and `4 passed`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nothing from other tasks.
- Produces: `KnowledgeItemTable` keeps the same `KnowledgeItemTableProps` contract (`onEdit`, `onDelete`); no export changes.

- [ ] **Step 1: Run the baseline checks and record the passing result**

Run (in `web/admin`):

```powershell
npx tsc --noEmit
npx playwright test e2e/knowledge-base.spec.ts
```

Expected: `TypeScript: No errors found` and `4 passed`. This is a behavior-preserving UI refactor, so there is no red step; record the passing baseline.

- [ ] **Step 2: Remove the DropdownMenu imports and MoreVertical**

In `web/admin/src/app/(dashboard)/knowledge-base/components/knowledge-item-table.tsx`, replace line 3 with:

```tsx
import { Search, Pencil, Trash2, CheckCircle, XCircle, ChevronLeft, ChevronRight } from 'lucide-react'
```

Then delete the dropdown import block (lines 16-21):

```tsx
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
```

- [ ] **Step 3: Replace the dropdown with two direct icon buttons**

In the same file, replace the actions `<TableCell>` (lines 137-158, from `<TableCell>` through its closing `</TableCell>` containing `<DropdownMenu>`) with:

```tsx
<TableCell>
  <div className="flex justify-end gap-1">
    <Button variant="ghost" size="icon" onClick={() => onEdit(item)} aria-label="Edit">
      <Pencil className="h-4 w-4" />
    </Button>
    <Button
      variant="ghost"
      size="icon"
      onClick={() => onDelete(item)}
      aria-label="Delete"
      className="text-destructive"
    >
      <Trash2 className="h-4 w-4" />
    </Button>
  </div>
</TableCell>
```

- [ ] **Step 4: Run typecheck**

Run (in `web/admin`):

```powershell
npx tsc --noEmit
```

Expected: `TypeScript: No errors found` (confirms `Pencil`/`Trash2` resolve and the file typechecks). Note: `tsconfig.json` does not enable `noUnusedLocals`, so tsc does not detect unused imports — Step 5 covers that.

- [ ] **Step 5: Check every import against its usage in the file**

No ESLint is installed or configured in `web/admin` (no `eslint` dependency and no config file), and `tsc --noEmit` does not flag unused imports. Open `web/admin/src/app/(dashboard)/knowledge-base/components/knowledge-item-table.tsx` and confirm each name in the modified imports is used, one by one:

- `Search` → search input icon
- `Pencil` → edit icon button
- `Trash2` → delete icon button
- `CheckCircle` / `XCircle` → embedding status cell
- `ChevronLeft` / `ChevronRight` → pagination buttons
- `Input`, `Button`, `Badge`, `Skeleton`, `Table*`, `truncate`, `KnowledgeItem` → unchanged and still used

Also confirm the removed imports are absent from the file, both in imports and usages. Run from the repository root:

```powershell
Select-String -Path 'web/admin/src/app/(dashboard)/knowledge-base/components/knowledge-item-table.tsx' -Pattern 'DropdownMenu|MoreVertical'
```

Expected: no output (zero matches). Every remaining import is referenced in the file body.

- [ ] **Step 6: Run the knowledge-base e2e**

Run (in `web/admin`):

```powershell
npx playwright test e2e/knowledge-base.spec.ts
```

Expected: `4 passed`.

- [ ] **Step 7: Report the verification result and leave the file uncommitted**

Report the tsc and Playwright output and the import check. Do not commit; the controller commits only `web/admin/src/app/(dashboard)/knowledge-base/components/knowledge-item-table.tsx`.

---

## Final Verification (controller only)

Executed by the controller after both tasks are approved and committed. This is not a Task and creates no file; it closes the spec's Verification section.

- [ ] **Step 1: Production build (required typecheck gate)**

Run in `web/admin` (production builds require both env vars per `next.config.ts`; use the values from `.env.example`):

```powershell
$env:NEXT_PUBLIC_API_URL='http://localhost:8081/api/v1'
$env:NEXT_PUBLIC_WS_URL='ws://localhost:8081/api/v1/ws'
npm run build
```

Expected: `✓ Compiled successfully` and `Finished TypeScript` with no errors.

- [ ] **Step 2: Both e2e specs**

Run in `web/admin`:

```powershell
npx playwright test e2e/tenants.spec.ts e2e/knowledge-base.spec.ts
```

Expected: `10 passed` (6 from `tenants.spec.ts` + 4 from `knowledge-base.spec.ts`). If port 3000 is occupied (e.g. by Docker Desktop), start `npx next dev -p 3100` in `web/admin` and run Playwright with a temporary config outside the repo whose `baseURL`/`webServer` point to port 3100, as in the baseline.

- [ ] **Step 3: Manual visual inspection of both tables**

Start the dev server (`npm run dev` in `web/admin`, or `npx next dev -p 3100` if 3000 is occupied) and open the pages in a browser with rows rendered (real API or mocked via browser):

- `/tenants`: in each row, the AÇÕES cell contains only right-aligned icon buttons with no text — `Pencil` (edit), plus `Ban` for an active tenant or `RotateCcw` for a non-active tenant. Header stays right-aligned ("Actions").
- `/knowledge-base/[id]` (knowledge items table): the action cell contains only two right-aligned icon buttons with no text — `Pencil` (edit) and `Trash2` (delete, destructive color) — and there is no "..." menu trigger in any row.
- Both tables render normally, icons aligned to the right edge of the cell, no leftover text buttons.

Expected: all items visible and correct; record any deviation before reporting completion.
