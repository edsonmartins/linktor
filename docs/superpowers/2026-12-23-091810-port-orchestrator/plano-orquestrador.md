# Plano Orquestrador — Port workflow: 14 PRs do fork para o repositório pai

> Coordena a execução (F3) e a abertura/revisão dos PRs (F4) das 14 contribuições do fork
> `LeonardoDiasRR/linktor` para o repositório pai `edsonmartins/linktor`, conforme a spec-mãe
> `docs/superpowers/2026-12-22-200949-port-workflow/spec-port-workflow.md` (branch local não
> publicada `spec/port-workflow`). A F2 fecha com `APROVADO` do revisor designado
> (`revisor-senior`; fallback `revisor-pleno`) neste arquivo; nenhum passo da F3 começa sem ele.

**Spec-mãe:** `docs/superpowers/2026-12-22-200949-port-workflow/spec-port-workflow.md` (branch `spec/port-workflow`)
**Repositório pai (PRs):** `edsonmartins/linktor` · base `main` · head `LeonardoDiasRR:<branch>`
**Branch deste plano:** `feat/bot-view-models-upstream` (topo da cadeia)
**Worktree:** `E:\projetos\linktor\.worktrees\bot-view-models-upstream`

## Artifacts

Ordem da cadeia (execução/merge empilhados; cada branch sobre o anterior; **PR 5 no topo**):

`PR 1 → PR 2 → PR 3 → PR 4 → PR 6 → PR 7 → PR 8 → PR 9 → PR 10 → PR 11 → PR 12 → PR 13 → PR 14 → PR 5`

| PR | Branch (head no fork) | Issue no pai | Plano no branch | Print (`docs/screenshots/`) | Tip no snapshot |
|----|-----------------------|--------------|-----------------|-----------------------------|-----------------|
| 1 | `feat/multi-attachments-upstream` | #163 | `docs/superpowers/2026-12-17-113431-multi-attachments-core/plano-port-multi-attachments-core.md` | — | `1440b4a1` |
| 2 | `feat/ai-multimodal-custom-upstream` | #165 | `docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/plano-port-ai-multimodal-custom.md` | — | `f480d6a6` |
| 3 | `feat/ai-inline-media-upstream` | #162 | `docs/superpowers/2026-12-21-122003-inline-media-orchestrator/plano-port-ai-inline-media.md` | — | `590fa215` |
| 4 | `feat/super-admin-tenants-upstream` | #164 | `docs/superpowers/2026-12-19-224547-super-admin-tenants/plano-port-super-admin-tenants.md` | `tenants-list.png`, `tenants-owner.png` | `47fc3581` |
| 6 | `feat/bot-output-defaults-upstream` | #168 | `docs/superpowers/2026-12-21-161856-bot-output-defaults/plano-port-bot-output-defaults.md` | `bot-output-defaults-create.png`, `bot-output-defaults-edit-maxtokens.png` | `873abd9f` |
| 7 | `fix/custom-endpoint-error-detail-upstream` | #167 | `docs/superpowers/2026-12-21-164735-custom-endpoint-error-detail/plano-port-custom-endpoint-error-detail.md` | — | `d204a7d0` |
| 8 | `fix/bot-test-response-upstream` | #158 | `docs/superpowers/2026-12-21-182253-bot-test-response/plano-port-bot-test-response.md` | `bot-test-modal-response.png` | `d5aa96a5` |
| 9 | `feat/ai-multimodal-all-providers-upstream` | #169 | `docs/superpowers/2026-12-21-184923-ai-multimodal-all-orchestrator/plano-port-ai-multimodal-all-providers.md` | — | `50f7661a` |
| 10 | `feat/table-actions-upstream` | #174 | `docs/superpowers/2026-12-22-110707-table-actions-tooltips/plano-port-table-actions.md` | `table-actions.png` (commit local `a081bd49`) | `a081bd49` |
| 11 | `feat/ui-tenant-to-organization-upstream` | #173 | `docs/superpowers/20261222-092219-ui-tenant-to-organization/plano-ui-tenant-to-organization.md` | `organizations.png` (commit local `76765d09`) | `76765d09` |
| 12 | `feat/tenant-owner-edit-upstream` | #172 | `docs/superpowers/2026-12-22-100847-tenant-owner-edit/plano-port-tenant-owner-edit.md` | `tenant-owner-edit.png` (commit local `75fbdd0a`) | `75fbdd0a` (ahead 1) |
| 13 | `feat/platform-header-polish-upstream` | #170 | `docs/superpowers/2026-12-22-161131-platform-header-polish/plano-platform-header-polish.md` | `platform-header-polish.png` (pendente) | `e12bc8b3` |
| 14 | `feat/owner-chip-name-row-upstream` | #171 | `docs/superpowers/2026-12-22-162148-owner-chip-name-row/plano-owner-chip-name-row.md` | `owner-chip-name-row.png` (pendente) | `2b86a8f5` (ahead 1) |
| 5 | `feat/bot-view-models-upstream` | #166 | `docs/superpowers/2026-12-23-091810-bot-view-models-tokendraft/plano-bot-view-models-tokendraft.md` (+ `spec-bot-view-models-tokendraft.md`) | `bot-view-models.png` (após F3b) | `5f23dc77` (+ este commit) |

Fora da cadeia (não entram em F3/F4): `feat/ai-dedicated-providers-upstream` e
`feat/bot-custom-api-style-upstream` duplicam #149 e #159, já presentes em `upstream/main`.
SHAs da tabela são o snapshot de 2026-12-23; **planos, bodies e comandos referenciam branches, não
SHAs** (os SHAs se deslocam na F3a).

## Estado verificado (snapshot 2026-12-23)

- **14 branches da cadeia no fork** (`git ls-remote origin`; o fork tem 53 branches ao todo), todas com plano commitado. Cinco pontas
  locais estão 1 commit à frente do origin e serão pushadas na F3a: `feat/table-actions-upstream`
  (`a081bd49`, print), `feat/ui-tenant-to-organization-upstream` (`76765d09`, print),
  `feat/tenant-owner-edit-upstream` (`75fbdd0a`, print), `feat/owner-chip-name-row-upstream`
  (`2b86a8f5`, Task 1 de e2e do PR 14: `tenants-owner.spec.ts` + `tenant-form-dialog.tsx`) e
  `feat/bot-view-models-upstream` (`5f23dc77`, spec + plano do PR 5, + o commit deste
  orquestrador). As demais estão sincronizadas. Tips e prints são snapshot: revalidar
  `git ls-remote origin` e o estado dos prints antes da F3a (capturas podem ter avançado).
- **Planos individuais (F1 completa):** os 14 planos estão commitados nas branches respectivas e
  aprovados pelo `revisor-senior` (correções finais registradas: PR 2 em `f480d6a6`; PR 5 em
  `5f23dc77`).
- **Cadeia Git (verificado):** a linhagem dos commits de feature é linear e todos descendem de
  `upstream/main` = `673fa89f` (#146/#149/#159/#160/#161 presentes; não podem ser revertidos).
  Porém os commits de **plano/print** da F1 ficaram nas pontas das respectivas branches e ainda
  **não** foram propagados para as branches superiores (ex.: o merge-base de
  `feat/ai-inline-media-upstream` com `feat/ai-multimodal-custom-upstream` é o commit de feature
  `8d22951b`, não o tip do PR 2; o de `fix/custom-endpoint-error-detail-upstream` com
  `feat/bot-output-defaults-upstream` é o de feature `5cccc393`, não o tip do PR 6).
  **Duplicata patch-id:** o PR 4 tem o commit de feature `957701af`, com o mesmo patch-id e a mesma
  árvore do `729fd37b` usado pela cadeia dos PRs 6–14 (só divergem committer/mensagem); o rebase da
  F3a mantém um único commit equivalente. O PR 5 está sobre `626b27ac` (plano do PR 14) e **não**
  contém o commit local `2b86a8f5` (Task 1 do PR 14); o rebase da F3a o move para o tip novo do
  PR 14. Todos os commits em `upstream/main..<branch>` têm `Signed-off-by` (DCO).
- **Checks:** PR 14 reportado verde com os 3 skips de Windows (`TestDescarteSaiNoLog`,
  `TestInferMimeType`, `TestLocalClient_Upload_InvalidDirectory`); será reexecutado na F3d.
- **Prints:** PR 4, 6 e 8 têm prints commitados e pushados (`47fc3581`, `873abd9f`, `d5aa96a5`);
  PR 10 (`table-actions.png`), PR 11 (`organizations.png`) e PR 12 (`tenant-owner-edit.png`) têm
  os prints commitados localmente (`a081bd49`, `76765d09`, `75fbdd0a`) e ainda **não pushados**;
  PR 13 (`platform-header-polish.png`) e PR 14 (`owner-chip-name-row.png`) estão **pendentes** de
  captura no snapshot; PR 5 terá print na F3b (`bot-view-models.png`). O contexto recebido
  reportava Docker Desktop indisponível; na verificação deste plano `docker info`/`docker ps`
  responderam (engine `29.10.1`; stack `linktor-admin`/`linktor-backend`/`postgres`/`nats`/
  `minio`/`redis` up, backend healthy) — revalidar antes de capturar; se o Docker estiver
  indisponível, a F3a não fecha sem os prints pendentes.
- **`gh`:** autenticado como `LeonardoDiasRR` (escopos `gist`, `read:org`, `repo`); nenhum PR aberto
  no pai no snapshot (`gh pr list --repo edsonmartins/linktor --state open` → `[]`).
- **Worktree:** `bot-view-models-upstream` limpo em `5f23dc77` + o commit deste plano (a pasta
  `docs/superpowers/2026-12-23-091810-port-orchestrator/` é o único arquivo novo).

## F3a — Pass bottom-up de docs/prints e rebase da cadeia

Pré-condições: F1/F2 aprovados; PR 6 corrigido (4 testes E2E de `max_tokens`) re-aprovado pelo
`revisor-pleno` (fallback `revisor-senior`) — gate F0/spec §7.1; worktree limpo; `git fetch origin`
e `git fetch upstream`; `upstream/main` conferido (`673fa89f`; se tiver avançado, o PR 1 é rebased
sobre o novo `upstream/main` e a F3d valida tudo). Conferir `git worktree list --porcelain` e
liberar as branches da cadeia em checkout em outros worktrees antes de qualquer `switch`/`rebase`
(`git -C <worktree> switch --detach`, sem descartar mudanças, ou remover o worktree auxiliar
limpo): no snapshot o worktree principal está em `feat/platform-header-polish-upstream` (PR 13),
`.worktrees/pr14-test` em `feat/owner-chip-name-row-upstream` (PR 14) e, se existir,
`.worktrees/pr2-ac3` na branch do PR 2; `git switch`/`git rebase` falha se a branch já está em
checkout em outra worktree. Manter as outras worktrees fora das branches da cadeia durante
F3a/F3d.

1. **Pass de prints 10–14 (serial; um build/container admin por vez):**
   - Para cada PR visual, se o PNG já estiver commitado na branch, conferir o visual contra a
     branch e seguir sem novo commit; se ausente, capturar e commitar. No snapshot: PR 10
     (`a081bd49` `table-actions.png`), PR 11 (`76765d09` `organizations.png`) e PR 12
     (`75fbdd0a` `tenant-owner-edit.png`) já têm o PNG local (entram no push único do passo 3);
     PR 13 (`platform-header-polish.png`) e PR 14 (`owner-chip-name-row.png`) estão pendentes de
     captura.
   - Admin buildado da branch, API em `127.0.0.1:8081`; login via `http://127.0.0.1:3000`
     (`localhost:3000` é cross-site e bloqueia cookie `SameSite=Lax`); credenciais
     `superadmin@demo.com` / `superadmin123`. Um branch por vez (build/container único, serial).
   - Em cada branch: capturar o print, `code-review-graph update` e
     `git commit -s -m "docs(admin): print ..."` (só o PNG, PT + DCO). Sem print sintético nem
     placeholder.
   - PR 14 Task 1 (`2b86a8f5`) muda código (`tenant-form-dialog.tsx`) além do e2e: o commit já
     existe; o que falta é `APROVADO` do `revisor-pleno` antes do push (fallback `revisor-senior`).
   - **Bloqueio:** se o Docker Desktop/stack não estiver disponível, os prints ainda ausentes
     (13–14 no snapshot) não podem ser capturados e a F3a não fecha (não há force-push parcial).
     Revalidar `docker info`/`docker ps` antes de começar; o print do PR 5 fica para a F3b.

2. **Rebase bottom-up (serial, worktree única):**
   - Antes de reescrever qualquer coisa, gravar os tips antigos das 14 branches e calcular as bases
     de replay: `base_1 = git merge-base upstream/main <tip_antigo_PR1>`; para cada branch
     seguinte da cadeia, `base_i = git merge-base <tip_antigo_da_anterior> <tip_antigo_desta>`.
     Esses SHAs são o limite do `--onto` e não mudam quando o branch anterior é reescrito.
   - Na ordem `1, 2, 3, 4, 6, 7, 8, 9, 10, 11, 12, 13, 14, 5`:
     `git switch <branch>` · `git rebase --onto <novo_tip_da_anterior> <base_i> <branch>`
     (PR 1: `--onto upstream/main <base_1>`).
   - **Conflito esperado (único nos testes par-a-par de simulação):** PR 3 sobre PR 2 em
     `cmd/server/multimodal_integration_test.go` — o commit de teste do PR 2 (`c8f756d9`:
     `uc`/`requests`/`respond4xx`) e a feature do PR 3 (`ab549196`: `mediaURL`/`mediaGets`)
     alteram o mesmo `v7intFixture`/construtor. Resolver preservando os dois lados (campos e
     métodos de ambos os testes) e rodar `go test ./cmd/server/...` antes do
     `git rebase --continue`; se a resolução tiver dúvida semântica, `revisor-pleno` revisa antes
     do push.
   - **Duplicata patch-id:** ao rebasear o PR 6 sobre o PR 4, o commit `729fd37b` é
     patch-equivalente ao `957701af` já presente; o rebase o descarta (simulado limpo). Conferir
     que sobra **um** commit `feat(tenants)` na linhagem e que a árvore de feature é a mesma
     (`git diff` vazio entre as árvores de `957701af` e `729fd37b`; `git range-diff` dos trechos
     de docs sem mudança de conteúdo).
   - Após cada rebase: `git merge-base --is-ancestor <branch_anterior> <branch>` (exit 0); o plano
     da branch e o PNG (quando visual) existem no topo; DCO preservado nos commits reescritos.
     Conflitos inesperados: parar e reportar (não descartar commits nem reverter
     #146/#149/#159/#160/#161).
   - Resultado esperado: cada branch herda os planos/prints das inferiores; PR 14 contém o e2e
     `2b86a8f5`; PR 5 contém o tip novo do PR 14 + spec/plano/este orquestrador.

3. **Push único:** `git push --force-with-lease origin <as 14 branches na ordem>`; conferir
   `git ls-remote` = tips locais. Registrar no relatório os novos tips (branch → SHA).

## F3b — Implementação do PR 5 (`subagent-driven-development`)

Pré-condição: F3a concluída/pushada; branch `feat/bot-view-models-upstream` sobre o tip novo do
PR 14, limpa.

- **Plano aprovado:** `docs/superpowers/2026-12-23-091810-bot-view-models-tokendraft/plano-bot-view-models-tokendraft.md`
  (spec na mesma pasta; 10 tasks; escopo só `web/admin/**`; backend Go intocado).
- **Typo de referência no plano do PR 5:** o "PR 7" citado no Contexto do plano (`4aaea0ea`,
  modal de teste) é o **PR 8** (`fix/bot-test-response-upstream`, #158); o PR 7
  (`fix/custom-endpoint-error-detail-upstream`, #167) é backend-only. Ler "PR 7" como PR 8 e não
  citar #167 em vez de #158 no body do PR 5.
- **Protocolo (`subagent-driven-development` + plano do PR 5):** controller despacha `dev-junior`
  por task (fallback `dev-pleno`), um subagente novo por task, quando os `Depends on:` da task
  estão aprovados/commitados e os arquivos livres. O implementador deixa as mudanças sem commit; ao
  retorno, o controller commita primeiro apenas os arquivos da task (`code-review-graph update`
  antes; `git commit -s`, PT conventional; registrar `BASE` e `HEAD`), sem esperar revisão.
  `revisor-pleno` (fallback `revisor-senior`) revisa o intervalo commitado `BASE..HEAD` (spec
  compliance + qualidade). Em `REJEITADO`, cada rodada de fix gera um commit próprio (`FIX_BASE` =
  `HEAD` anterior; novo `HEAD_FIX`) e o re-review é escopado só em `FIX_BASE..HEAD_FIX`; o ciclo de
  correção segue `dev-pleno` → `dev-senior` → reescrita em subtasks. A task só é considerada
  aprovada/`complete` com a revisão limpa do intervalo commitado, e só então libera dependentes.
- **Grafo do plano:** Task 1 `[]` — obrigatória primeiro, com baseline vermelho contra a
  implementação atual (nenhuma outra task é despachada antes de aprovada/commitada); Tasks 2, 3,
  4, 7 `[1]`; Task 5 `[1,3,4]`; Task 6 `[1,2]`; Task 8 `[6]`; Tasks 9 e 10 `[4,7,8]` (entre si,
  qualquer ordem). Revalidar o `Depends on:` de cada task no momento do despacho.
- **Ambiente/verificações por task (do plano):** `Test-TaskTypes <arquivo>` (tolera diagnósticos
  em outros arquivos; falha se o arquivo da task tiver diagnóstico); dev server manual
  `npx next dev -p 3100` mantido ativo (Playwright via `-c playwright.local.config.ts`, baseURL
  `http://localhost:3100`, `webServer: undefined`); `npm ci --no-audit --no-fund` se
  `web/admin/node_modules` faltar; `npx playwright install chromium` se preciso; `npm run build`
  com `NEXT_PUBLIC_API_URL='http://localhost:8081/api/v1'` e
  `NEXT_PUBLIC_WS_URL='ws://localhost:8081/api/v1/ws'`.
- **Invariantes:** sem dependências novas; i18n nos três locales; nunca reintroduzir default
  `responses` (PR 6 fixou `DEFAULT_CUSTOM_API_STYLE = 'chat_completions'`); preservar `tokenDraft`
  (#159), `max_tokens` 64000 (PR 6), modal de teste (PR 8); `web/admin/e2e/settings.spec.ts`
  inalterado.
- **Gate final (controller, após Tasks 1–10 aprovadas/commitadas):**
  - `cd web/admin; npx tsc --noEmit` → exit 0
  - `npm run build` (envs acima) → exit 0
  - `npx playwright test -c playwright.local.config.ts e2e/bots-custom.spec.ts e2e/ai-providers-settings.spec.ts e2e/settings.spec.ts` → verde (dev server :3100)
  - `git diff --exit-code feat/owner-chip-name-row-upstream -- web/admin/e2e/settings.spec.ts` →
    exit 0 (**usar a branch base**, não o SHA histórico `626b27ac`, reescrito na F3a)
  - `npx playwright test -c playwright.local.config.ts` (suíte completa) → verde
  - paridade das chaves `bots.*` nos três locales + as 4 chaves novas (probe do plano)
  - Go inalterado: `go vet ./...`, `go build ./...`, `go test` com os 3 skips de Windows (comando
    da F3d)
- **Revisão consolidada:** `revisor-pleno` com `requesting-code-review` revisa o diff completo do
  PR 5 (`feat/owner-chip-name-row-upstream..feat/bot-view-models-upstream`) → `APROVADO` antes da
  F4; em `REJEITADO`, ciclo de correção.
- **Print do PR 5:** após o gate aprovado, capturar `docs/screenshots/bot-view-models.png` (tela de
  criar/editar bot com os campos de IA unificados e `[Ver modelos]`). A UI da branch 5 deve ser
  servida por rebuild/restart do admin com a branch 5
  (`NEXT_PUBLIC_API_URL=http://127.0.0.1:8081/api/v1`) ou pelo dev server `http://127.0.0.1:3100`
  com a API em `127.0.0.1:8081` — não presumir `127.0.0.1:3000`, que serve o último build (PR 14);
  login `superadmin@demo.com` / `superadmin123`. Em seguida `code-review-graph update` +
  `git commit -s` só do PNG, e push fast-forward `git push origin feat/bot-view-models-upstream`.

## F3c — Commit do plano orquestrador (branch do topo)

- Este arquivo é commitado em `feat/bot-view-models-upstream` antes da F3a (sobre `5f23dc77`,
  F2, DCO), incluindo as correções pedidas na F2 (`revisor-senior`; fallback `revisor-pleno`):
  `code-review-graph update`; `git commit -s`; PT; mensagem
  `docs(port): plano orquestrador do port workflow (14 PRs)`. O rebase da F3a o carrega junto com
  os docs do PR 5. Nenhum outro arquivo.
- A F3c, após a F3b, apenas confere que o arquivo está commitado e pushado no topo da branch 5.

## F3d — Verificação final por branch

Serial, uma branch por vez na worktree única, na ordem da cadeia
(`1, 2, 3, 4, 6, 7, 8, 9, 10, 11, 12, 13, 14, 5`), com a árvore limpa. Antes de começar (e sempre
que trocar de branch), conferir `git worktree list --porcelain` e liberar qualquer branch da cadeia
em checkout em outro worktree (`git -C <worktree> switch --detach` ou remover worktree auxiliar
limpo): no snapshot o worktree principal está em `feat/platform-header-polish-upstream` (PR 13),
`.worktrees/pr14-test` em `feat/owner-chip-name-row-upstream` (PR 14) e, se existir,
`.worktrees/pr2-ac3` na branch do PR 2; `git switch` falha se a branch já está em checkout em outra
worktree.

- `go vet ./...` → exit 0, sem saída.
- `go build ./...` → exit 0.
- `go test -timeout 600s -skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory' ./...`
  → verde. O `-skip` cobre somente os 3 testes pré-existentes de ambiente Windows
  (`TestDescarteSaiNoLog`, `TestInferMimeType/.aac_extension`,
  `TestLocalClient_Upload_InvalidDirectory`); não adicionar outros skips. `go test ./...` sem filtro
  é o job de CI/Linux; `make test` (`go test -v ./...` sem skip/timeout) não é o gate local. Flake
  conhecido `internal/adapters/webchat` `TestHandleClientMessage_SameSessionKeepsOneConversation`
  sob carga: repetir a suíte no mesmo SHA e registrar; não entra no `-skip`.
- `npx tsc --noEmit` em `web/admin` nos branches que tocam `web/admin/**`: PR 1, 4, 6, 8, 10, 11,
  12, 13, 14 e 5 (PRs 2, 3, 7 e 9 não tocam o admin). `node_modules` instalado uma vez.
- Integridade por branch: DCO em todos os commits (`git log --format='%B' upstream/main..<branch>`
  com `Signed-off-by:`), ancestralidade da cadeia (`git merge-base --is-ancestor <branch_anterior>
  <branch>`) e de `upstream/main` (`git merge-base --is-ancestor 673fa89f <branch>` — só prova que
  o commit base é ancestral, não ausência de revert), plano e prints presentes.
- **Sem revert de #146/#149/#159/#160/#161 (checagem concreta antes da F4):** em cada branch,
  conferir contra `673fa89f` que os arquivos/contratos das 5 contribuições permanecem
  (`git diff --name-status 673fa89f..<branch> -- <caminhos>` sem `D`/reversão nesses caminhos; a
  única mudança legítima posterior neles é a dos PRs da cadeia) e que os testes de contrato
  continuam presentes e verdes (registrar na matriz F3d):
  - #146: `internal/api/middleware/ratelimit.go`, `ratelimit_config_test.go`,
    `internal/infrastructure/config/config.go` — `go test ./internal/api/middleware/... ./internal/infrastructure/config/...`;
  - #149: `internal/adapters/ai/{modelcatalog,opencode,openrouter,upstreamerr}`,
    `internal/adapters/ai/openai/{client_test.go,custom_provider_test.go}`,
    `cmd/server/dedicated_providers_test.go` — `go test ./internal/adapters/ai/...`;
  - #159: `internal/adapters/ai/custombody`, `internal/adapters/ai/openai/{custom_responses_test.go,responses_test.go}`,
    `internal/api/handlers/{ai_validate_style_test.go,bot_custom_style_probe_test.go,bot_custom_style_requests_test.go,probe_parity_test.go,resolve_custom_discovery_test.go}`,
    `internal/application/service/custom_api_style_*_test.go` — `go test ./internal/adapters/ai/... ./internal/api/handlers/... ./internal/application/service/...`;
  - #160: `internal/api/handlers/message.go`/`message_test.go`, `internal/application/service/message.go`,
    `internal/outbound/{worker.go,dead_letter_test.go}` — `go test ./internal/api/handlers/... ./internal/outbound/...`;
  - #161: `internal/application/service/channel.go`/`channel_media_test.go` — `go test ./internal/application/service/...`.
- Registrar a matriz (branch, tip, vet/build/test/tsc, skips observados, checagem de não-revert
  dos #146/#149/#159/#160/#161) para os bodies.
- Falha = regressão: corrigir na branch via ciclo de desenvolvimento (commit DCO), refazer o
  rebase bottom-up das branches acima, `git push --force-with-lease`, reexecutar a F3d nas branches
  afetadas. Falha só na branch 5 (topo): corrigir e repetir os checks dela. F3d verde é
  pré-condição da F4.

## F4 — Criação e revisão dos 14 PRs no pai

Pré-condições: F3d verde; PR 6 corrigido re-aprovado pelo `revisor-pleno` (fallback
`revisor-senior`); PR 5 consolidado aprovado pelo `revisor-pleno`; `gh auth status` ok
(`LeonardoDiasRR`, escopo `repo`); heads do fork = tips locais; nenhum PR aberto para esses heads.

1. **Bodies** (rascunhos locais em `pr-bodies/`, fora do repo e não commitados nas branches), no
   template de PR do pai (`.github/pull_request_template.md`, seção `O PR` do `CONTRIBUTING.md`) a
   partir das seções `PR`/`Pendente` de cada plano aprovado + resultados reais da F3d (o plano do
   PR 5 não tem seções `PR`/`Pendente`: montar o body do PR 5 a partir de
   `Objetivo`/`Arquitetura`/`Decisões`/`Testes` do plano do PR 5 + o rascunho reconciliado
   `pr-bodies/pr-05.md` + resultados da F3d):

   ```md
   Depende de: #<PR anterior> — merge antes

   ## Por quê
   ...
   ## O que muda
   ...
   ## Como testei
   ...
   ## Checklist
   ...
   ```

   - Ordem de criação = ordem da cadeia: PR 1, 2, 3, 4, 6, 7, 8, 9, 10, 11, 12, 13, 14, 5. A nota
     `Depende de: #X — merge antes` usa o número do PR recém-criado da branch anterior (PR 1:
     `Depende de: nenhuma (base da cadeia)`), mantendo também as dependências funcionais/issue
     descritas no plano (ex.: PR 4 depende dos PRs 1–3; PR 8 depende do PR 7; PR 10 depende do PR 4
     e da stack 1–4/6–9; PR 14 depende dos PRs 12 e 13; PR 5 depende do PR 14 na stack e consome
     PR 6/PR 8). Issues: PR 1 #163, 2 #165, 3 #162, 4 #164, 6 #168, 7 #167, 8 #158, 9 #169, 10
     #174, 11 #173, 12 #172, 13 #170, 14 #171, 5 #166.
   - Prints: substituir qualquer placeholder por URL absoluta do fork
     `![...](https://raw.githubusercontent.com/LeonardoDiasRR/linktor/<branch>/docs/screenshots/<arquivo>.png)`
     sem sobrar `[PRINT`. PR 5 usa `bot-view-models.png`; PR 12/13/14 usam os arquivos da tabela;
     PR 10/11 usam `table-actions.png` / `organizations.png`.
   - Checklist fiel ao template: marcar só o verificado na F3d; no item `make test`, explicar a
     equivalência (local com os 3 skips de Windows; job `backend` do CI em Linux sem skips) em vez
     de afirmar o `make test` literal no Windows.
   - Rascunhos locais existentes (fora do repo, em `pr-bodies/`) devem ser reconciliados antes de
     abrir cada PR: no `pr-bodies/pr-05.md`, trocar a branch citada
     (`feat/bot-view-models-tokendraft-upstream` → `feat/bot-view-models-upstream`), a pasta citada
     (`docs/superpowers/2026-12-22-<hhmmss>-bot-view-models-tokendraft/` →
     `docs/superpowers/2026-12-23-091810-bot-view-models-tokendraft/`), o caminho do plano
     (`plan-05-bot-view-models-tokendraft.md` →
     `docs/superpowers/2026-12-23-091810-bot-view-models-tokendraft/plano-bot-view-models-tokendraft.md`),
     o print (`bot-model-fields.png` → `docs/screenshots/bot-view-models.png`, inclusive a URL raw
     na branch `feat/bot-view-models-upstream`) e corrigir a afirmação de que a branch "ainda não
     existe (topo da cadeia, criado na F3b)" — a branch já existe (spec e plano commitados em
     `5f23dc77` no snapshot); a implementação e os checks ficam para a F3b/F3d, com o checklist
     ainda pendente; nos PRs 4/6/8/10/11/12 marcar
     prints e docs já commitados (o `pr-12.md` marca o print local `75fbdd0a` como pendente;
     atualizar); nos PRs 13/14, marcar prints e docs commitados após a captura/push da F3a; em
     todos, marcar só o que foi efetivamente verificado na F3d e deixar o CI pendente até o
     resultado real.
2. **Criação serial e ordenada:**
   `gh pr create --repo edsonmartins/linktor --base main --head LeonardoDiasRR:<branch> --title "<título PT do plano/commit>" --body-file <arquivo>`
   - Após cada criação: capturar número/URL; usar o número no body do PR seguinte; conferir na
     página do PR que o body segue o template, o checklist renderiza e a imagem do print carrega
     (se não carregar, corrigir com `gh pr edit` antes de reportar).
   - Reportar as 14 URLs em ordem.
3. **CI:** os jobs `backend` (`go vet ./...`, `go build ./...`, `go test -race -count=1 ./...`),
   `migrations`, `admin` (`npx tsc --noEmit` + `npx playwright test`), `docs` (`npm run build` em
   `web/docs`) e DCO rodam no `pull_request` para `main` após a abertura (o primeiro PR de
   contribuidor novo pode aguardar aprovação de mantenedor para rodar — `CONTRIBUTING.md`).
   Registrar o resultado real antes da aprovação/merge; falha de CI → ciclo de correção na branch,
   push e nova espera.
4. **Revisão dos PRs:** dispatch de `revisor-senior` por PR (skill de code review), com URL/número,
   base `main`, branch head, branch predecessora, plano/spec e print. Como os PRs são empilhados
   sobre `main`, o diff vs `main` carrega os PRs inferiores até o merge: o revisor avalia o
   incremento `<branch predecessora>..<branch>` e valida body/issue/print. `APROVADO` por PR;
   `REJEITADO` → ciclo de correção na mesma branch (`dev-pleno` → `dev-senior` → reescrita em
   subtasks), commit DCO, push, reenvio ao mesmo revisor. Correção que toca branch inferior exige
   rebase em cascata das superiores, force-push, F3d nas afetadas e reenvio dos PRs afetados.
   Merge (squash, em ordem) é dos mantenedores; não faz parte da nossa execução.

## Mapa de paralelismo × serial

| Atividade | Modo | Recurso/dependência que serializa |
|---|---|---|
| Captura de prints e builds do admin (F3a) | Serial | Um container/build admin e uma porta 3000; um branch por vez |
| Rebase da cadeia e force-push (F3a) | Serial | Worktree única e histórico empilhado |
| Tasks do PR 5 (F3b) | Paralelo permitido entre tasks independentes do grafo com arquivos livres | Worktree única; commits, `code-review-graph update` e gates são seriais |
| Revisão `revisor-pleno` por task (F3b) | Paralela entre tasks prontas | Cada artefato tem um único revisor; revisar o intervalo commitado (`BASE..HEAD`; re-review `FIX_BASE..HEAD_FIX`), não o worktree em movimento |
| Gate final Playwright/build/dev server (F3b) | Serial | Um dev server manual (`:3100`) e um worktree |
| Commit do orquestrador (F3c) | Serial | Branch do topo |
| Checks `go vet/build/test` e `tsc` por branch (F3d) | Serial | Um worktree (`git switch`); evitar concorrência de cache/testes |
| Preparação dos bodies (F4) | Paralelizável | Conteúdo de cada plano é independente; fechamento da nota de dependência é serial |
| Criação dos PRs (F4) | Serial/ordenada | O número do PR anterior entra no body do seguinte |
| Revisões `revisor-senior` dos PRs (F4) | Sessões independentes em paralelo após abertos | Correções em branch inferior exigem rebase em cascata e reenvio serial |
| CI do pai | Assíncrono (GitHub) | Consultar antes de aprovação/merge; pode aguardar mantenedor no primeiro PR |

## Gates de revisão e ciclo de correção

| Artefato | Gate | Revisor | Fallback | Momento |
|---|---|---|---|---|
| PR 6 corrigido (F0: 4 testes E2E de `max_tokens`) | `APROVADO` | `revisor-pleno` | `revisor-senior` | Antes da F3a (spec §7.1) |
| 14 planos individuais (F1 completa) | `APROVADO` | `revisor-senior` | `revisor-pleno` | Antes da F3a |
| Plano orquestrador (F2, este arquivo) | `APROVADO` | `revisor-senior` (`reviewing-plans`) | `revisor-pleno` | Antes da F3a |
| Código do PR 14 Task 1 (F3a) e das tasks do PR 5 (F3b) | `APROVADO` por task | `revisor-pleno` | `revisor-senior` | Antes do push (PR 14 Task 1, F3a) / após o commit da task, revisão de `BASE..HEAD` (tasks do PR 5, F3b) |
| Diff consolidado do PR 5 | `APROVADO` | `revisor-pleno` (`requesting-code-review`) | `revisor-senior` | Antes da F4 |
| Cada PR no pai (F4) | `APROVADO` | `revisor-senior` | `revisor-pleno` | Após abertura, antes do merge |

Ciclo de correção (qualquer gate): `REJEITADO` → dispatch `dev-pleno` para corrigir e reenviar ao
mesmo revisor; 2ª rejeição consecutiva → `dev-senior`; 3ª rejeição consecutiva → `dev-pleno`
reescreve o plano original em subtasks de responsabilidade única (fallback `dev-junior` se
indisponível) e o ciclo recomeça. Fallbacks de
disponibilidade (AGENTS.md): `revisor-senior` ↔ `revisor-pleno`; `dev-senior` indisponível →
`dev-pleno`; `dev-junior` → `dev-pleno`; `dev-pleno` no plano → `dev-junior`. Nada avança sem
`APROVADO` do revisor designado.

## Riscos e mitigações

| Risco | Mitigação |
|---|---|
| Docker Desktop/admin indisponível bloqueia prints 13–14 | F3a não fecha sem os prints pendentes; sem push parcial; revalidar `docker info`/`docker ps` e o container admin (na verificação atual a stack respondeu); prints 10–12 já estão locais |
| SHAs da tabela/planos deslocam após F3a | Planos, bodies e comandos usam branches; trocar comparações com SHA histórico (ex.: PR 5 `626b27ac`) pela branch base `feat/owner-chip-name-row-upstream` |
| Conflito no rebase: PR 3 sobre PR 2 em `cmd/server/multimodal_integration_test.go` | Único conflito esperado na simulação par-a-par (PR 2 test `c8f756d9` × PR 3 feature `ab549196` no `v7intFixture`); preservar os dois lados, rodar `go test ./cmd/server/...`; dúvida semântica → `revisor-pleno`; demais pares simulados limpos |
| Duplicata patch-id do PR 4 (`957701af` × `729fd37b`) e docs não propagados no snapshot | Rebase bottom-up com `--onto`; conferir um único `feat(tenants)`, árvores iguais e `git merge-base --is-ancestor` por branch; `range-diff` dos docs; nunca descartar commits nem reverter #146/#149/#159/#160/#161 |
| CI do pai não roda no primeiro PR (aprovação de mantenedor) | `gh auth status` ok; abrir mesmo assim e registrar o CI após liberação; não é pré-condição da F4 |
| Falhas de teste pré-existentes de Windows mascararem regressão | Só os 3 skips conhecidos; registrar baseline e resultados por branch; suíte sem filtro é CI Linux |
| PRs empilhados sobre `main` mostram diff acumulado | Revisor avalia o incremento `<branch predecessora>..<branch>`; body traz `Depende de: #X — merge antes`; merges por squash em ordem |
| PR 14 Task 1 altera `tenant-form-dialog.tsx` (código) | Gate `revisor-pleno` antes do push da F3a |
| Branch da cadeia presa em checkout de outro worktree (principal no PR 13, `pr14-test` no PR 14, `pr2-ac3` no PR 2 se existir) | Liberar com `git -C <worktree> switch --detach` (ou remover worktree limpo) antes de F3a/F3d; conferir `git worktree list --porcelain`; worktree única para switch/rebase |
| Arquivos locais não rastreados entrarem em commit | Commit somente do arquivo previsto em cada passo (plano/print/arquivo da task); `git status` limpo antes de cada rebase |

## Critérios de sucesso

- [ ] PR 6 corrigido (4 testes E2E de `max_tokens`) re-aprovado pelo `revisor-pleno` (fallback `revisor-senior`) — gate F0/spec §7.1.
- [ ] F1 (14 planos `APROVADO`) e F2 (este plano `APROVADO` pelo revisor designado — `revisor-senior`; fallback `revisor-pleno`) confirmados.
- [ ] F3a: prints 10–14 commitados e pushados (10–12 já locais; 13–14 capturados; 4/6/8 preservados), e2e do PR 14 revisado, cadeia rebased bottom-up e push único `--force-with-lease`, tudo com DCO.
- [ ] F3b: PR 5 implementado nas Tasks 1–10 (TDD/subagent-driven), gate final verde, diff consolidado aprovado pelo `revisor-pleno`, print `bot-view-models.png` commitado e branch 5 pushada.
- [ ] F3c: `plano-orquestrador.md` commitado no topo da branch 5 com DCO.
- [ ] F3d: 14 branches verdes (`go vet`, `go build`, `go test` com os 3 skips de Windows; `tsc` nos 10 branches que tocam o admin), cadeia íntegra e checagem concreta de não-revert de #146/#149/#159/#160/#161 (contratos/testes contra `673fa89f`) registrada na matriz.
- [ ] F4: 14 PRs abertos no pai na ordem, base `main`/head `LeonardoDiasRR:<branch>`, bodies no template com `Depende de: #X — merge antes`, issues e prints renderizando, URLs reportadas, CI registrado e `APROVADO` do `revisor-senior` em cada PR.

## Decisões registradas

- PR 5 no topo da cadeia (merge por último), conforme spec; PR 14 é a base do PR 5.
- F3a em pass único (prints 10–14 + rebase + um push); print do PR 5 na F3b porque depende da UI nova. O passo de prints confere primeiro PNG já commitado e só captura os ausentes (capturas podem chegar entre o snapshot e a F3a).
- `-skip` granular para os 3 testes de ambiente Windows (sem esconder subtests extras).
- Revisão de PR por incremento (`<branch predecessora>..<branch>`), já que a base de todos é `main`.
- Nome do print do PR 5 definido aqui: `docs/screenshots/bot-view-models.png`.
- Branches duplicadas fora da cadeia (`ai-dedicated-providers-upstream`, `bot-custom-api-style-upstream`) ignoradas.
- Tasks do PR 5 (F3b): refinamento frente à spec §5 ("implementação do PR 5: worktree único") —
  tasks independentes do grafo `Depends on:` do plano do PR 5 podem rodar em paralelo quando os
  arquivos estão livres, mas commits (`code-review-graph update`, `git commit -s`), gates e o dev
  server são seriais (worktree única, um dev server).
