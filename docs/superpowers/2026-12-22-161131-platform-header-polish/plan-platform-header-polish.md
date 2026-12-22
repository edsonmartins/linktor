# Platform Header Polish Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Mover o botão "+ Nova organização" de `/tenants` do header para a mesma linha da descrição (alinhado à direita) e trocar o acento do grupo `platform` de `blue` para `lime`, deixando o ícone do header verde em `/tenants` e `/observability`.

**Architecture:** Duas mudanças independentes de layout/config, uma por arquivo, sem CSS novo, sem i18n novo e sem testes novos. Na Task 1, `tenants/page.tsx` deixa de passar o `<Button>` como child do `<Header>` e passa a renderizá-lo dentro de um container `flex items-center justify-between gap-4` junto do `<p>` de descrição. Na Task 2, `nav-config.ts` troca `accent: 'blue'` por `accent: 'lime'` no grupo `platform`; o CSS `[data-accent='lime']` e seu variante `.dark` já existem em `globals.css` (linhas 329 e 336), então o `header.tsx` (`lk-page-icon` com `data-accent={section.accent}`) fica verde sem tocar em CSS.

**Tech Stack:** Next.js 16 (App Router, client components), React 19, TypeScript 5.7, Tailwind CSS 3.4, next-intl 4.8, lucide-react 0.468, Playwright 1.58 (e2e), npm.

## Global Constraints

- Sem mudanças de CSS, sem novos componentes, sem mudanças de i18n.
- Demais grupos de navegação (`service`, `automation`, `insights`, `admin`) permanecem inalterados.
- O grupo `platform` contém somente `/tenants` e `/observability`; portanto nenhum outro header é afetado.
- O protótipo `prototype.html` não entra na mudança (não commitar).
- Critérios de aceite (spec):
  - Em `/tenants`: o botão "+ Nova organização" aparece na mesma linha do texto "Gerencie as organizações da plataforma e seus owners.", alinhado à direita; o header mostra apenas ícone + título.
  - Em `/tenants` e `/observabilidade`: o ícone do header fica verde (acento lime), na mesma família de cor dos ícones do sidebar.
  - Nenhuma mudança visual em outras páginas do admin.
- Verificação (spec): conferência visual nas duas páginas (temas claro e escuro); rodar os e2e existentes `web/admin/e2e/tenants.spec.ts` e `web/admin/e2e/observability.spec.ts`. Mudança puramente de layout/CSS: sem lógica nova, sem testes unitários novos (`web/admin` não tem infraestrutura de unit tests) e nenhum e2e é criado ou alterado.
- `web/admin/AGENTS.md`: antes de implementar (em cada task, antes da primeira edição), ler `web/admin/node_modules/next/dist/docs/01-app/01-getting-started/11-css.md` — o guia de CSS/Tailwind do Next 16 instalado em `web/admin/node_modules`; a leitura é obrigatória pelo `web/admin/AGENTS.md` mesmo que as mudanças pareçam triviais.
- Só o controlador commita, e apenas o arquivo único listado em `Files:` de cada task; o arquivo deste plano não entra nos commits das tasks.

## Verification Baseline

- `npx tsc --noEmit` em `web/admin` na branch `feat/platform-header-polish` (antes das mudanças, observado em 2026-12-22): exit 0, `TypeScript: No errors found`.
- `e2e/tenants.spec.ts` (6 testes) e `e2e/observability.spec.ts` (3 testes) não assertam a posição do botão no header nem o `data-accent` do ícone; devem permanecer verdes sem alteração (`6 passed` + `3 passed` = `9 passed`, a confirmar no Final Verification).
- Observação operacional: `next dev` pode reescrever o arquivo rastreado `web/admin/next-env.d.ts`. Se aparecer modificado, restaure com `git checkout -- web/admin/next-env.d.ts` e nunca o commite.

---

## Phase 1: Mudanças de UI e acento

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 1: Mover o botão "Nova organização" para a linha da descrição

**Depends on:** []

**Files:**
- Modify: `web/admin/src/app/(dashboard)/tenants/page.tsx` (linhas 121-135: `<Header>` com o `<Button>` como child e o `<p>` da descrição)

**Verify:** Em `web/admin`: probe PowerShell read-only do Step 1 (não escreve arquivo) + `npx tsc --noEmit`. Esperado após a mudança: `PROBE OK` e tsc exit 0 sem saída; antes da mudança o probe falha (`probe failed: subtitle and button not in the same flex row`). O e2e `e2e/tenants.spec.ts` roda no Final Verification (controller).

**Commit (controller only):** O implementer deixa a mudança sem commit. O controlador commita somente `web/admin/src/app/(dashboard)/tenants/page.tsx` após o retorno do implementer, antes do review da task. Antes de cada commit, o controlador roda `code-review-graph update` na raiz do repo (e `code-review-graph build` se a ferramenta reportar que o grafo foi construído em outra branch), conforme `AGENTS.md`.

**Interfaces:**
- Consumes: `Header` de `@/components/layout/header` (props `{ title?: string; children?: React.ReactNode }`; `children` é opcional, então `<Header title={t('title')} />` é válido e o header passa a renderizar apenas ícone + título). `Button` de `@/components/ui/button`, ícone `Plus` de `lucide-react` e a chave `tenants.newTenant` já existentes e importados.
- Produces: nenhuma mudança de API exportada. `TenantsPage` mantém default export, estados/handlers (`setEditing`, `setFormOpen`, `TenantFormDialog`) e o nome acessível `New organization` (en) via `t('newTenant')`, agora dentro do conteúdo da página.

- [ ] **Step 1: Ler o guia de CSS do Next, rodar os checks e registrar o baseline**

Antes de editar, leia `node_modules/next/dist/docs/01-app/01-getting-started/11-css.md` (relativo a `web/admin`; exigência de `web/admin/AGENTS.md`).

Run em `web/admin`:

```powershell
npx tsc --noEmit
$s = Get-Content -Raw -LiteralPath 'src/app/(dashboard)/tenants/page.tsx'
if ($s -notmatch '(?s)<div className="flex items-center justify-between gap-4">\s*<p className="text-sm text-muted-foreground">\{t\(''subtitle''\)\}</p>\s*<Button\s+size="sm"\s+onClick=\{\(\) => \{\s*setEditing\(undefined\)\s*setFormOpen\(true\)\s*\}\}\s*>\s*<Plus className="mr-2 h-4 w-4" />\s*\{t\(''newTenant''\)\}\s*</Button>\s*</div>') { throw 'probe failed: subtitle and button not in the same flex row' }
if (([regex]::Matches($s, [regex]::Escape('<Header title={t(''title'')}>'))).Count -ne 0) { throw 'probe failed: old Header with children still present' }
if (([regex]::Matches($s, [regex]::Escape('<Header title={t(''title'')} />'))).Count -ne 1) { throw 'probe failed: Header must be self-closing without children' }
if (([regex]::Matches($s, [regex]::Escape("{t('newTenant')}"))).Count -ne 1) { throw 'probe failed: newTenant button should appear exactly once' }
'PROBE OK'
```

Expected: `npx tsc --noEmit` exit 0 sem saída; probe FAIL com `probe failed: subtitle and button not in the same flex row` (o botão ainda está dentro do `<Header>`). É um ajuste visual sem red de teste existente — registre este baseline.

- [ ] **Step 2: Remover o `<Button>` dos children do `<Header>` e movê-lo para a linha da descrição**

Em `web/admin/src/app/(dashboard)/tenants/page.tsx`, substitua as linhas 121-135:

```tsx
      <Header title={t('title')}>
        <Button
          size="sm"
          onClick={() => {
            setEditing(undefined)
            setFormOpen(true)
          }}
        >
          <Plus className="mr-2 h-4 w-4" />
          {t('newTenant')}
        </Button>
      </Header>

      <div className="flex-1 space-y-4 overflow-auto p-6">
        <p className="text-sm text-muted-foreground">{t('subtitle')}</p>
```

por:

```tsx
      <Header title={t('title')} />

      <div className="flex-1 space-y-4 overflow-auto p-6">
        <div className="flex items-center justify-between gap-4">
          <p className="text-sm text-muted-foreground">{t('subtitle')}</p>
          <Button
            size="sm"
            onClick={() => {
              setEditing(undefined)
              setFormOpen(true)
            }}
          >
            <Plus className="mr-2 h-4 w-4" />
            {t('newTenant')}
          </Button>
        </div>
```

Não altere mais nada no arquivo (imports, filtros, tabela, diálogos). O container fica fora do ternário `forbidden ? ... : ...`, então o botão continua sempre visível, como antes.

- [ ] **Step 3: Rodar o mesmo check e ver passar**

Run em `web/admin`:

```powershell
$s = Get-Content -Raw -LiteralPath 'src/app/(dashboard)/tenants/page.tsx'
if ($s -notmatch '(?s)<div className="flex items-center justify-between gap-4">\s*<p className="text-sm text-muted-foreground">\{t\(''subtitle''\)\}</p>\s*<Button\s+size="sm"\s+onClick=\{\(\) => \{\s*setEditing\(undefined\)\s*setFormOpen\(true\)\s*\}\}\s*>\s*<Plus className="mr-2 h-4 w-4" />\s*\{t\(''newTenant''\)\}\s*</Button>\s*</div>') { throw 'probe failed: subtitle and button not in the same flex row' }
if (([regex]::Matches($s, [regex]::Escape('<Header title={t(''title'')}>'))).Count -ne 0) { throw 'probe failed: old Header with children still present' }
if (([regex]::Matches($s, [regex]::Escape('<Header title={t(''title'')} />'))).Count -ne 1) { throw 'probe failed: Header must be self-closing without children' }
if (([regex]::Matches($s, [regex]::Escape("{t('newTenant')}"))).Count -ne 1) { throw 'probe failed: newTenant button should appear exactly once' }
'PROBE OK'
npx tsc --noEmit
```

Expected: `PROBE OK` e `npx tsc --noEmit` exit 0 sem saída. Reporte o resultado e deixe o arquivo sem commit.

### Task 2: Acento lime no grupo `platform`

**Depends on:** []

**Files:**
- Modify: `web/admin/src/components/layout/nav-config.ts` (linha 53: `accent: 'blue'` do grupo `platform`)

**Verify:** Em `web/admin`: probe PowerShell read-only do Step 1 (não escreve arquivo) + `npx tsc --noEmit`. Esperado após a mudança: `PROBE OK` e tsc exit 0 sem saída; antes da mudança o probe falha (`probe failed: platform accent is not lime`). O e2e `e2e/observability.spec.ts` (e `e2e/tenants.spec.ts`) roda no Final Verification (controller).

**Commit (controller only):** O implementer deixa a mudança sem commit. O controlador commita somente `web/admin/src/components/layout/nav-config.ts` após o retorno do implementer, antes do review da task. Antes de cada commit, o controlador roda `code-review-graph update` na raiz do repo (e `code-review-graph build` se a ferramenta reportar que o grafo foi construído em outra branch), conforme `AGENTS.md`.

**Interfaces:**
- Consumes: `Accent` (`'lime' | 'teal' | 'violet' | 'amber' | 'rose' | 'blue' | 'slate'`), `navGroups` e `findNavSection` já existentes; `[data-accent='lime']` em `web/admin/src/app/globals.css` (linhas 329 e 336: `--accent-from: #a3e635; --accent-to: #4d9a06`, glifo branco via `.lk-page-icon`). `header.tsx` já expõe `data-accent={section.accent}`.
- Produces: `findNavSection('/tenants')` e `findNavSection('/observability')` passam a retornar `accent: 'lime'`; nenhuma mudança de assinatura ou export. Grupo `service` continua com `lime`; demais grupos inalterados.

- [ ] **Step 1: Ler o guia de CSS do Next, rodar os checks e registrar o baseline**

Antes de editar, leia `node_modules/next/dist/docs/01-app/01-getting-started/11-css.md` (relativo a `web/admin`; exigência de `web/admin/AGENTS.md`).

Run em `web/admin`:

```powershell
npx tsc --noEmit
$s = Get-Content -Raw -LiteralPath 'src/components/layout/nav-config.ts'
if ($s -notmatch "(?s)key: 'platform',\s*accent: 'lime',") { throw 'probe failed: platform accent is not lime' }
if (([regex]::Matches($s, [regex]::Escape("accent: 'blue'"))).Count -ne 0) { throw "probe failed: accent 'blue' still present" }
if (([regex]::Matches($s, [regex]::Escape("accent: 'lime'"))).Count -ne 2) { throw 'probe failed: expected lime on platform and service only' }
if (([regex]::Matches($s, [regex]::Escape("key: 'service',"))).Count -ne 1) { throw 'probe failed: service group missing' }
'PROBE OK'
```

Expected: `npx tsc --noEmit` exit 0 sem saída; probe FAIL com `probe failed: platform accent is not lime` (o grupo ainda usa `blue`). Registre este baseline.

- [ ] **Step 2: Trocar `accent: 'blue'` por `accent: 'lime'` no grupo `platform`**

Em `web/admin/src/components/layout/nav-config.ts`, substitua o bloco do grupo `platform` (linhas 51-58):

```ts
  {
    key: 'platform',
    accent: 'blue',
    items: [
      { labelKey: 'tenants', href: '/tenants', icon: Building2 },
      { labelKey: 'observability', href: '/observability', icon: Activity },
    ],
  },
```

por:

```ts
  {
    key: 'platform',
    accent: 'lime',
    items: [
      { labelKey: 'tenants', href: '/tenants', icon: Building2 },
      { labelKey: 'observability', href: '/observability', icon: Activity },
    ],
  },
```

Não altere mais nada no arquivo: o tipo `Accent` mantém `'blue'` (linha 31) e `globals.css` mantém `[data-accent='blue']` e `[data-accent='lime']` — sem mudanças de CSS, sem remover acentos não usados. Os demais grupos (`service`, `automation`, `insights`, `admin`) ficam intactos.

- [ ] **Step 3: Rodar o mesmo check e ver passar**

Run em `web/admin`:

```powershell
$s = Get-Content -Raw -LiteralPath 'src/components/layout/nav-config.ts'
if ($s -notmatch "(?s)key: 'platform',\s*accent: 'lime',") { throw 'probe failed: platform accent is not lime' }
if (([regex]::Matches($s, [regex]::Escape("accent: 'blue'"))).Count -ne 0) { throw "probe failed: accent 'blue' still present" }
if (([regex]::Matches($s, [regex]::Escape("accent: 'lime'"))).Count -ne 2) { throw 'probe failed: expected lime on platform and service only' }
if (([regex]::Matches($s, [regex]::Escape("key: 'service',"))).Count -ne 1) { throw 'probe failed: service group missing' }
'PROBE OK'
npx tsc --noEmit
```

Expected: `PROBE OK` e `npx tsc --noEmit` exit 0 sem saída. Reporte o resultado e deixe o arquivo sem commit.

## Final Verification (controller only)

Executado pelo controlador depois que as 2 tasks forem aprovadas e commitadas. Não é uma Task e não cria arquivo no repo (a config temporária do Playwright fica em `%TEMP%`). Fecha a seção Verificação da spec.

- [ ] **Step 1: E2E existentes (`tenants` e `observability`)**

Run em `web/admin`:

```powershell
npx playwright test e2e/tenants.spec.ts e2e/observability.spec.ts
```

Expected: `9 passed` (6 de `e2e/tenants.spec.ts` + 3 de `e2e/observability.spec.ts`). O `playwright.config.ts` sobe `npm run dev` na porta 3000 com `reuseExistingServer: !process.env.CI`. Se a porta 3000 estiver ocupada por outro serviço (ou se `reuseExistingServer` conectar num app errado), use a config temporária na porta livre 3200, fora do repo:

```powershell
$dir = Join-Path $env:TEMP 'linktor-pw-platform-header'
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
npx playwright test --config (Join-Path $dir 'playwright.port3200.cjs') e2e/tenants.spec.ts e2e/observability.spec.ts
```

Expected: `9 passed` (mesmos 6 + 3). Nenhum e2e é criado ou alterado.

- [ ] **Step 2: Conferência visual nas duas páginas (temas claro e escuro)**

Suba o dev server em porta livre (`npx next dev -p 3200` em `web/admin`, com `NEXT_PUBLIC_SHOW_DEMO_CREDENTIALS=true` para a sessão de tenant do Step seguinte). As credenciais demo do login (`admin@demo.com`) pertencem a um `admin` de tenant, não a `super_admin` (`internal/infrastructure/database/seed.go:197`), e não acessam `/tenants` nem `/observability` (`web/admin/src/lib/rbac.ts:40,54-55`). Para a sessão de plataforma, use uma conta de plataforma real (`SEED_SUPER_ADMIN_EMAIL` / `SEED_SUPER_ADMIN_PASSWORD`, `seed.go:115-116`) ou um Playwright descartável fora do repo que chame `setupSuperAdminAuth` (`web/admin/e2e/helpers.ts:115`); o helper fixa o cookie `locale=en`, então selecione `pt-BR` depois — sobrescrevendo o cookie `locale` para `pt-BR` ou pelo seletor de idioma do header. Abra `/tenants` e `/observability`. Use o seletor de tema do header (ou o cookie `theme` = `light`/`dark`) para conferir claro e escuro. Confirme:

- `/tenants`, claro e escuro:
  - O header (`<header class="lk-header">`) mostra apenas o ícone da seção + o título "Organizações" à esquerda; não há botão "+ Nova organização" no header.
  - Abaixo do header, na primeira linha do conteúdo: o texto "Gerencie as organizações da plataforma e seus owners." à esquerda e o botão "+ Nova organização" à direita, na mesma linha (`flex items-center justify-between gap-4`).
  - O `span.lk-page-icon` do header tem `data-accent="lime"` e fundo em gradiente verde lime (`#a3e635` → `#4d9a06`) com glifo branco.
- `/observability`, claro e escuro:
  - O `span.lk-page-icon` do header tem `data-accent="lime"` com o mesmo gradiente verde lime e glifo branco; nenhuma outra mudança visual (título, tabs e cards iguais a antes).
- Spot-check em uma página de outro grupo (ex.: `/channels`, grupo `automation`): um `super_admin` não acessa `/channels` (`web/admin/src/lib/rbac.ts:54-58`); realize essa conferência em sessão separada, logado com perfil de tenant (ex.: `setupAuth(page)` no Playwright descartável — role padrão `admin` — ou as credenciais demo `admin@demo.com` / `admin123` com `NEXT_PUBLIC_SHOW_DEMO_CREDENTIALS=true`, quando o backend usa `SEED_ADMIN_PASSWORD=admin123` do `.env.example`), e confirme que o ícone do header continua com o acento anterior (teal) — nenhuma mudança visual fora de `/tenants` e `/observability`.
- Nenhum outro arquivo foi tocado (sem mudança de CSS, i18n ou outros grupos).

Use apenas o seletor de tema do header para alternar claro/escuro; não alterne a classe `dark` no `<html>` pelo DevTools e recarregue, pois o recarregamento restaura o tema definido pelos cookies (`web/admin/src/components/theme-provider.tsx:69-73`). Para alternar sem clicar no seletor, altere a preferência persistida — o cookie `theme` (`light`/`dark`/`system`; `web/admin/src/lib/theme.ts:15`) — e recarregue. Encerre o dev server ao final.

- [ ] **Step 3: Higiene antes do merge**

- Confirme que o diff do branch contra `main` contém somente os dois arquivos de produção (mais o arquivo deste plano, se commitado à parte) e não inclui `prototype.html`, CSS, i18n, e2e ou `next-env.d.ts`:

```powershell
git diff --name-only main...HEAD
```

Expected: `web/admin/src/app/(dashboard)/tenants/page.tsx` e `web/admin/src/components/layout/nav-config.ts`, além dos artefatos deste plano já commitados na branch (`docs/superpowers/2026-12-22-161131-platform-header-polish/spec-platform-header-polish.md` e `docs/superpowers/2026-12-22-161131-platform-header-polish/plan-platform-header-polish.md`). `prototype.html` e `web/admin/next-env.d.ts` não aparecem.

- Se `web/admin/next-env.d.ts` estiver modificado por build/dev, restaure com `git checkout -- web/admin/next-env.d.ts` e não commite.
- Antes de cada commit (inclusive o do plano/correções), o controlador roda `code-review-graph update` na raiz do repositório; se a ferramenta reportar que o grafo foi construído em outra branch, roda `code-review-graph build` (`AGENTS.md` da raiz).
- Cada commit de task contém apenas o arquivo listado em `Files:` da respectiva task; o arquivo deste plano é commitado separadamente e o trabalho é resubmetido ao `revisor-senior` antes do merge.
