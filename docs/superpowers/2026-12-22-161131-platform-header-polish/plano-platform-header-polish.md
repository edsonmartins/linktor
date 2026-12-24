# Plano — PR 13: Polish do header das páginas de plataforma

Branch: `feat/platform-header-polish-upstream` (posição 12; empilhada sobre `feat/tenant-owner-edit-upstream`, PR 12) · Issue upstream: **#170** · Origem: pick `7e10c339` (PR #61 do fork)

## Por quê
Na página **Organizações** (`/tenants`, admin de plataforma), o botão "+ Nova organização" ficava solto
no header, desalinhado do texto descritivo da página. Além disso, o grupo de navegação `platform`
(Organizações + Observabilidade) usava o acento `blue`, fora da família de cores do resto do admin
(verde/lime) — o ícone do header destacava numa cor que não existe em nenhum outro lugar da UI.
Issue: #170.

## O que muda (as DUAS alterações da issue #170 — sem modificar CSS)
1. **Organizações: botão "+ Nova organização" à direita da descrição**
   (`web/admin/src/app/(dashboard)/tenants/page.tsx`):
   - o `<Button>` "+ Nova organização" (`t('newTenant')`, ícone `Plus`) sai dos children do `<Header>`
     — o header passa a renderizar só ícone + título (`<Header title={t('title')} />`);
   - o `<p>` da descrição (`t('subtitle')` = "Gerencie as organizações da plataforma e seus owners.")
     e o `<Button>` vão para um container `flex items-center justify-between gap-4`, ficando o texto à
     esquerda e o botão à direita da mesma linha; o handler (`setEditing(undefined)` +
     `setFormOpen(true)`) e o dialog são preservados.
2. **Cabeçalhos: acento do grupo `platform` de `blue` para `lime`**
   (`web/admin/src/components/layout/nav-config.ts`):
   - no grupo `platform` (itens `/tenants` e `/observability`), `accent: 'blue'` → `accent: 'lime'`;
   - o `header.tsx` já aplica `data-accent={section.accent}` no `span.lk-page-icon`, e
     `[data-accent='lime']` já existe em `globals.css` (`--accent-from: #a3e635; --accent-to: #4d9a06`,
     glifo branco via `.lk-page-icon`; `.dark [data-accent='lime']` com `--accent-ink: #bef264`) — o
     ícone do header fica verde na mesma família do sidebar, **sem nenhuma mudança de CSS** (tipo
     `Accent` e demais grupos `service`/`automation`/`insights`/`admin` intactos).
3. **Efeitos visuais aceitos (registrados na issue) — em ambas as páginas**:
   o `<main data-accent>` (layout do dashboard) herda o acento do grupo, então nas duas páginas-alvo,
   além do ícone do header:
   - `/observability`: os cards da aba **Estatísticas** (`.lk-stat` / `.lk-stat-icon`) passam de azul
     para lime;
   - `/tenants`: o **estado vazio** (`EmptyArt` sem `accent` herda o acento da seção) também passa de
     azul para lime.
   É consequência do design system existente, confinada às duas páginas-alvo (o grupo `platform` só
   contém `/tenants` e `/observability`); desacoplar exigiria mudança de CSS fora do escopo.

## Critérios de aceite da issue #170 (mapeamento explícito)
- [ ] **Botão "+ Nova organização" na linha da descrição, alinhado à direita** — alteração 1
      (`tenants/page.tsx`: container `flex items-center justify-between gap-4` com `<p>` + `<Button>`;
      header só com ícone + título). Coberto pela validação visual (claro/escuro) e pelo e2e
      `tenants.spec.ts` (o botão "New organization" segue acessível e abrindo o dialog).
- [ ] **Grupo `platform` com acento lime; ícone do header verde** — alteração 2 (`nav-config.ts`:
      `accent: 'lime'`; `span.lk-page-icon[data-accent="lime"]` em `/tenants` e `/observability`,
      gradiente `#a3e635 → #4d9a06` com glifo branco, sem CSS novo). Coberto pela validação visual e
      pelo e2e `observability.spec.ts`.
- [ ] **`npx tsc --noEmit` limpo; e2e de tenants e observabilidade passam** — `npx tsc --noEmit` em
      `web/admin` exit 0; `npx playwright test e2e/tenants.spec.ts e2e/observability.spec.ts` → 9 passed
      (6 + 3), executados **localmente antes da F4** (o CI só dispara após a abertura do PR e é
      conferido antes da aprovação/merge; ver Verificação). Nenhum e2e assere posição do botão no
      header nem `data-accent`; nenhum teste é criado ou alterado (spec do fork).
- [ ] **Mudança visual documentada com print no PR** — capturar `/tenants` na F3a (botão na linha da
      descrição à direita + ícone do header verde), commitar em `docs/screenshots/`, substituir
      explicitamente o placeholder do body pela URL **absoluta** do fork e verificar a renderização
      **no PR aberto (F4)**, antes da aprovação/merge (ver Pendente).

## Adaptações e resoluções de conflito
Nenhuma — pick limpo (`7e10c339` = PR #61 do fork). O commit atual da branch (evidência local
`9e6f83eb`, pós-F0) já contém apenas
`web/admin/src/app/(dashboard)/tenants/page.tsx`, `web/admin/src/components/layout/nav-config.ts` e a
pasta `docs/superpowers/2026-12-22-161131-platform-header-polish/` (spec + plano do fork preservados,
conforme precedente dos PRs #139 e #152). Sem revert de #146/#160/#161; `prototype.html` não entra
(não commitado, conforme a spec do fork); sem mudança de CSS, i18n ou e2e.

## Verificação (específica)
- **TypeScript**: em `web/admin`, `npx tsc --noEmit` → exit 0 sem saída (critério da issue; baseline da
  branch verificado no plano do fork).
- **E2E de tenants e observabilidade** (critério da issue — **execução local obrigatória antes da
  F4**): em `web/admin`, `npx playwright test e2e/tenants.spec.ts e2e/observability.spec.ts` → **9
  passed** (6 de `e2e/tenants.spec.ts` + 3 de `e2e/observability.spec.ts`; resultado no fork: 9
  passed; execução local na branch **pendente** até a F3d/antes da F4). Nenhum dos 9 asserta a posição
  do botão no header nem o `data-accent` do ícone, então seguem verdes sem alteração. Se a porta 3000
  estiver ocupada, usar a config temporária do Playwright fora do repo (porta 3200; passos no `Final
  Verification` do plano do fork). **O CI não é pré-condição da F4**: `.github/workflows/ci.yml:7-8`
  dispara `pull_request` para `main` apenas **após a abertura do PR (F4)**; o job `admin`
  (`ci.yml:71-106`) roda `npx tsc --noEmit` + `npx playwright test` e é conferido **depois da abertura
  do PR, antes da aprovação/merge**.
- **Build do admin (local, obrigatório antes da F4)**: em `web/admin`, `npm run build` → exit 0. O job
  `admin` do CI (`ci.yml:71-106`) **não** roda `npm run build` (só `npx tsc --noEmit` + `npx playwright
  test`), então o build precisa ser verificado localmente na branch antes da F4.
- **Validação visual do alinhamento e dos ícones** (critério da issue; temas claro e escuro, nas duas
  páginas — passos no `Final Verification` Step 2 do plano do fork):
  - `/tenants`: header com apenas ícone + título "Organizações" (sem botão no header); na primeira
    linha do conteúdo, "Gerencie as organizações da plataforma e seus owners." à esquerda e
    "+ Nova organização" à direita, na mesma linha; `span.lk-page-icon` com `data-accent="lime"`
    (gradiente verde lime, glifo branco); estado vazio também lime (efeito aceito).
  - `/observability`: `span.lk-page-icon` com `data-accent="lime"` (mesmo gradiente/glifo); cards da
    aba Estatísticas também lime (efeito aceito); nenhuma outra mudança visual.
  - Spot-check em página de outro grupo (ex.: `/channels`, grupo `automation`, sessão de tenant):
    ícone continua com o acento anterior (teal) — nenhuma mudança visual fora de `/tenants` e
    `/observability`.
- **Go (não tocado neste PR)**: `go vet ./...` e `go build ./...` limpos; `go test ./...` verde **com
  os 3 skips pré-existentes de Windows** (`TestDescarteSaiNoLog`, `TestInferMimeType`,
  `TestLocalClient_Upload_InvalidDirectory` — confirmados na baseline `upstream/main`). `make test` (`Makefile:31` = `go test -v ./...`, local, sem `-race`) **não** é o CI; a
  suíte integral equivalente é o job `backend` do CI (`go test -race -count=1 ./...`, Linux, sem
  skips — `.github/workflows/ci.yml:31-32`), com execução **pendente** (o CI só roda após a abertura
  do PR). O diff do branch só toca `web/admin`.
- **Higiene**: comparar com a branch do PR 12 (não com `main`, pois a cadeia empilhada inclui os PRs
  anteriores): `git diff --name-only feat/tenant-owner-edit-upstream...HEAD` contém somente
  `web/admin/src/app/(dashboard)/tenants/page.tsx`,
  `web/admin/src/components/layout/nav-config.ts` e
  `docs/superpowers/2026-12-22-161131-platform-header-polish/` (spec + plano do fork preservados);
  após a F3a, inclui também o print em `docs/screenshots/` e o próprio plano de port
  `docs/superpowers/2026-12-22-161131-platform-header-polish/plano-platform-header-polish.md` (nome
  distinto, sem sobrescrever o `plan-`/`spec-` do fork); sem CSS, i18n, e2e, `prototype.html` ou
  `next-env.d.ts`.

## Dependências (alinhadas ao body pr-13.md)
**Depende de #172 (PR 12 — edição de nome e e-mail do owner do tenant; branch
`feat/tenant-owner-edit-upstream`)** — mergeado antes (stack da série; mesmo `tenants/page.tsx`).
Requisito da issue #170 (página de Organizações / gestão de tenants/`super_admin`, PR 4/#164) já está
presente na cadeia.

## Pendente
- **Print (visual — obrigatório, CONTRIBUTING.md:76)**: o body tem o placeholder
  `[PRINT — header da página Organizações]`. Na **F3a**:
  1. subir o admin da branch (`http://127.0.0.1:3000`, `superadmin@demo.com` / `superadmin123`) e
     capturar `/tenants` mostrando o botão "+ Nova organização" na linha da descrição à direita e o
     ícone do header verde (lime); opcionalmente `/observability` para o ícone verde;
  2. salvar em `docs/screenshots/` (ex.: `docs/screenshots/platform-header-polish.png`) e commitar
     com `git commit -s` (após `code-review-graph update`);
  3. **substituir explicitamente o placeholder `[PRINT — header da página Organizações]` no body
     `pr-bodies/pr-13.md` pela URL **absoluta** do fork (precedente plan-12/plan-14: PR cross-repo, link relativo não renderizaria até o merge) (`![Header da página Organizações com o botão à
     direita da descrição e ícone verde](https://raw.githubusercontent.com/LeonardoDiasRR/linktor/feat/platform-header-polish-upstream/docs/screenshots/platform-header-polish.png)`);
  4. **verificar a renderização da imagem no PR aberto (F4)**, antes da aprovação/merge (nenhum `[PRINT` restante no body).
- **Antes da F4 (local, na branch)**: `npx tsc --noEmit`, `npm run build` e
  `npx playwright test e2e/tenants.spec.ts e2e/observability.spec.ts` (9 passed) em `web/admin` —
  **pendentes**; o CI (`.github/workflows/ci.yml:7-8`) só dispara após a abertura do PR (F4), então
  os jobs `backend`/`migrations`/`admin`/`docs` são conferidos **depois da abertura, antes da
  aprovação/merge** (não são pré-condição da F4).
- Pass de docs (commit deste plano como
  `docs/superpowers/2026-12-22-161131-platform-header-polish/plano-platform-header-polish.md`, nome
  distinto dos arquivos do fork) e criação do PR (F4).

## PR
Body: `pr-bodies/pr-13.md` (checklist honesto: resultado real de testes, 3 skips de Windows, e2e
local antes da F4 e CI conferido após a abertura, print substituído na F3a) · Spec de origem (fork, no
branch): `docs/superpowers/2026-12-22-161131-platform-header-polish/spec-platform-header-polish.md`
(e `plan-platform-header-polish.md`; plano de port:
`docs/superpowers/2026-12-22-161131-platform-header-polish/plano-platform-header-polish.md`) · Spec
do fluxo: `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md` (cópia acessível).
