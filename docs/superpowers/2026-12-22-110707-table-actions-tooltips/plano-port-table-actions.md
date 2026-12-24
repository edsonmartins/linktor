# Plano — PR 10: Ícones e tooltips na coluna AÇÕES das data-tables

Branch: `feat/table-actions-upstream` (posição 9 da stack) · Issue upstream: **#174** · Origem: dois picks do fork (IDs históricos dos commits originais: `01928ae7` → fork PR #57; `6cffd544` → fork PR #60)

## Por quê
A coluna AÇÕES das data-tables do admin tinha padrões inconsistentes entre tabelas: botões de
texto (Tenants), menu "..." para apenas 2 ações (Knowledge items), ícones sem tooltip consistente
e nomes acessíveis ausentes em alguns botões (Canned responses, Roles; Sandbox allowlist já tem
`aria-label`), além de
um `title` nativo errado no `Pencil` de Roles. Issue: #174.

## O que muda (regra única da coluna AÇÕES)

- **Ícones only**: ação na coluna AÇÕES é `Button variant="ghost" size="icon"` com ícone lucide
  (botão de texto é proibido).
- **Até TRÊS ícones diretos** (mais comuns primeiro: editar, excluir/inativar). **Mais de 3
  ações** → os 3 primeiros como ícones diretos e as demais em menu "..." (`MoreVertical` +
  `DropdownMenu`). Nenhuma tabela atual excede 3 (Tenants 3; Knowledge items 2; Canned responses
  2; Roles 2 — 1 em role de sistema; Sandbox allowlist 1) → o menu "..." **não é implementado
  neste PR** (regra documentada para tabelas futuras; YAGNI).
- **Tooltip e `aria-label` iguais**: todo ícone é envolvido por `SimpleTooltip` (componente
  existente em `src/components/ui/tooltip.tsx`, Radix; o `TooltipProvider delayDuration={300}`
  global já está em `src/components/providers.tsx` — sem provider novo, sem mudar `tooltip.tsx`/
  `providers.tsx`, sem abstração nova) e o `aria-label` do botão é **exatamente o mesmo texto**
  do tooltip.
- Mapeamento de ícones: editar=`Pencil`; excluir/remover=`Trash2` (`text-destructive`);
  inativar=`Ban`; reativar=`RotateCcw`; overflow=`MoreVertical`.
- **i18n**: nenhuma chave nova; só chaves existentes confirmadas em `en.json`, `pt-BR.json` e
  `es.json` (`common.edit`/`common.delete`, `tenants.actions.edit/deactivate/reactivate`,
  `sandboxAllowlist.remove` via `t('remove')`). Knowledge items mantém inglês fixo (convenção do
  arquivo).

### As CINCO tabelas afetadas (`web/admin/src/app/(dashboard)/...`)

| # | Tabela | Arquivo | Antes | Depois (ícone → tooltip = `aria-label`) |
|---|---|---|---|---|
| 1 | Tenants | `tenants/page.tsx` | 3 botões de texto | `Pencil`→`tenants.actions.edit`; `Ban`→`tenants.actions.deactivate`; `RotateCcw`→`tenants.actions.reactivate`; nomes acessíveis `Edit`/`Deactivate`/`Reactivate` preservados |
| 2 | Knowledge items | `knowledge-base/components/knowledge-item-table.tsx` | menu "..." com 2 ações | `Pencil`→"Edit"; `Trash2` (`text-destructive`)→"Delete"; remove `DropdownMenu`/`MoreVertical` |
| 3 | Canned responses | `canned-responses/page.tsx` | `Pencil`/`Trash2` sem tooltip e sem `aria-label` | `Pencil`→`common.edit`; `Trash2`→`common.delete`; adiciona `const tCommon = useTranslations('common')` e os `aria-label` |
| 4 | Roles | `roles/page.tsx` | `Pencil`/`Trash2`; `Pencil` com `title` nativo errado (`save`/`systemReadonly`) | `Pencil`→`common.edit`; `Trash2`→`common.delete` (só `!r.is_system`); adiciona `tCommon` e `aria-label`; **remove o `title` nativo** |
| 5 | Sandbox allowlist | `sandbox-allowlist/page.tsx` | `Trash2` com `aria-label={t('remove')}` sem tooltip | `Trash2`→`t('remove')`; `aria-label` preservado (= tooltip) |

Inventário: **10 botões só-ícone** na coluna AÇÕES (3+2+2+2+1). Em Roles o `Pencil` existe nas
linhas custom e de sistema, mas o `Trash2` só em role custom (`!r.is_system`).

### e2e de Roles atualizado

`web/admin/e2e/roles.spec.ts`: os 2 seletores que dependiam do `title` removido — `{ name: 'Save' }`
(linha ~217, role custom) e `{ name: 'System roles cannot be edited' }` (linhas ~251-254, role de
sistema) — passam a usar o nome acessível novo **`Edit`**. A asserção
`dialog.getByText('System roles cannot be edited')` (~linha 257) e os demais seletores/asserções
ficam intactos (7 testes). Nenhum outro arquivo de `web/admin/e2e/` é alterado.

## Critérios de aceite da issue #174 (mapeamento explícito)

- [ ] **Todas as tabelas com ações seguem o padrão ícones only (+ menu "..." acima de 3 ações).**
      As 5 tabelas da tabela acima usam `Button variant="ghost" size="icon"`: Tenants deixa os
      botões de texto (`Pencil`/`Ban`/`RotateCcw`); Knowledge items troca o menu "..." de 2 ações
      por `Pencil`+`Trash2` diretos; Canned/Roles/Sandbox já eram ícones e são mantidos; a regra de
      **até 3 ícones diretos** fica documentada (menu "..." só acima de 3; nenhuma tabela atual
      excede; ver Fora de escopo).
- [ ] **Todo ícone da coluna AÇÕES tem tooltip e `aria-label` consistentes.**
      Os 10 botões das 5 tabelas recebem `SimpleTooltip` com o nome da ação e `aria-label` com o
      **mesmo texto** (coluna "tooltip = `aria-label`" da tabela); Roles perde o `title` nativo
      errado; Canned responses ganha os `aria-label` que faltavam.
- [ ] **`npx tsc --noEmit` limpo; e2e das tabelas tocadas (tenants, knowledge-base, roles, canned,
      sandbox) passam.**
      Ver "Verificação": `npx tsc --noEmit` e `npm run build` **locais** na branch (o job
      `admin` do CI roda `npx tsc --noEmit` + `npx playwright test`, **não** roda
      `npm run build`), e os 5 specs Playwright (`e2e/tenants.spec.ts`,
      `e2e/knowledge-base.spec.ts`, `e2e/roles.spec.ts`, `e2e/canned-responses.spec.ts`,
      `e2e/sandbox-allowlist.spec.ts`) executados **localmente antes da F4** — **27 passed**
      esperados (6+4+7+6+4); o job `admin` do CI confere `npx tsc --noEmit` + `npx playwright
      test` depois da abertura do PR targeting `main`.
- [ ] **Mudança visual documentada com print no PR.**
      Print `[PRINT — tabela com ícones + tooltip]` capturado na F3a (dev server local, login
      superadmin em `127.0.0.1:3000`), commitado em `docs/screenshots/` e referenciado no body
      (`CONTRIBUTING.md:76`).

## Adaptações e resoluções de conflito

Nenhuma — picks limpos (i18n auto-merge). Specs/planos do fork preservados no branch em
`docs/superpowers/2026-12-22-094232-table-actions-icons/` e
`docs/superpowers/2026-12-22-110707-table-actions-tooltips/`, conforme o precedente dos PRs #139
e #152 do pai. Sem revert de #146/#160/#161.

## Verificação (específica — critérios 2 e 3 da #174)

Executar em `web/admin` **localmente na branch** (o job `admin` do CI roda só `npx tsc --noEmit`
+ `npx playwright test` — **não** roda `npm run build` — e só dispara após a abertura do PR
targeting `main`):

1. **TypeScript**: `npx tsc --noEmit` → exit 0, sem erros (também roda no job `admin` do CI).
   (Só comprova tipos; **não** comprova sozinho os critérios visuais/a11y/e2e da #174.)
2. **Build Next (obrigatório LOCAL; o CI não roda este passo)**: `npm run build` com
   `NEXT_PUBLIC_API_URL=http://localhost:8081/api/v1` e
   `NEXT_PUBLIC_WS_URL=ws://localhost:8081/api/v1/ws` (valores do `.env.example`, exigidos por
   `next.config.ts` em build de produção) → `✓ Compiled successfully` + 29/29 páginas estáticas.
3. **E2E das CINCO tabelas** (critério 3 — executar **localmente antes da F4**; o job `admin` do
   CI roda `npx playwright test` completo após a abertura do PR, sem `npm run build`):

   ```powershell
   npx playwright test e2e/tenants.spec.ts e2e/knowledge-base.spec.ts e2e/roles.spec.ts e2e/canned-responses.spec.ts e2e/sandbox-allowlist.spec.ts
   ```

   Esperado: **27 passed** = tenants 6 + knowledge-base 4 + roles 7 + canned-responses 6 +
   sandbox-allowlist 4. Com a config temporária (`reuseExistingServer: false`), **não subir o dev
   server manualmente** — deixar o `webServer` da config subir `npx next dev -p 3200`; rodar com
   config Playwright temporária FORA do repo
   (`testDir` em `web/admin/e2e`, `NEXT_PUBLIC_SHOW_DEMO_CREDENTIALS: 'true'`,
   `reuseExistingServer: false`, `--config <temp>/playwright.port3200.cjs`), como no plano do fork
   (`docs/superpowers/2026-12-22-110707-table-actions-tooltips/plano-table-actions-tooltips.md`,
   Final Verification).
   - `e2e/tenants.spec.ts` (6): clica `getByRole('button', { name: 'Edit' | 'Deactivate' |
     'Reactivate' })` → cobre os 3 ícones de Tenants e preserva os nomes acessíveis.
   - `e2e/roles.spec.ts` (7): os 2 seletores atualizados (`Edit` em role custom e em role de
     sistema) + exclusão por posição; a asserção `System roles cannot be edited` no diálogo
     read-only segue. Cobre `Pencil`/`Trash2` e o `aria-label` novo.
   - `e2e/canned-responses.spec.ts` (6): botões da linha por posição (`first()`/`nth(1)`).
   - `e2e/sandbox-allowlist.spec.ts` (4): botão pelo nome acessível `/Remover|Remove/i`.
   - `e2e/knowledge-base.spec.ts` (4): cobre só a lista `/knowledge-base` (não renderiza
     `KnowledgeItemTable`, usada em `/knowledge-base/[id]`); é não-regressão. O `KnowledgeItemTable`
     (2 botões de Knowledge items) é validado no item 4 com Playwright descartável e mocks
     distintos de detalhe e itens; não há e2e automatizado para esses 2 botões nem para hover em
     tabela alguma → a validação de tooltips/nomes acessíveis é a inspeção do item 4.
4. **Tooltips e nomes acessíveis** (critério 2 — validar localmente; no fork: 11/11):
   abrir as 5 páginas com linhas renderizadas (backend local ou Playwright descartável fora do
   repo; Tenants com tenant ativo e suspenso; Roles com linha custom e linha de sistema) e fazer
   hover nos **10 botões** da coluna AÇÕES — **11 hovers** porque o `Pencil` de Roles é conferido
   nas duas linhas (custom e sistema; sistema não tem `Trash2`) — confirmando em cada um:
   - o tooltip (`SimpleTooltip`) mostra o nome da ação (o mesmo texto do `aria-label`);
   - o `aria-label` exposto é **o mesmo texto** do tooltip;
   - em Roles não aparece mais o tooltip nativo do `title` antigo (`Save`/`System roles cannot be
     edited`) em nenhum dos dois Pencils;
   - nenhum erro de `TooltipProvider` no console.

   **Knowledge items exige mocks distintos** (o mock do spec não basta): `e2e/knowledge-base.spec.ts:5`
   mocka só `**/api/v1/knowledge-bases**` com o corpo da **lista** de bases; `KnowledgeItemTable` só
   renderiza em `/knowledge-base/[id]`, cuja página (`knowledge-base/[id]/page.tsx:64-71`) faz
   duas queries com formatos diferentes: `GET /knowledge-bases/{id}` (detalhe, `KnowledgeBase`) e
   `GET /knowledge-bases/{id}/items` (paginado `{data: KnowledgeItem[], pagination: {total, page,
   page_size, pages}}`). Com o mock único do spec, o detalhe recebe o corpo da lista (sem
   `name`/`type`/`status` de `KnowledgeBase`) → `kb.type` indefinido (quebra em
   `kb.type.toUpperCase()`/`typeIcons[kb.type]`; com resposta vazia, cai em "Knowledge base not
   found") e a tabela nunca renderiza. No Playwright descartável (fora do repo), abrir
   `/knowledge-base/kb-1` com rotas **separadas** (registrar as específicas depois da genérica —
   no Playwright a última rota registrada que casa tem prioridade — ou usar globs exatos):
   - `**/api/v1/knowledge-bases/kb-1` → `200` `{success:true, data:{id:'kb-1', name:'Product FAQ',
     type:'faq', status:'active', item_count:1, description:'', config:{}, last_sync_at:null,
     created_at:'2024-01-01T00:00:00Z', updated_at:'2024-01-15T00:00:00Z'}}`;
   - `**/api/v1/knowledge-bases/kb-1/items**` → `200` `{success:true, data:{data:[{id:'item-1',
     knowledge_base_id:'kb-1', question:'What is Linktor?', answer:'Plataforma de atendimento.',
     keywords:['faq'], source:'manual', metadata:{}, has_embedding:true,
     created_at:'2024-01-01T00:00:00Z', updated_at:'2024-01-01T00:00:00Z'}],
     pagination:{total:1, page:1, page_size:20, pages:1}}}`;
   - confirmar **pelo menos 1 item renderizado** na tabela (ex.: `getByText('What is Linktor?')`
     visível e a linha com os botões `getByRole('button', { name: 'Edit' })` e
     `{ name: 'Delete' }`) antes dos 2 hovers.
5. **Go (inalterado neste PR — só `web/admin` + docs)**: mesmos checks de branch da stack;
   `go vet ./...` e `go build ./...` limpos; `go test ./...` local: verde **exceto as 3 falhas
   pré-existentes de Windows** (`TestDescarteSaiNoLog`, `TestInferMimeType`,
   `TestLocalClient_Upload_InvalidDirectory`, confirmadas na baseline `upstream/main`) — no Windows falham/travam; com `-skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory'` a suíte local fica verde. `make test` é `go test -v ./...` (sem `-race`), local apenas — não é o comando do CI;
   o equivalente integral no CI é o job `backend` (`go test -race -count=1 ./...`, Linux, sem
   skips), que só executa após a abertura do PR — resultado pendente até lá. (Sem alteração de
   código Go, não há teste Go novo aqui.)

## Fora de escopo

- Tabelas sem coluna de ações e o chevron de navegação de `campaigns/page.tsx`.
- Canais já no padrão; `web/landing` e `web/passkey-extension`.
- Componente compartilhado de menu "..." e testes unitários (o admin não tem infra de unit tests;
  só Playwright e2e).

## Dependências (alinhadas ao body `pr-10.md` — seção **Depende de**)

**Depende de #164 (PR 4 — página de Tenants; branch `feat/super-admin-tenants-upstream`) e dos
PRs 1–4 e 6–9 da cadeia — mergeados antes (stack da cadeia).** A dependência funcional é o bloco
AÇÕES de Tenants em `tenants/page.tsx`, criado no PR 4. Na ordem da stack
(1→2→3→4→6→7→8→9→**10**→11→12→13→14; PR 5 no topo), este branch
(`feat/table-actions-upstream`) fica acima do PR 9 (#169, branch
`feat/ai-multimodal-all-providers-upstream`) e abaixo do PR 11 (#173, branch
`feat/ui-tenant-to-organization-upstream`, que depende desta issue #174); sem sobreposição de
arquivos com o PR 9. Base do PR: `main` do pai; head: `LeonardoDiasRR:feat/table-actions-upstream`;
merge por squash na ordem.

## Pendente (F3a/F4)

- **Print** (F3a): `[PRINT — tabela com ícones + tooltip]` → capturar via agent-browser
  (`http://127.0.0.1:3000`, login `superadmin@demo.com`/`superadmin123`) após rebuild da branch,
  commitar em `docs/screenshots/` e referenciar no body.
- **Pass de docs**: commit deste plano em
  `docs/superpowers/2026-12-22-110707-table-actions-tooltips/plano-port-table-actions.md` (nome
  distinto dos arquivos do fork nas duas pastas trazidas) e abertura do PR (F4).
- **E2E + hover (local, antes da F4)**: executar localmente os itens 3 e 4 da Verificação (os 5
  specs Playwright e o hover com mocks distintos de Knowledge items) e registrar o resultado real
  no body antes de abrir o PR. O item 2 (`npm run build` **local** — o CI não roda build) exige
  build local limpo na branch; o resultado registrado no body deve corresponder ao HEAD atual
  (reexecutar se houver novo commit). O job `admin` do CI (`npx tsc --noEmit` + `npx playwright
  test`, sem `npm run build`) e o job `backend` (`go test -race -count=1 ./...`) só rodam depois da
  abertura do PR (`pull_request` targeting `main`) e são conferidos antes do merge.

## PR

Body: `pr-bodies/pr-10.md` (checklist honesto: 3 skips de Windows nos testes Go; e2e das 5 tabelas
com resultado real; build local obrigatório; CI integral pendente) · Specs do fork no branch:
`docs/superpowers/2026-12-22-094232-table-actions-icons/spec-table-actions-icons.md` e
`docs/superpowers/2026-12-22-110707-table-actions-tooltips/spec-table-actions-tooltips.md` ·
Spec do fluxo (cópia acessível): `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md`.
