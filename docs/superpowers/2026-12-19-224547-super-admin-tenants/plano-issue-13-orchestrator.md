# Plano Orquestrador — Issue #13: Super admin de plataforma e gestão de tenants

> **Para o agente orquestrador:** este plano é conduzido pelo agente principal (main agent), que possui TODOS os despachos — subagentes nunca despacham subagentes. As etapas e os fallbacks seguem o `AGENTS.md` do repositório: **planos escritos pelo `dev-senior`**, código pelo `dev-junior`, revisão de código durante execução pelo `revisor-pleno`, revisão de planos e PRs pelo `revisor-senior`. A execução de cada track usa a skill `subagent-driven-development` (um `dev-junior` por tarefa do plano da track, com revisão de cada tarefa). Este plano não antecipa as tarefas arquivo-a-arquivo dos planos das tracks; a granularidade "uma tarefa, um arquivo" vive nesses planos.

**Goal:** Conduzir as 6 specs da issue #13 pelo ciclo completo (spec → plano → código → PR → merge), respeitando as ondas de dependência das specs (01 → 02/03/04 → 05 → 06), com veredito de revisão em cada gate e um PR por track.

**Architecture:** Um gate inicial (Tarefa 1: revisão deste plano + PR de docs com este plano e as 6 specs) publica tudo na `main`. Depois, seis tracks em worktrees isoladas seguem o mesmo pipeline: `dev-senior` escreve o plano de implementação da track (skill `writing-plans`) → `revisor-senior` revisa o plano (gate `APROVADO`, conferindo a rastreabilidade critério→tarefa/verificação) → o agente principal conduz a `subagent-driven-development` (um `dev-junior` por tarefa, revisão de cada tarefa pelo `revisor-pleno`) → revisão final de código pelo `revisor-pleno` sobre o head pós-rebase → PR com `gh` (base `main`) → revisão do PR pelo `revisor-senior` (gate de merge) → merge → `code-review-graph update`. A track A (spec 01) é o gate das demais: B, C e D executam em paralelo após o merge de A; E executa após D; o plano F (UI) é rascunhado em paralelo com os demais planos, mas a execução de F só começa após o merge de A, em paralelo com as backends (arquivos disjuntos em `web/admin`, e2e com API mockada conforme a spec 06), e só faz merge após B e E. Se a `main` avançar antes do PR (outra track mergeou primeiro), a track faz rebase → reroda os testes → nova revisão final do `revisor-pleno` → só então abre ou atualiza o PR. Antes de despachar a execução de cada track, o branch é rebasado na `main` corrente (com os pré-requisitos já mergeados: A para B/C/D/F; A e D para E) e o plano é validado contra o código real desses pré-requisitos, repetindo o gate `APROVADO` se o plano mudar.

**Tech Stack:** Go 1.26 + Gin + pgx/goose (backend), Next.js + TypeScript + Playwright (web/admin), `gh` CLI, `code-review-graph`, subagentes `dev-senior`/`dev-junior`/`dev-pleno`/`revisor-pleno`/`revisor-senior`.

## Global Constraints

- Base de tudo: `main` **após o merge da Tarefa 1** (este plano + as 6 specs). Antes desse merge: nenhum branch de track, nenhum código, nenhum despacho de implementação.
- Nunca trabalhar diretamente na `main` (`AGENTS.md`); um branch por track. As specs e este plano vivem apenas no branch/PR de docs da Tarefa 1; cada track acrescenta somente o próprio plano e o próprio código.
- O plano de cada track precisa de `APROVADO` do `revisor-senior` (fallback `revisor-pleno`, skill `reviewing-plans`) antes de qualquer tarefa de implementação ser despachada; o gate do plano confere a rastreabilidade de cada critério de aceite da spec para tarefa(s) e verificação(ões) correspondentes. Critério sem tarefa/verificação → `REJEITADO`.
- Numeração de migrations fixada pelas specs, sem colisão entre tracks: track A usa `00023_super_admin_platform_user.sql`; track E usa `00024_users_one_owner_per_tenant.sql`. Nenhuma outra track cria migration.
- Toda evidência exigida na saída da execução é específica por track (listada em cada tarefa de execução) e deriva dos critérios de aceite da spec correspondente.
- Gate de merge: o agente principal despacha `revisor-senior` (fallback `revisor-pleno`, skill `code-review`) com o número do PR e seu `headRefOid` confirmado via `gh pr view`. Registrar o SHA efetivamente revisado, o `headRefOid` do PR e a base `origin/main` conferida no momento da revisão. Somente com `APPROVED` nesse SHA: após a aprovação do PR, executar novo check de base e head (passo 5 do protocolo por worktree) — `--match-head-commit` confere somente o head, não a base. Mudança de base ou head invalida a aprovação: repetir a revisão do plano (`reviewing-plans`) para docs (Task 1) ou os testes e a revisão final de código para as tracks, sempre seguidos de nova revisão do PR. Com base e head ainda idênticos ao par aprovado, executar `gh pr merge $numeroPR --repo LeonardoDiasRR/linktor --match-head-commit $shaAprovado`.
- Toda publicação de track, inclusive correções de PR, exige base `origin/main` atualizada, rebase se necessário, testes verdes e revisão final de código aprovada **antes** do push. Reenviar o PR ao mesmo revisor somente após conferir o SHA remoto. Push não fast-forward só com `--force-with-lease` registrado para o branch da própria track.
- Ciclo de rejeição (passos 2–4 do `AGENTS.md`): primeiro corretor é `dev-pleno` (plano ou código); segunda rejeição consecutiva → `dev-senior` (fallback `dev-pleno`, passo 3 do `AGENTS.md`); terceira rejeição consecutiva → `dev-senior` (fallback `dev-pleno`) reescreve o plano dividindo em subtarefas menores de responsabilidade única, e o ciclo recomeça pela revisão do plano. `dev-junior` nunca corrige artefato rejeitado nem escreve planos — só escreve código novo nas execuções das tracks (Tasks 14, 17, 20, 23, 26, 29); o fallback de escrita de plano (passos 1 e 4) é `dev-pleno`, e o de escrita de código é `dev-pleno` quando `dev-junior` estiver indisponível.
- Após cada merge na `main`: rodar `code-review-graph update` na raiz do repositório; se o graph reportar branch diferente, rodar `code-review-graph build`.
- TDD (critério das specs): testes novos falham antes da implementação (vermelho) e passam depois (verde), com evidência registrada por track.
- Dependências de merge e resolução de conflitos (DAG): A primeiro (fundação); B, C e D dependem apenas de A (mergeiam em qualquer ordem após A); E depende de A e D; F tem a execução após A e o merge após B e E. As tracks compartilham `cmd/server/main.go` e `pkg/testutil/mock_repos.go` (sobreposições declaradas no mapa abaixo), além dos artefatos Swagger gerados (`docs/docs.go`, `docs/swagger.json`, `docs/swagger.yaml`) sobrepostos entre B e E; conflitos são resolvidos no rebase de cada track sobre a `main` corrente, um PR por vez, com rerodagem dos testes e nova revisão final após cada rebase (os artefatos Swagger são regenerados após o rebase).
- Idioma: specs e planos em pt-BR; código e comentários Go no estilo do repositório (inglês).
- Repositório de destino dos PRs: `LeonardoDiasRR/linktor` (origin/fork), base `main`.

## Artefatos de origem

- Spec 01: `docs/superpowers/2026-12-19-224547-super-admin-tenants/spec-01-platform-super-admin.md`
- Spec 02: `docs/superpowers/2026-12-19-224547-super-admin-tenants/spec-02-tenant-management-api.md`
- Spec 03: `docs/superpowers/2026-12-19-224547-super-admin-tenants/spec-03-tenant-inactive-enforcement.md`
- Spec 04: `docs/superpowers/2026-12-19-224547-super-admin-tenants/spec-04-tenant-role-guards.md`
- Spec 05: `docs/superpowers/2026-12-19-224547-super-admin-tenants/spec-05-platform-owner-provisioning.md`
- Spec 06: `docs/superpowers/2026-12-19-224547-super-admin-tenants/spec-06-admin-ui-tenants.md`
- Este plano: `docs/superpowers/2026-12-19-224547-super-admin-tenants/plano-issue-13-orchestrator.md`
- Issue: https://github.com/LeonardoDiasRR/linktor/issues/13

## Mapa de arquivos das tracks

| Track | Branch / worktree | Arquivos principais (tocar somente estes; o plano da track pode declarar extras) |
|---|---|---|
| A — spec 01 | `feat/issue-13-super-admin-foundation` / `../linktor-13-foundation` | `internal/domain/entity/user.go`, `role.go`; `internal/infrastructure/database/migrations/00023_super_admin_platform_user.sql`; `internal/infrastructure/database/user_repo.go`, `seed.go`, `observability_repo.go`; `internal/application/service/observability.go`; `internal/api/middleware/auth.go` (+ middleware novo de escopo de tenant); `internal/api/handlers/observability.go`; `cmd/server/main.go` (grupos de rotas); `pkg/testutil/mock_repos.go`; testes dessas áreas |
| B — spec 02 | `feat/issue-13-tenant-management-api` / `../linktor-13-tenant-api` | `internal/api/handlers/admin_tenant.go` (novo); `internal/application/service/tenant.go`; `internal/domain/repository/tenant.go`; `internal/infrastructure/database/tenant_repo.go`, `seed.go` (PlanFree); `cmd/server/main.go` (rotas `/admin/tenants`); `pkg/testutil/mock_repos.go`; artefatos swagger gerados; testes |
| C — spec 03 | `feat/issue-13-tenant-inactive-enforcement` / `../linktor-13-inactive` | `internal/application/service/auth.go`, `message.go`; `internal/api/middleware/` (middleware de tenant ativo, novo); `internal/api/handlers/webhook.go`; `internal/outbound/worker.go`; `cmd/server/main.go` (wiring); mocks; testes |
| D — spec 04 | `feat/issue-13-tenant-role-guards` / `../linktor-13-role-guards` | `internal/api/handlers/user.go`; `internal/application/service/user.go`; `internal/infrastructure/database/user_repo.go` (`FindByEmail` case-insensitive); mocks; testes |
| E — spec 05 | `feat/issue-13-owner-provisioning` / `../linktor-13-owner` | `internal/api/handlers/` (handler de owner de plataforma, novo); `internal/application/service/user.go`; `internal/domain/repository/user.go`; `internal/infrastructure/database/user_repo.go`, `migrations/00024_users_one_owner_per_tenant.sql`; `cmd/server/main.go` (rotas owner); `pkg/testutil/mock_repos.go`; artefatos swagger gerados; testes |
| F — spec 06 | `feat/issue-13-admin-ui-tenants` / `../linktor-13-admin-ui` | `web/admin/src/**` (páginas `/tenants`, `nav-config.ts`, `sidebar.tsx`, `rbac.ts`, `api.ts`, `types/index.ts`, `i18n/locales/{pt-BR,en,es}.json`); `web/admin/e2e/tenants*.spec.ts` (novos); `web/admin/e2e/helpers.ts`; `web/admin/e2e/observability.spec.ts` |

Sobreposições conhecidas entre tracks: `cmd/server/main.go` (A/B/C/E), `pkg/testutil/mock_repos.go` (A/B/C/D/E), `user_repo.go` (A/D/E), `seed.go` (A/B), `service/user.go` (D/E) e os artefatos Swagger gerados `docs/docs.go`, `docs/swagger.json`, `docs/swagger.yaml` (B/E, regenerados após o rebase). Nenhuma track toca `web/admin` além de F. O orquestrador resolve a sobreposição no rebase; dependências explícitas de merge: A → B, C, D; E após A e D; F após B e E (execução de F após A). Se o plano de uma track precisar tocar arquivo fora do mapa, o plano deve declará-lo e o orquestrador resolve antes de despachar a execução.

---

## Phase 1: Publicação do orquestrador e das specs

> **Execução:** nível 1 do grafo de dependências. Ações diretas do agente orquestrador e um despacho de revisão do plano; sem barreira além das dependências declaradas.

### Task 1: Revisão deste plano e publicação do PR de docs (orquestrador + 6 specs)

**Depends on:** []

**Verificação:** `APROVADO` do `revisor-senior` (skill `reviewing-plans`) sobre este plano, conferido contra as 6 specs; PR de docs mergeado na `main` do fork com `APPROVED` no SHA do head submetido ao merge; após `git fetch origin`, o `mergeCommit.oid` do PR é ancestral de `origin/main`; índice atualizado na raiz.

- [ ] O branch `docs/issue-13-super-admin-plans` já existe a partir de `main` com as 6 specs commitadas; commitar SOMENTE este plano no mesmo branch (as specs não entram em nenhum outro commit nem em PR de track).
- [ ] Despachar `revisor-senior` (fallback `revisor-pleno`) com a skill `reviewing-plans`, passando o caminho deste plano, os caminhos das 6 specs (fonte) e o branch `docs/issue-13-super-admin-plans`. Exigir no gate: coerência com as ondas/dependências das specs (01 → 02/03/04 → 05 → 06), despachos e fallbacks conformes ao `AGENTS.md` vigente (planos pelo `dev-senior`), numeração de migrations sem colisão (00023 na A, 00024 na E) e cobertura de cada critério de aceite das specs por tarefa/verificação das tracks. `REJECTED` → ciclo de rejeição para este plano; reenviar ao mesmo revisor após correção.
- [ ] Com `APROVADO`: registrar o par `origin/main` e `git rev-parse HEAD`, executar `git push -u origin docs/issue-13-super-admin-plans` e conferir o mesmo SHA em `git ls-remote origin refs/heads/docs/issue-13-super-admin-plans`. Aplicar os passos 2–4 do protocolo à publicação de docs, substituindo a revisão final de código pela revisão deste plano.
- [ ] Somente na abertura: `gh pr create --repo LeonardoDiasRR/linktor --base main --head docs/issue-13-super-admin-plans` com título no padrão do repositório (ex.: `docs(spec): plano orquestrador e specs da issue #13 — super admin e gestão de tenants`); corpo referencia a issue #13. Conferir que o `headRefOid` corresponde ao commit publicado.
- [ ] Despachar `revisor-senior` (fallback `revisor-pleno`, skill `code-review`) para o PR; com `APPROVED`, aplicar o gate global de merge com `--match-head-commit` no head revisado; registrar número/URL e SHA do merge na `main`.
- [ ] Se a base ou o head mudar, inclusive após `APPROVED`, parar o merge, reconciliar divergências remotas e rebasear em `origin/main` se necessário. No novo par, exigir do `revisor-senior` (fallback `revisor-pleno`) novo `APROVADO` via `reviewing-plans` contra as seis specs antes de republicar, depois novo `APPROVED` via `code-review` no mesmo PR de docs. Repetir o passo 5 antes do merge.
- [ ] Após o merge: atualizar a `main` local para o commit do merge e rodar `code-review-graph update` na raiz sincronizada com a `main`; se o graph reportar que foi construído em branch diferente, rodar `code-review-graph build`.

## Phase 2: Planos de implementação das 6 tracks (dev-senior, paralelas)

> **Execução:** não bloqueante — nível 2 do grafo. 6 tarefas, um despacho `dev-senior` cada, disparadas assim que a T1 for mergeada, para o rascunho dos planos em paralelo; cada track cria a própria worktree como primeiro passo. Atraso em uma track não atrasa as outras. O rascunho do plano é feito contra as specs e contratos; antes de despachar a execução da track, o branch é rebasado na `main` corrente (com os pré-requisitos já mergeados: A para B/C/D/F; A e D para E) e o plano é validado contra o código real desses pré-requisitos (ver Tasks 17, 20, 23, 26, 29), repetindo o gate `APROVADO` se o plano mudar.

### Task 2: Track A — worktree + plano de implementação (dev-senior)

**Depends on:** [1]

**Dispatch:** subagente `dev-senior` (fallback `dev-pleno`), skill `writing-plans`, trabalhando no worktree A.

**Verificação:** `git -C ../linktor-13-foundation branch --show-current` retorna `feat/issue-13-super-admin-foundation`; o arquivo `docs/superpowers/2026-12-19-224547-super-admin-tenants/plano-platform-super-admin.md` existe no worktree A e mapeia cada critério de aceite da spec 01 para tarefa(s) e verificação(ões) correspondentes.

- [ ] Criar a worktree A (`../linktor-13-foundation`) com branch `feat/issue-13-super-admin-foundation` a partir da `main` pós-T1 (skill `using-git-worktrees`).
- [ ] Despachar `dev-senior` com: caminho da spec 01, worktree A, instrução de salvar o plano como `plano-platform-super-admin.md` na pasta da spec (skill `writing-plans`), escopo restrito ao mapa de arquivos da track A (incluindo a migration `00023_super_admin_platform_user.sql`, o grupo de rotas de plataforma e o middleware de escopo de tenant), e exigência de rastreabilidade explícita de cada critério de aceite da spec 01 para tarefa(s) e verificação(ões) no plano.
- [ ] Agente principal commita o plano no branch A quando o subagente reportar (somente o arquivo do plano).

### Task 3: Track B — worktree + plano de implementação (dev-senior)

**Depends on:** [1]

**Dispatch:** subagente `dev-senior` (fallback `dev-pleno`), skill `writing-plans`, trabalhando no worktree B.

**Verificação:** `git -C ../linktor-13-tenant-api branch --show-current` retorna `feat/issue-13-tenant-management-api`; o arquivo `plano-tenant-management-api.md` existe no worktree B e mapeia cada critério de aceite da spec 02 para tarefa(s) e verificação(ões).

- [ ] Criar a worktree B (`../linktor-13-tenant-api`) com branch `feat/issue-13-tenant-management-api` a partir da `main` pós-T1.
- [ ] Despachar `dev-senior` com: caminho da spec 02, worktree B, instrução de salvar o plano como `plano-tenant-management-api.md` na pasta da spec, escopo restrito ao mapa da track B (rotas `/admin/tenants` no grupo de plataforma criado pela spec 01, seed com `PlanFree`, sem rota DELETE), e rastreabilidade explícita critério→tarefa/verificação. O plano consome os contratos da spec 01 (papel `super_admin`, grupo de plataforma) sem depender do código de A já mergeado para ser escrito.
- [ ] Agente principal commita o plano no branch B quando o subagente reportar.

### Task 4: Track C — worktree + plano de implementação (dev-senior)

**Depends on:** [1]

**Dispatch:** subagente `dev-senior` (fallback `dev-pleno`), skill `writing-plans`, trabalhando no worktree C.

**Verificação:** `git -C ../linktor-13-inactive branch --show-current` retorna `feat/issue-13-tenant-inactive-enforcement`; o arquivo `plano-tenant-inactive-enforcement.md` existe no worktree C e mapeia cada critério de aceite da spec 03 para tarefa(s) e verificação(ões).

- [ ] Criar a worktree C (`../linktor-13-inactive`) com branch `feat/issue-13-tenant-inactive-enforcement` a partir da `main` pós-T1.
- [ ] Despachar `dev-senior` com: caminho da spec 03, worktree C, instrução de salvar o plano como `plano-tenant-inactive-enforcement.md` na pasta da spec, escopo restrito ao mapa da track C (sem migrations; middleware de tenant ativo + checagens em login/refresh, webhooks e envios serviço+worker), e rastreabilidade explícita critério→tarefa/verificação.
- [ ] Agente principal commita o plano no branch C quando o subagente reportar.

### Task 5: Track D — worktree + plano de implementação (dev-senior)

**Depends on:** [1]

**Dispatch:** subagente `dev-senior` (fallback `dev-pleno`), skill `writing-plans`, trabalhando no worktree D.

**Verificação:** `git -C ../linktor-13-role-guards branch --show-current` retorna `feat/issue-13-tenant-role-guards`; o arquivo `plano-tenant-role-guards.md` existe no worktree D e mapeia cada critério de aceite da spec 04 para tarefa(s) e verificação(ões).

- [ ] Criar a worktree D (`../linktor-13-role-guards`) com branch `feat/issue-13-tenant-role-guards` a partir da `main` pós-T1.
- [ ] Despachar `dev-senior` com: caminho da spec 04, worktree D, instrução de salvar o plano como `plano-tenant-role-guards.md` na pasta da spec, escopo restrito ao mapa da track D (guardas de `/users`, proteção do owner, e-mail único global na aplicação com `FindByEmail` case-insensitive), e rastreabilidade explícita critério→tarefa/verificação. O helper de e-mail único criado aqui é consumido pela track E (spec 05).
- [ ] Agente principal commita o plano no branch D quando o subagente reportar.

### Task 6: Track E — worktree + plano de implementação (dev-senior)

**Depends on:** [1]

**Dispatch:** subagente `dev-senior` (fallback `dev-pleno`), skill `writing-plans`, trabalhando no worktree E.

**Verificação:** `git -C ../linktor-13-owner branch --show-current` retorna `feat/issue-13-owner-provisioning`; o arquivo `plano-owner-provisioning.md` existe no worktree E e mapeia cada critério de aceite da spec 05 para tarefa(s) e verificação(ões).

- [ ] Criar a worktree E (`../linktor-13-owner`) com branch `feat/issue-13-owner-provisioning` a partir da `main` pós-T1.
- [ ] Despachar `dev-senior` com: caminho da spec 05, worktree E, instrução de salvar o plano como `plano-owner-provisioning.md` na pasta da spec, escopo restrito ao mapa da track E (rotas `/admin/tenants/:id/owner`, migration `00024_users_one_owner_per_tenant.sql`, reuso do helper de e-mail único da spec 04 e de `HashPassword`), e rastreabilidade explícita critério→tarefa/verificação.
- [ ] Agente principal commita o plano no branch E quando o subagente reportar.

### Task 7: Track F — worktree + plano de implementação (dev-senior)

**Depends on:** [1]

**Dispatch:** subagente `dev-senior` (fallback `dev-pleno`), skill `writing-plans`, trabalhando no worktree F.

**Verificação:** `git -C ../linktor-13-admin-ui branch --show-current` retorna `feat/issue-13-admin-ui-tenants`; o arquivo `plano-admin-ui-tenants.md` existe no worktree F e mapeia cada critério de aceite da spec 06 para tarefa(s) e verificação(ões).

- [ ] Criar a worktree F (`../linktor-13-admin-ui`) com branch `feat/issue-13-admin-ui-tenants` a partir da `main` pós-T1.
- [ ] Despachar `dev-senior` com: caminho da spec 06, worktree F, instrução de salvar o plano como `plano-admin-ui-tenants.md` na pasta da spec, escopo restrito a `web/admin/**` (arquivos disjuntos das backends; e2e Playwright com API mockada conforme a spec 06; i18n nos três locales), e rastreabilidade explícita critério→tarefa/verificação. O plano deve prever: atualizar `web/admin/e2e/helpers.ts` (hoje não modela `super_admin` nem `tenant_id` vazio) e `web/admin/e2e/observability.spec.ts` (hoje espera acesso como admin padrão); executar a suíte Playwright completa; verificar os dois lados do gating de rota/menu (incluindo nenhuma chamada de API de plataforma quando negado e bloqueio de rota e menus de tenant para `super_admin`).
- [ ] Registrar no plano F uma dispensa explícita (waiver) apenas do lint da spec 06: `web/admin` não configura linter nem script `lint` e o Next.js 16.3.0 não oferece `next lint`. `npm run build` e `npx tsc --noEmit` continuam obrigatórios e não executam lint.
- [ ] Agente principal commita o plano no branch F quando o subagente reportar.

## Phase 3: Revisão dos planos (revisor-senior, paralelas)

> **Execução:** não bloqueante — nível 3 do grafo. 6 tarefas, um despacho `revisor-senior` cada, disparadas assim que o plano da respectiva track estiver commitado; a revisão de uma track não espera as outras. A revisão do plano é do rascunho contra a spec; o plano é revalidado contra o código real dos pré-requisitos após o rebase pré-execução (Phase 2 e Tasks 17, 20, 23, 26, 29); se o plano mudar, o gate de revisão da track é repetido até novo `APROVADO` antes de despachar a execução.

### Task 8: Revisão do plano A — gate APROVADO

**Depends on:** [2]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `reviewing-plans`, sobre o worktree A.

**Verificação:** veredito `APROVADO` do `revisor-senior` (ou do `revisor-pleno` no fallback) registrado; plano commitado no branch A; rastreabilidade critério→tarefa/verificação conferida no gate.

- [ ] Passar ao revisor: caminho do plano A, caminho da spec 01 (fonte), worktree A.
- [ ] Exigir do revisor no gate que confira a rastreabilidade de cada critério de aceite da spec 01 para tarefa(s) e verificação(ões) do plano; critério sem tarefa/verificação correspondente → `REJECTED`.
- [ ] `REJECTED` → ciclo de rejeição (abaixo); reenviar ao mesmo revisor após correção.

### Task 9: Revisão do plano B — gate APROVADO

**Depends on:** [3]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `reviewing-plans`, sobre o worktree B.

**Verificação:** veredito `APROVADO` registrado; plano commitado no branch B; rastreabilidade conferida.

- [ ] Passar ao revisor: caminho do plano B, caminho da spec 02 (fonte), worktree B; mesma exigência de rastreabilidade critério→tarefa/verificação; `REJECTED` → ciclo de rejeição e reenvio ao mesmo revisor.

### Task 10: Revisão do plano C — gate APROVADO

**Depends on:** [4]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `reviewing-plans`, sobre o worktree C.

**Verificação:** veredito `APROVADO` registrado; plano commitado no branch C; rastreabilidade conferida.

- [ ] Passar ao revisor: caminho do plano C, caminho da spec 03 (fonte), worktree C; mesma exigência de rastreabilidade; `REJECTED` → ciclo de rejeição e reenvio ao mesmo revisor.

### Task 11: Revisão do plano D — gate APROVADO

**Depends on:** [5]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `reviewing-plans`, sobre o worktree D.

**Verificação:** veredito `APROVADO` registrado; plano commitado no branch D; rastreabilidade conferida.

- [ ] Passar ao revisor: caminho do plano D, caminho da spec 04 (fonte), worktree D; mesma exigência de rastreabilidade; `REJECTED` → ciclo de rejeição e reenvio ao mesmo revisor.

### Task 12: Revisão do plano E — gate APROVADO

**Depends on:** [6]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `reviewing-plans`, sobre o worktree E.

**Verificação:** veredito `APROVADO` registrado; plano commitado no branch E; rastreabilidade conferida.

- [ ] Passar ao revisor: caminho do plano E, caminho da spec 05 (fonte), worktree E; mesma exigência de rastreabilidade; `REJECTED` → ciclo de rejeição e reenvio ao mesmo revisor.

### Task 13: Revisão do plano F — gate APROVADO

**Depends on:** [7]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `reviewing-plans`, sobre o worktree F.

**Verificação:** veredito `APROVADO` registrado; plano commitado no branch F; rastreabilidade conferida.

- [ ] Passar ao revisor: caminho do plano F, caminho da spec 06 (fonte), worktree F; mesma exigência de rastreabilidade; `REJECTED` → ciclo de rejeição e reenvio ao mesmo revisor.

## Protocolo por worktree (revisão final, publicação e PR de toda track)

1. **Revisão final:** com árvore limpa, executar `git fetch origin` e registrar `$base = git rev-parse origin/main`. Se `git merge-base --is-ancestor $base HEAD` indicar que a base não está incorporada, executar `git rebase $base`. Registrar `$head = git rev-parse HEAD`, rodar a suíte da track e, somente com testes verdes, revisar `git diff "$base...$head"`. Registrar o par de SHAs, resultado dos testes e veredito por track. Não usar a `main` local.
2. **Publicação:** imediatamente antes de cada push, executar `git fetch origin` e comparar `git rev-parse origin/main` e `git rev-parse HEAD` com o par aprovado. Após o push, conferir com `git ls-remote origin` tanto `refs/heads/main` quanto a ref da track contra o mesmo par, imediatamente antes de abrir ou reenviar o PR. Se a base ou o head local mudar, voltar à revisão final da track afetada (rebase na nova base → testes → revisão). Se o head remoto divergir do publicado, parar e reconciliar a divergência antes de repetir os gates, sem sobrescrever trabalho alheio.
3. **Atualização após rebase:** se o push não for fast-forward, só substituir o head anteriormente publicado pela própria track, usando `git push --force-with-lease="refs/heads/${branch}:$ultimoPublicado" origin $branch`, com o nome do branch da track e o último SHA remoto confirmado nessa track antes do rebase. Sem esse registro ou com lease recusada, parar e investigar. Repetir as conferências do passo 2.
4. **PR:** conferir `gh pr view $numeroPR --repo LeonardoDiasRR/linktor --json baseRefName,baseRefOid,headRefName,headRefOid` na abertura e em cada reenvio. Exigir `main`, branch da track e o par de SHAs aprovado. Em caso de mudança durante a publicação, repetir os passos anteriores na track afetada e atualizar o PR existente, sem criar outro. Só então despachar a revisão do PR.
5. **Re-checagem de base e head após a aprovação do PR (antes do merge):** imediatamente após o `APPROVED` do revisor e antes do merge, executar `git fetch origin`, conferir `gh pr view $numeroPR --repo LeonardoDiasRR/linktor --json baseRefName,baseRefOid,headRefName,headRefOid` e comparar com o par aprovado: `baseRefOid` = `origin/main` = base revisada e `headRefOid` = head aprovado. `--match-head-commit` confere somente o head, não a base. Se a base ou o head mudar, invalidar a aprovação. Para docs, voltar à Task 1 (revisão do plano e do PR); para as tracks, repetir os passos 1–4 (rebase se necessário, suíte, revisão final de código, publicação e revisão do PR). Repetir este passo e registrar o par reconferido antes do merge.

## Phase 4: Execução da track A (fundação — gate das demais tracks)

> **Execução:** não bloqueante — níveis 4–6 do grafo (T14 nível 4, T15 nível 5, T16 nível 6). A track A é o gate das waves 2 e 3: B, C, D, E e F só executam após o merge de A.

### Task 14: Executar o plano A (agente principal conduz; dev-junior por tarefa)

**Depends on:** [8]

**Dispatch:** agente principal conduz a skill `subagent-driven-development` no worktree A: para cada tarefa do plano A despacha um `dev-junior` (implementação) e um `revisor-pleno` (revisão da tarefa, skill `requesting-code-review`); fallbacks do `AGENTS.md` (escrita de código: `dev-pleno` se `dev-junior` indisponível; revisão: `revisor-senior` se `revisor-pleno` indisponível). O ciclo de rejeição do repositório prevalece sobre o loop padrão da skill.

**Verificação (gate de saída):** todas as tarefas do plano A aprovadas e commitadas; `go vet ./...`, `go build ./...` e `go test ./internal/api/middleware/... ./internal/infrastructure/database/... ./internal/application/service/...` verdes; evidência vermelho→verde dos testes novos; e evidência específica: (a) `super_admin` existe sem tenant (`tenant_id NULL`) e a migration `00023` aplica e reverte em PostgreSQL real (up/down); (b) `/observability` exige `super_admin` e usuário de tenant recebe 403; (c) `super_admin` recebe 403 em rotas de tenant e `/me` funciona; (d) seed/bootstrap cria `super_admin` somente via `SEED_SUPER_ADMIN_EMAIL`/`SEED_SUPER_ADMIN_PASSWORD`; (e) logs, stats e cleanup em escopo de plataforma (`TenantID == ""`) funcionam de ponta a ponta, retornando dados de múltiplos tenants e removendo logs antigos de todos sem erro.

### Task 15: Revisão final de código A + abertura do PR A

**Depends on:** [14]

**Dispatch:** subagente `revisor-pleno` (fallback `revisor-senior`), skill `requesting-code-review`, no worktree A.

**Verificação:** veredito `APPROVED` do `revisor-pleno` (ou do `revisor-senior` no fallback) sobre o SHA do head registrado; PR aberto em `LeonardoDiasRR/linktor` com base `main`, head `feat/issue-13-super-admin-foundation` e `headRefOid` igual ao SHA testado e aprovado; número e URL registrados para a Task 16.

- [ ] Aplicar o passo 1 do protocolo: `git fetch origin`, fixar base e head A pós-rebase, rodar a suíte da track e despachar a revisão do diff entre os SHAs registrados.
- [ ] `REJECTED` → ciclo de rejeição no mesmo branch e repetir a revisão no novo SHA antes de qualquer push.
- [ ] `APPROVED` → aplicar o passo 2 do protocolo (push e conferências) e, somente na abertura, `gh pr create --repo LeonardoDiasRR/linktor --base main --head feat/issue-13-super-admin-foundation` com título no padrão do repositório (ex.: `feat(plataforma): perfil super_admin fora de tenant (#13)`); corpo referencia a issue #13 e a spec 01 sem fechar a issue.

### Task 16: Revisão do PR A (revisor-senior) + merge

**Depends on:** [15]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `code-review`, sobre o PR A.

**Verificação:** PR A mergeado na `main` do fork após `APPROVED` do `revisor-senior` (ou do `revisor-pleno` no fallback); número, URL e SHA do merge registrados; `code-review-graph update` (ou `build` no fallback) executado na raiz após o merge.

- [ ] Conferir o par da Task 15 no PR A (passos 4–5 do protocolo). `APPROVED` → re-checar base e head após a aprovação (se `origin/main` avançou ou o head mudou, voltar ao rebase + testes + as duas revisões) e então aplicar o gate global de merge com `--match-head-commit` no head revisado; registrar número/URL e SHA do merge na `main`; atualizar a `main` local e rodar `code-review-graph update` na raiz; se o graph reportar branch diferente, rodar `code-review-graph build`.
- [ ] `REJECTED` → ciclo de rejeição no mesmo branch. A cada correção, repetir a Task 15 (rebase se necessário, suíte verde e revisão final aprovada no novo SHA), publicação da Task 15 (push e conferências, sem recriar o PR) e esta task com o mesmo revisor.

## Phase 5: Wave 2 — tracks B, C e D (execução paralela após o merge de A)

> **Execução:** não bloqueante — níveis 7–9 do grafo (execuções T17/T20/T23 nível 7, revisões finais T18/T21/T24 nível 8, merges T19/T22/T25 nível 9). As três tracks executam em paralelo (arquivos com sobreposições conhecidas resolvidas no rebase, PRs mergeando um por vez sobre a `main` corrente). Antes de despachar cada execução, o branch é rebasado na `main` corrente (com A mergeada) e o plano é validado contra o código real de A; se o plano mudar, repetir o gate `APROVADO` da track antes de executar.

### Task 17: Executar o plano B (agente principal conduz; dev-junior por tarefa)

**Depends on:** [9, 16]

**Dispatch:** agente principal conduz a skill `subagent-driven-development` no worktree B (mesmo padrão da Task 14, com fallbacks do `AGENTS.md`). Antes de despachar qualquer tarefa: rebasear o branch B na `main` corrente (com A mergeada, Task 16), validar o plano B contra o código real de A (papel `super_admin`, grupo `platform`, middleware de escopo) e, se o plano precisar mudar, atualizar o plano no branch e repetir o gate `APROVADO` da Task 9 antes de executar.

**Verificação (gate de saída):** todas as tarefas do plano B aprovadas e commitadas; `go vet ./...`, `go build ./...` e `go test ./internal/api/handlers/... ./internal/application/service/... ./internal/infrastructure/database/...` verdes; evidência vermelho→verde; e evidência específica: (a) `super_admin` cria, lista (paginação, filtro de status, busca por nome/slug), consulta, edita e inativa/reativa tenants; (b) todo tenant criado pela API ou pelo seed nasce com `plan = 'free'`; (c) inativação grava `status = suspended` preservando dados e reativação retorna explicitamente o tenant a `status = active`; (d) usuário de tenant recebe 403 em `/admin/tenants`; (e) swagger regenerado após o rebase (`docs/docs.go`, `docs/swagger.json`, `docs/swagger.yaml`, sobreposição B/E) e atualizado.

### Task 18: Revisão final de código B + abertura do PR B

**Depends on:** [17]

**Dispatch:** subagente `revisor-pleno` (fallback `revisor-senior`), skill `requesting-code-review`, no worktree B.

**Verificação:** `APPROVED` sobre o SHA do head registrado; PR aberto com base `main`, head `feat/issue-13-tenant-management-api` e `headRefOid` igual ao SHA aprovado; número e URL registrados.

- [ ] Aplicar o passo 1 do protocolo (base/head pós-rebase, suíte da track, revisão do diff). `REJECTED` → ciclo de rejeição e repetição no novo SHA.
- [ ] `APPROVED` → passo 2 do protocolo e `gh pr create --repo LeonardoDiasRR/linktor --base main --head feat/issue-13-tenant-management-api` (ex.: `feat(admin): API de gestão de tenants (#13)`); corpo referencia a issue #13 e a spec 02.

### Task 19: Revisão do PR B (revisor-senior) + merge

**Depends on:** [18]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `code-review`, sobre o PR B.

**Verificação:** PR B mergeado na `main` do fork após `APPROVED`; número/URL/SHA do merge registrados; `code-review-graph update` após o merge.

- [ ] Conferir o par da Task 18 (passos 4–5 do protocolo; re-checar base/head após o `APPROVED`); `APPROVED` → gate de merge com `--match-head-commit`; atualizar `main` local; `code-review-graph update`. `REJECTED` → ciclo de rejeição; repetir Tasks 18→19 no mesmo branch até o merge.

### Task 20: Executar o plano C (agente principal conduz; dev-junior por tarefa)

**Depends on:** [10, 16]

**Dispatch:** agente principal conduz a skill `subagent-driven-development` no worktree C (mesmo padrão da Task 14). Antes de despachar qualquer tarefa: rebasear o branch C na `main` corrente (com A mergeada, Task 16), validar o plano C contra o código real de A (grupos de rotas, `RequireTenantUser`) e contra a ordem dos middlewares de `/webhooks` em `cmd/server/main.go`. O dedup Redis do grupo pode responder 200 antes do handler (`internal/api/middleware/webhook_dedup.go`). Nas rotas com `:channelId`, checar o tenant antes do dedup. Em `POST /webhooks/teams` não há `channelId`: garantir que a resolução do canal por audiência/AAD e a validação do token de `TeamsWebhookShared` (`internal/api/handlers/webhook.go`), seguidas da checagem do tenant do canal, precedam qualquer resposta de duplicata. Preservar a deduplicação para tenants ativos. Se o plano precisar mudar, repetir o gate `APROVADO` da Task 10 antes de executar.

**Verificação (gate de saída):** todas as tarefas do plano C aprovadas e commitadas; `go vet ./...`, `go build ./...`, `make test` e `go test ./internal/application/service/... ./internal/outbound/... ./internal/api/handlers/... ./internal/api/middleware/...` verdes; evidência vermelho→verde; e evidência específica: (a) tenant `suspended` bloqueia login e refresh; (b) webhooks do grupo, inclusive duplicatas, retornam 403 sem processar para tenant suspenso. No router com a cadeia de produção e dedup Redis ativo, enviar uma entrega válida a `POST /webhooks/teams` com tenant ativo (200), repeti-la (200, `X-Webhook-Dedup: duplicate`), suspender o tenant e repetir a mesma entrega antes de expirar a chave (403, `{"error":"tenant inactive"}`, sem novo processamento); (c) serviço bloqueia o envio sem persistir nem publicar; para mensagem já enfileirada, o worker registra `tenant_inactive`, publica status `failed` e dá ack sem chamar o sender; (d) reativação restaura login, refresh, envios e processamento normal de webhooks, inclusive de uma entrega inédita recusada durante a suspensão; (e) verificar que as operações de suspensão e reativação não apagam nem reescrevem dados de negócio existentes (mensagens, canais, usuários, histórico de logs), sem impedir os efeitos obrigatórios de (c) e (d); (f) `super_admin` não é afetado.

### Task 21: Revisão final de código C + abertura do PR C

**Depends on:** [20]

**Dispatch:** subagente `revisor-pleno` (fallback `revisor-senior`), skill `requesting-code-review`, no worktree C.

**Verificação:** `APPROVED` sobre o SHA do head registrado; PR aberto com base `main`, head `feat/issue-13-tenant-inactive-enforcement` e `headRefOid` igual ao SHA aprovado; número e URL registrados.

- [ ] Aplicar o passo 1 do protocolo. `REJECTED` → ciclo de rejeição e repetição no novo SHA.
- [ ] `APPROVED` → passo 2 do protocolo e `gh pr create --repo LeonardoDiasRR/linktor --base main --head feat/issue-13-tenant-inactive-enforcement` (ex.: `feat(tenant): bloqueio de login, webhooks e envios com tenant inativo (#13)`); corpo referencia a issue #13 e a spec 03.

### Task 22: Revisão do PR C (revisor-senior) + merge

**Depends on:** [21]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `code-review`, sobre o PR C.

**Verificação:** PR C mergeado na `main` do fork após `APPROVED`; número/URL/SHA registrados; `code-review-graph update` após o merge.

- [ ] Conferir o par da Task 21 (passos 4–5 do protocolo; re-checar base/head após o `APPROVED`); `APPROVED` → gate de merge com `--match-head-commit`; atualizar `main` local; `code-review-graph update`. `REJECTED` → ciclo de rejeição; repetir Tasks 21→22.

### Task 23: Executar o plano D (agente principal conduz; dev-junior por tarefa)

**Depends on:** [11, 16]

**Dispatch:** agente principal conduz a skill `subagent-driven-development` no worktree D (mesmo padrão da Task 14). Antes de despachar qualquer tarefa: rebasear o branch D na `main` corrente (com A mergeada, Task 16), validar o plano D contra o código real de A e, se o plano precisar mudar, repetir o gate `APROVADO` da Task 11 antes de executar.

**Verificação (gate de saída):** todas as tarefas do plano D aprovadas e commitadas; `go vet ./...`, `go build ./...`, `make test` e `go test ./internal/api/handlers/... ./internal/application/service/...` verdes; evidência vermelho→verde; e evidência específica: (a) `owner` cria `admin`, `supervisor` e `agent` do seu tenant; (b) para atores `admin` e `owner`, `PUT` ou `DELETE` válido em `/users/:id` contra um `owner` existente do mesmo tenant retorna 403 `FORBIDDEN`; (c) para esses atores, `POST /users` ou `PUT /users/:id` em alvo não owner solicitando `role=owner` ou `role=super_admin` retorna 400 `VALIDATION_ERROR`; (d) e-mail já usado em qualquer tenant retorna 409 na criação.

### Task 24: Revisão final de código D + abertura do PR D

**Depends on:** [23]

**Dispatch:** subagente `revisor-pleno` (fallback `revisor-senior`), skill `requesting-code-review`, no worktree D.

**Verificação:** `APPROVED` sobre o SHA do head registrado; PR aberto com base `main`, head `feat/issue-13-tenant-role-guards` e `headRefOid` igual ao SHA aprovado; número e URL registrados.

- [ ] Aplicar o passo 1 do protocolo. `REJECTED` → ciclo de rejeição e repetição no novo SHA.
- [ ] `APPROVED` → passo 2 do protocolo e `gh pr create --repo LeonardoDiasRR/linktor --base main --head feat/issue-13-tenant-role-guards` (ex.: `feat(users): regras de papéis e proteção do owner no tenant (#13)`); corpo referencia a issue #13 e a spec 04.

### Task 25: Revisão do PR D (revisor-senior) + merge

**Depends on:** [24]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `code-review`, sobre o PR D.

**Verificação:** PR D mergeado na `main` do fork após `APPROVED`; número/URL/SHA registrados; `code-review-graph update` após o merge.

- [ ] Conferir o par da Task 24 (passos 4–5 do protocolo; re-checar base/head após o `APPROVED`); `APPROVED` → gate de merge com `--match-head-commit`; atualizar `main` local; `code-review-graph update`. `REJECTED` → ciclo de rejeição; repetir Tasks 24→25.

## Phase 6: Wave 3 — track E (owner de plataforma; após o merge de D)

> **Execução:** não bloqueante — níveis 10–12 do grafo (T26 nível 10, T27 nível 11, T28 nível 12). A track E consome o helper de e-mail único e as guardas de owner da track D; por isso executa apenas após o merge de D (e, claro, de A). Antes de despachar a execução, o branch E é rebasado na `main` corrente (com A e D mergeadas) e o plano E é validado contra o código real de D e de A; se o plano mudar, repetir o gate `APROVADO` da Task 12 antes de executar.

### Task 26: Executar o plano E (agente principal conduz; dev-junior por tarefa)

**Depends on:** [12, 25]

**Dispatch:** agente principal conduz a skill `subagent-driven-development` no worktree E (mesmo padrão da Task 14). Antes de despachar qualquer tarefa: rebasear o branch E na `main` corrente (com A e D mergeadas, Tasks 16 e 25), validar o plano E contra o código real de D (helper de e-mail único e guardas de owner) e de A (papel `super_admin`, grupo `platform`) e, se o plano precisar mudar, atualizar o plano no branch e repetir o gate `APROVADO` da Task 12 antes de executar.

**Verificação (gate de saída):** todas as tarefas do plano E aprovadas e commitadas; `go vet ./...`, `go build ./...`, `make test` e `go test ./internal/api/handlers/... ./internal/application/service/... ./internal/infrastructure/database/...` verdes; evidência vermelho→verde; e evidência específica: (a) `super_admin` cria o `owner` de um tenant com senha inicial (mín. 8) e e-mail único global; o owner provisionado recebe acesso total ao tenant (wildcard `*`/`manage` existente, login funciona); (b) existe no máximo um owner por tenant — a migration `00024` cria o índice parcial que rejeita um segundo owner no mesmo tenant em PostgreSQL real (conflito mapeado a 409); (c) `super_admin` redefine senha e desativa/reativa o owner; (d) usuário de tenant recebe 403 nas rotas de owner; (e) admin do tenant não toca no owner via `/users` (403, herdado da D); (f) swagger regenerado após o rebase (`docs/docs.go`, `docs/swagger.json`, `docs/swagger.yaml`, sobreposição B/E) e atualizado.

### Task 27: Revisão final de código E + abertura do PR E

**Depends on:** [26]

**Dispatch:** subagente `revisor-pleno` (fallback `revisor-senior`), skill `requesting-code-review`, no worktree E.

**Verificação:** `APPROVED` sobre o SHA do head registrado; PR aberto com base `main`, head `feat/issue-13-owner-provisioning` e `headRefOid` igual ao SHA aprovado; número e URL registrados.

- [ ] Aplicar o passo 1 do protocolo (base/head pós-rebase com D na `main`, suíte da track, revisão do diff). `REJECTED` → ciclo de rejeição e repetição no novo SHA.
- [ ] `APPROVED` → passo 2 do protocolo e `gh pr create --repo LeonardoDiasRR/linktor --base main --head feat/issue-13-owner-provisioning` (ex.: `feat(admin): provisionamento e gestão do owner do tenant (#13)`); corpo referencia a issue #13 e a spec 05.

### Task 28: Revisão do PR E (revisor-senior) + merge

**Depends on:** [27]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `code-review`, sobre o PR E.

**Verificação:** PR E mergeado na `main` do fork após `APPROVED`; número/URL/SHA registrados; `code-review-graph update` após o merge.

- [ ] Conferir o par da Task 27 (passos 4–5 do protocolo; re-checar base/head após o `APPROVED`); `APPROVED` → gate de merge com `--match-head-commit`; atualizar `main` local; `code-review-graph update`. `REJECTED` → ciclo de rejeição; repetir Tasks 27→28.

## Phase 7: Track F (UI admin; plano em paralelo, execução após A, merge após B e E)

> **Execução:** o plano F é rascunhado e revisado em paralelo com as fases 2–3 (Task 13 aprova o rascunho), mas a execução (Task 29) só começa após o merge de A (Task 16), em paralelo com as Phases 5–6 (arquivos disjuntos em `web/admin`, e2e com API mockada conforme a spec 06). Antes de despachar a Task 29, o branch F é rebasado na `main` corrente (com A mergeada) e o plano F é validado contra o código real de A; se o plano mudar, repetir o gate `APROVADO` da Task 13. O merge da F (Task 31) só ocorre depois de B e E na `main`, para a UI não estrear chamando APIs inexistentes.

### Task 29: Executar o plano F (agente principal conduz; dev-junior por tarefa)

**Depends on:** [13, 16]

**Dispatch:** agente principal conduz a skill `subagent-driven-development` no worktree F (mesmo padrão da Task 14; ferramenta admin: Node 24/npm 11, `npx tsc --noEmit`, `npm run build`, Playwright com `setupAuth` e locale fixado conforme o padrão do repositório). Antes de despachar qualquer tarefa: rebasear o branch F na `main` corrente (com A mergeada, Task 16), validar o plano F contra o código real de A (`/me` de `super_admin`, gating) e, se o plano precisar mudar, repetir o gate `APROVADO` da Task 13 antes de executar.

**Verificação (gate de saída):** todas as tarefas do plano F aprovadas e commitadas; `npx tsc --noEmit` e `npm run build` verdes; lint dispensado conforme a Task 7; suíte Playwright completa verde no `web/admin` (`npx playwright test`), incluindo `observability.spec.ts` atualizado para `super_admin` e os e2e novos; `web/admin/e2e/helpers.ts` atualizado para modelar `super_admin` e `tenant_id` vazio (`UserRole` inclui `super_admin`); e evidência específica: (a) Playwright comprova que `super_admin` vê o menu e acessa `/tenants` e `/observability`, não vê navegação de tenant (conversas, canais, bots) e, ao abrir `/conversations` diretamente, é redirecionado para `/tenants` ou recebe acesso negado; usuários de tenant não veem o menu de plataforma e recebem acesso negado sem nenhuma chamada de API de plataforma (`/admin/tenants*`, `/observability*`); (b) listar (paginação, filtro de status, busca nome/slug), criar, editar e inativar/reativar tenants; (c) criar e gerenciar o owner do tenant (criar, redefinir senha, desativar/reativar); (d) textos nos três locales (`pt-BR`, `en`, `es`).

### Task 30: Revisão final de código F + abertura do PR F

**Depends on:** [29, 19, 28]

**Dispatch:** subagente `revisor-pleno` (fallback `revisor-senior`), skill `requesting-code-review`, no worktree F.

**Verificação:** branch F rebasado na `main` com B e E mergeadas; `npx tsc --noEmit`, `npm run build` e a suíte Playwright completa (`npx playwright test`) verdes nesse head; `APPROVED` sobre o SHA do head registrado; PR aberto com base `main`, head `feat/issue-13-admin-ui-tenants` e `headRefOid` igual ao SHA aprovado; número e URL registrados.

- [ ] Confirmar que B (Task 19) e E (Task 28) estão mergeadas na `main`; aplicar o passo 1 do protocolo (rebase na `main` corrente, rerodar `tsc`, `npm run build` e a suíte Playwright completa, revisar o diff). Anexar ao PR a dispensa de lint da Task 7 e a evidência Playwright da Task 29 sobre bloqueio de rota e ausência de menus de tenant para `super_admin` nesse head. `REJECTED` → ciclo de rejeição e repetição no novo SHA.
- [ ] `APPROVED` → passo 2 do protocolo e `gh pr create --repo LeonardoDiasRR/linktor --base main --head feat/issue-13-admin-ui-tenants` (ex.: `feat(admin): telas de tenants e owner para super_admin (#13)`); corpo referencia a issue #13 e a spec 06.

### Task 31: Revisão do PR F (revisor-senior) + merge

**Depends on:** [30]

**Dispatch:** subagente `revisor-senior` (fallback `revisor-pleno`), skill `code-review`, sobre o PR F.

**Verificação:** PR F mergeado na `main` do fork após `APPROVED`; número/URL/SHA registrados; `code-review-graph update` após o merge.

- [ ] Conferir o par da Task 30 (passos 4–5 do protocolo; re-checar base/head após o `APPROVED`); `APPROVED` → gate de merge com `--match-head-commit`; atualizar `main` local; `code-review-graph update`. `REJECTED` → ciclo de rejeição; repetir Tasks 30→31.

## Phase 8: Fechamento

> **Execução:** nível 15 do grafo. O agente principal fecha a issue somente depois que o head final integrado (`origin/main`) contém os seis merge commits das tracks e o merge do PR de docs, com os gates gerais rodados nesse commit.

### Task 32: Fechar a issue #13 (única tarefa que aguarda as seis tracks)

**Depends on:** [16, 19, 22, 25, 28, 31]

**Verificação:** na `main` final (`git fetch origin`; `$final = git rev-parse origin/main`; os seis merge commits das tracks — Tasks 16, 19, 22, 25, 28 e 31 — e o merge do PR de docs da Task 1 são ancestrais de `$final`), gates gerais verdes rodados nesse commit `$final` (`go vet ./...`, `go build ./...`, `make test`, e em `web/admin` `npx tsc --noEmit` + `npm run build`); `gh issue view 13 --repo LeonardoDiasRR/linktor --json state,comments` mostra `"state": "CLOSED"` e comentário contendo os números e URLs reais dos sete PRs mergeados (docs + A–F).

- [ ] Executar `git fetch origin`, fixar `$final = git rev-parse origin/main` e conferir com `git merge-base --is-ancestor $mergeSha $final` que os seis merge commits das tracks (Tasks 16, 19, 22, 25, 28, 31) e o merge do PR de docs (Task 1) estão contidos em `origin/main`; atualizar a `main` local para `$final` e rodar os gates gerais nesse commit (não no commit de merge da F, que pode ter mergeado antes de C).
- [ ] Conferir os sete PRs (docs + A–F): o PR de docs da Task 1 e, para cada track, `gh pr view $numero --repo LeonardoDiasRR/linktor --json number,url,state,baseRefName,mergedAt` exigindo `MERGED` na `main` com número/URL reais conferidos contra os registros das Tasks 1, 16, 19, 22, 25, 28 e 31.
- [ ] Montar o texto do comentário de fechamento com os números e URLs reais dos sete PRs registrados (docs + A–F), sem placeholders, incluindo o caminho `docs/superpowers/2026-12-19-224547-super-admin-tenants/`; só então executar `gh issue close 13 --repo LeonardoDiasRR/linktor --comment "$comentario"`.

---

## Ciclo de rejeição (qualquer gate de revisão)

Contar `REJEITADO`/`REJECTED` consecutivos por gate e artefato, inclusive entre SHAs do mesmo PR. Uma aprovação intermediária de código não zera a contagem do PR. O agente principal commita as correções no mesmo branch e reenvia ao mesmo revisor após repetir os gates aplicáveis: T1 para docs; para cada track, revisão final → publicação → revisão do PR. Nunca reutilizar testes ou aprovações de outro head. Tracks não afetadas continuam sem bloqueio.

1. Primeira rejeição → despachar `dev-pleno` para corrigir o artefato (plano ou código).
2. Segunda rejeição consecutiva → despachar `dev-senior` (fallback `dev-pleno`) para as mesmas correções.
3. Terceira rejeição consecutiva → despachar `dev-senior` (fallback `dev-pleno`) para reescrever o plano afetado, dividindo a tarefa em subtarefas menores de responsabilidade única (passo 4 do `AGENTS.md`), e recomeçar o ciclo pela revisão do plano (Tasks 8–13 conforme a track). Para o orquestrador ou seu PR de docs (T1), realinhar **este plano** às 6 specs, repetir `reviewing-plans` até `APROVADO` e retomar a T1, sem despachar as Tasks 2–7.

Correção de código rejeitado nunca usa `dev-junior`: o primeiro corretor é `dev-pleno` e o segundo é `dev-senior` (fallback `dev-pleno` no passo 3); `dev-junior` só escreve código novo nas execuções (Tasks 14, 17, 20, 23, 26, 29) — nunca escreve ou corrige planos (o fallback de escrita de plano, passos 1 e 4, é `dev-pleno`).

## Fallbacks de despacho (`AGENTS.md`)

| Ausente | Substituto | Aplica-se em |
|---|---|---|
| `revisor-pleno` | `revisor-senior` | Revisão de cada tarefa de implementação (Tasks 14, 17, 20, 23, 26, 29) e revisões finais de código (Tasks 15, 18, 21, 24, 27, 30) |
| `revisor-senior` | `revisor-pleno` | Revisão do plano orquestrador (Task 1), revisões de plano das tracks (Tasks 8–13) e revisões de PR / gate de merge (Tasks 1, 16, 19, 22, 25, 28, 31) |
| `dev-senior` | `dev-pleno` | Escrita de planos (Tasks 2–7; passo 1 do `AGENTS.md`) e correções/reescritas nos passos 3 e 4 do ciclo de rejeição (segunda/terceira rejeição, plano ou código; `AGENTS.md`: `dev-senior` indisponível no passo 3 → `dev-pleno`) |
| `dev-junior` | `dev-pleno` | Escrita de código nas execuções das tracks (Tasks 14, 17, 20, 23, 26, 29) |

## Critérios de conclusão do plano

- Planos A–F aprovados (`APROVADO` do `revisor-senior`; ou do `revisor-pleno` quando indisponível) com rastreabilidade critério→tarefa/verificação conferida no gate.
- Evidências específicas de execução registradas por track (listadas nas Tasks 14, 17, 20, 23, 26 e 29) e evidência vermelho→verde dos testes novos.
- Sete PRs (docs + A–F) mergeados na `main` do fork com `APPROVED` do `revisor-senior` (fallback `revisor-pleno`) no head efetivamente submetido ao merge, e base/head reconferidos após a aprovação do PR (passo 5 do protocolo). Para cada track de código: base remota e head registrados, testes verdes e revisão final de código aprovada nesse par; o head remoto confere com o SHA aprovado.
- Gates gerais verdes na `main` final na Task 32: `go vet ./...`, `go build ./...`, `make test` e, em `web/admin`, `npx tsc --noEmit` e `npm run build`, rodados no commit `origin/main` que contém os seis merge commits das tracks e o merge do PR de docs.
- `code-review-graph` atualizado após cada merge (Tasks 1, 16, 19, 22, 25, 28, 31), com `code-review-graph build` quando o graph estiver em branch diferente.
- Issue #13 fechada com comentário contendo os números e URLs reais dos sete PRs mergeados (docs + A–F) e o caminho da pasta de specs/planos.
