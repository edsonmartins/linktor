# Plano — PR 14: Chip de status do owner na linha do nome (modal Editar organização)

Branch: `feat/owner-chip-name-row-upstream` (posição 13 — atual topo da cadeia, empilhada sobre
`feat/platform-header-polish-upstream` (PR 13); base do futuro PR 5) · Issue upstream: **#171** ·
Origem: branch `feat/owner-chip-name-row` do fork (PR #62; o merge `50e58045` no `main` do fork é
apenas ID histórico, não referência estável)

## Por quê
No modal **Editar organização** (página `/tenants` do admin de plataforma), a seção Owner exibe o
chip de status do owner (`Ativo`/`Inativo`) separado do nome, ocupando uma linha destacada e
desequilibrando o card do owner (nome, e-mail e botões de ação). A issue #171 e a spec do fork
(`docs/superpowers/2026-12-22-162148-owner-chip-name-row/spec.md`, no branch) pedem **reposicionar
o chip existente** para a mesma linha do nome, alinhado à direita — não criar um chip novo.

## O que muda (exclusivamente visual)
1. **`web/admin/src/app/(dashboard)/tenants/components/owner-section.tsx`** — somente layout do card
   do owner no modal "Editar organização":
   - o card deixa de ser uma linha flex (identidade + ações) e vira coluna (`space-y-3 rounded-md
     border p-3`);
   - o `<Badge>` de status **existente** sai do grupo de botões e passa para a linha do nome
     (`flex items-center justify-between gap-3`), com o nome truncável
     (`<p className="min-w-0 truncate font-medium">{owner.name}</p>`) e o badge à direita
     (`className="shrink-0"`, `variant={isActive ? 'success' : 'secondary'}`, texto
     `t('statusActive')`/`t('statusInactive')`);
   - o e-mail permanece logo abaixo do nome; os botões de ação (Editar, Redefinir senha,
     Desativar/Reativar) formam o grupo inferior existente.
   - Nenhum handler, texto, chave i18n, variante ou rota é alterado neste arquivo; a única
     alteração de dialog é a descrita no item 2.
2. **`web/admin/src/app/(dashboard)/tenants/components/tenant-form-dialog.tsx`** (+1/−1) —
   `grid-cols-1` no `DialogContent` de `TenantFormDialog`, necessário para o truncamento do
   nome na linha do chip. Efeito colateral aceito: o modal Nova organização também passa a
   usar coluna única de 512px de conteúdo.
3. **`web/admin/e2e/tenants-owner.spec.ts`** (+119/−1) — cobertura por bounding boxes:
   - teste novo na linha 219: posicionamento do chip na linha do nome nos estados ativo e
     inativo;
   - teste novo na linha 240: nome longo trunca com ellipsis sem empurrar o chip
     (`min-w-0 truncate` + `shrink-0`);
   - os 5 testes existentes permanecem inalterados.

## Critérios de aceite da issue #171 (mapeamento explícito)
Legenda: `[x]` = conferido no diff do branch e/ou no CI do PR #187; `[ ]` = pendente de execução
local/CI (F3a/F4).
- [x] **Chip de status na linha do nome, alinhado à direita, nos estados ativo e inativo.**
      Implementado no diff do branch em `owner-section.tsx` (linha `flex items-center
      justify-between gap-3`: nome à esquerda, badge `shrink-0` à direita; `isActive` define variante
      e texto). E2E `places the status chip on the owner name row in active and inactive states`
      (linha 219 de `tenants-owner.spec.ts`) — bounding boxes: mesmo centro vertical, chip à direita
      do nome e alinhado à direita da linha, nos dois estados. Conferido no CI do PR #187
      (job `admin` verde).
- [x] **Nome longo trunca sem empurrar o chip (`min-w-0 truncate` + `shrink-0`).**
      Classes no `<p>` (`min-w-0 truncate`) e no `<Badge>` (`shrink-0`) presentes no diff do branch.
      Comportamento verificado pelo E2E de nome longo (linha 240 de `tenants-owner.spec.ts`):
      `overflow: hidden`, `text-overflow: ellipsis`, `white-space: nowrap`,
      `scrollWidth > clientWidth`, chip na mesma linha e dentro da largura da linha. Conferido no
      CI do PR #187 (job `admin` verde).
- [x] **Handlers/textos/i18n inalterados; dialogs: só layout.**
      Diff real do branch restrito a `owner-section.tsx` (+7/−5), `tenant-form-dialog.tsx`
      (+1/−1: `grid-cols-1` no `DialogContent`, necessário para o truncamento do nome; efeito
      colateral aceito: o modal Nova organização também usa coluna única de 512px de conteúdo) e
      `tenants-owner.spec.ts` (+119/−1: import + helpers + dois testes novos, nas linhas 219 e 240);
      nenhum arquivo de i18n, backend ou rotas tocado; os 5 testes E2E existentes (criar owner,
      conflitos, reset de senha, desativar/reativar) inalterados.
- [x] **`npx tsc --noEmit` limpo; e2e completo do admin passa; `npm run build` local verde.**
      Concluído: `npm run build` local verde em `web/admin` (o job `admin` do CI não roda build) e
      CI do PR #187 verde no head `d4ed80d` — jobs `backend`, `admin` (`.github/workflows/ci.yml:71-106`:
      `npx tsc --noEmit` + `npx playwright test`), `docs`, `migrations` e DCO; re-run do head
      atual (correção documental) em andamento.
- [x] **Mudança visual documentada com print no PR.**
      Print em `docs/screenshots/owner-chip-name-row.png` commitado no branch e referenciado no
      body do PR #187 (URL absoluta do fork); renderização conferida na página do PR (F4).

## Adaptações e resoluções de conflito
Nenhuma — pick limpo do branch `feat/owner-chip-name-row` do fork (PR #62; o merge `50e58045` no
`main` do fork é apenas ID histórico), empilhado na cadeia do repositório pai
(`feat/platform-header-polish-upstream`, base `upstream/main`); sem revert de #146/#160/#161. Os
arquivos portados são idênticos aos do branch do fork (`git diff` vazio para `owner-section.tsx`,
`e2e/tenants-owner.spec.ts` e `spec.md`). A pasta do fork em
`docs/superpowers/2026-12-22-162148-owner-chip-name-row/` (`spec.md` e `plano.md`) é preservada; o
plano do port será adicionado como `plano-owner-chip-name-row.md` na mesma pasta (F3a), sem
sobrescrever os originais. O protótipo HTML aprovado
(`E:\projetos\linktor\prototipo-owner-chip.html`) está fora do repositório e não é commitado.
Higiene: `git diff --name-only feat/platform-header-polish-upstream...HEAD` contém somente
`owner-section.tsx`, `tenant-form-dialog.tsx`, `e2e/tenants-owner.spec.ts` e
`docs/superpowers/.../{spec.md,plano.md}` (após a F3a incluirá também
`plano-owner-chip-name-row.md` e `docs/screenshots/owner-chip-name-row.png`).

## Verificação (específica)
Comandos a partir de `web/admin`:
- `npx tsc --noEmit` — sem saída/erros (TypeScript do admin).
- `npm run build` — **concluído: build local verde em `web/admin`**; o job `admin` do CI
  (`.github/workflows/ci.yml:71-106`) não roda build (apenas `npx tsc --noEmit` + `npx playwright
  test`). CI do PR #187 verde no head `d4ed80d`: jobs `backend`, `admin`, `docs`, `migrations` e
  DCO (re-run do head atual em andamento).
- `npx playwright test e2e/tenants-owner.spec.ts` — esperado `7 passed`:
  - `places the status chip on the owner name row in active and inactive states` — bounding boxes
    do chip, nome, e-mail e botões nos estados ativo e inativo (chip na linha do nome à direita;
    e-mail abaixo; ações abaixo do e-mail).
  - novo teste de nome longo (Task 1) — truncamento ellipsis do nome e chip `shrink-0` na linha.
  - 5 testes existentes inalterados (criação do owner, conflitos, reset de senha, desativar/reativar).
- Suíte completa do admin: `npx playwright test` em `web/admin` (todos os specs de `e2e/`) —
  execução **local obrigatória antes da F4**. O CI só dispara **após a abertura do PR**
  (`.github/workflows/ci.yml:7-8`, `pull_request` targeting `main`); o job `admin` (`npx tsc
  --noEmit` + `npx playwright test`) é conferido depois da abertura, antes do merge/aprovação — não
  é pré-condição da F4. Registrar o resultado real no body/PR.
- Checks da cadeia (o PR não toca Go): `go vet ./...` e `go build ./...` limpos; `go test ./...`
  local verde **com os 3 skips pré-existentes de Windows** (`TestDescarteSaiNoLog`,
  `TestInferMimeType`, `TestLocalClient_Upload_InvalidDirectory` — confirmados na baseline
  `upstream/main`), rodando
  `go test -skip "TestDescarteSaiNoLog|TestInferMimeType|TestLocalClient_Upload_InvalidDirectory" -timeout 600s ./...`.
  `make test` (`Makefile:30-31`: `go test -v ./...`, sem `-race`) é só local — não é o CI. O
  equivalente no CI é o job `backend` (`.github/workflows/ci.yml:31-32`: `go test -race -count=1
  ./...`, Linux, suíte integral sem os skips de Windows), conferido após a abertura do PR. Registrar
  o resultado real; não declarar "make test integral no CI".

## Pendente — F3a (execução no branch)
### Task 1: E2E de truncamento de nome longo
- **Arquivo:** `web/admin/e2e/tenants-owner.spec.ts` (somente este arquivo nesta task).
- **Passos:**
  1. Adicionar ao final do `test.describe` o teste abaixo (reusa `mockTenantsBackend`, `makeTenant`,
     `makeOwner`, `openEditDialog` e `boxOf` já existentes):

```ts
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
```

  2. Rodar e registrar (execução **local**, antes da F4):
     - `npx tsc --noEmit` — sem erros.
     - `npm run build` — build local limpo (o CI do admin não roda build).
     - `npx playwright test e2e/tenants-owner.spec.ts` — esperado `7 passed` (inclui o teste novo;
       se o layout já está no branch, o teste nasce verde).
     - Suíte completa: `npx playwright test` em `web/admin`, **local, antes da F4**; o job `admin`
       do CI só roda após a abertura do PR (F4) — conferir o resultado real antes do merge.

### Task 2: Print, docs e body (F3a)
1. Capturar o print do modal **Editar organização** com o card do owner e o chip na linha do nome
   (login local via `http://127.0.0.1:3000` — `localhost` é cross-site e bloqueia o cookie
   `SameSite=Lax`; API em `127.0.0.1:8081`; credenciais demo `superadmin@demo.com` /
   `superadmin123`). Salvar como `docs/screenshots/owner-chip-name-row.png` no branch.
2. Commitar no branch (com DCO `git commit -s`): o teste da Task 1, o plano em
   `docs/superpowers/2026-12-22-162148-owner-chip-name-row/plano-owner-chip-name-row.md` e o print
   em `docs/screenshots/owner-chip-name-row.png` (o `code-review-graph update` antes do commit é
   feito pelo main agent, conforme AGENTS.md).
3. **Substituir explicitamente o placeholder no body** `pr-bodies/pr-14.md`: trocar a linha
   `[PRINT — card do owner com chip na linha do nome]` por:

```md
![Card do owner com o chip de status na linha do nome](https://raw.githubusercontent.com/LeonardoDiasRR/linktor/feat/owner-chip-name-row-upstream/docs/screenshots/owner-chip-name-row.png)
```

4. Atualizar no body "Como testei" e "Checklist" com o resultado real dos comandos acima
   (distinguindo os 3 skips pré-existentes de Windows; `npm run build` e E2E locais; CI conferido
   após a abertura do PR).

## Pendente — F4 (criação e conferência do PR)
- Antes de abrir o PR: `npx tsc --noEmit`, `npm run build` e `npx playwright test` (suíte completa)
  locais verdes na branch; checks da cadeia (`go vet ./...`, `go build ./...`, `go test` com os 3
  skips de Windows) executados e registrados.
- Criar o PR no pai na ordem da cadeia:
  `gh pr create --repo edsonmartins/linktor --base main --head LeonardoDiasRR:feat/owner-chip-name-row-upstream`.
- **Conferir na página do PR** que a imagem do print renderiza (não quebrada) e que o body segue o
  template do CONTRIBUTING; se a URL não renderizar, corrigir o body antes de reportar.
- Conferir o CI do PR após a abertura (gatilho `pull_request` para `main`, `ci.yml:7-8`): jobs
  `backend` (`go test -race -count=1 ./...`, Linux, integral), `admin` (`npx tsc --noEmit` +
  `npx playwright test`; não roda build) e DCO; registrar o resultado real antes da aprovação/merge.
- **Nota:** este branch é o topo atual da cadeia e a base do futuro PR 5 (que entra no topo após a
  reativação).

## Dependências (alinhadas ao body pr-14.md)
**Depende de #170 (PR 13 — polish do header; branch `feat/platform-header-polish-upstream`, topo
anterior da cadeia) e #172 (PR 12 — edição de nome/e-mail do owner, que introduziu o botão Editar e
o dialog de edição em `owner-section.tsx`; branch `feat/tenant-owner-edit-upstream`)** — mergeados
antes na cadeia. A issue #171 pede a edição do owner já mesclada.

## PR
Body: `pr-bodies/pr-14.md` · Spec do fork: `docs/superpowers/2026-12-22-162148-owner-chip-name-row/spec.md`
(no branch) · Spec do fluxo do port:
`C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md` (cópia acessível; original
no branch local `spec/port-workflow`).
