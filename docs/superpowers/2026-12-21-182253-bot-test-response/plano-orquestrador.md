# Plano Orquestrador — Issue #47: teste de bot exibe a resposta da inferência

> Coordena a implementação da issue #47 como **spec única**, com o ciclo completo de desenvolvimento:
> spec → plano → código → PR → revisão do PR → merge.

**Goal:** o modal **Testar Bot** exibe sempre a resposta da inferência (`content`), sem os campos
**Confiança**/**Escalar?**, e limpa o card da resposta anterior no reenvio — com a regressão e2e
verde.

**Issue:** https://github.com/LeonardoDiasRR/linktor/issues/47
**Branch:** `fix/issue-47-bot-test-response`
**Base:** `origin/main` (`b213549`)

## Artifacts

| Spec | Pasta | Arquivo | Branch |
|------|-------|---------|--------|
| **Bot test response** | `docs/superpowers/2026-12-21-182253-bot-test-response/` | `spec-bot-test-response.md` | `fix/issue-47-bot-test-response` |
| **Integração** | este arquivo | `plano-orquestrador.md` | idem → `main` |

Spec única: o fix é pequeno e coeso (tipo, página, locales, doc do painel e e2e), sem paralelismo a
orquestrar. O plano de implementação (`plano-bot-test-response.md`) nasce na mesma pasta, na Etapa 2.

## Estado de partida (Etapa 0 — concluída)

- Branch `fix/issue-47-bot-test-response` criada de `origin/main` (`b213549`).
- Commit do e2e vermelho cherry-pickado: `2b5e5d6` (`web/admin/e2e/bots-test-modal.spec.ts`,
  3 testes falhando contra o código atual).
- `main` local realinhada a `origin/main`; branch obsoleta `test/bots-test-modal-e2e` removida.
- `code-review-graph update` antes de cada commit (regra do `AGENTS.md`).

## Fluxo de desenvolvimento

### Etapa 1 — Docs (spec + este plano)

1. Commit de `spec-bot-test-response.md` + `plano-orquestrador.md` na branch
   (`docs(spec): ... (#47)`).
2. Gate das specs: self-review do `brainstorming` + revisão do dono (specs **não** passam por
   subagente revisor).
3. Gate deste plano: dispatch de `revisor-senior` (carrega `reviewing-plans`) com o caminho do
   plano e da spec; `APROVADO` antes de qualquer despacho de implementação. `REJEITADO` → corrigir
   e reenviar ao mesmo revisor.

### Etapa 2 — Plano de implementação (`writing-plans`)

1. Dispatch de `dev-pleno` para escrever `plano-bot-test-response.md` na mesma pasta, seguindo a
   skill `writing-plans` e os requisitos R1–R5 da spec.
2. Dispatch de `revisor-senior` com: caminho do plano, caminho da spec e branch. O revisor carrega
   `reviewing-plans` e devolve `APROVADO` ou `REJEITADO`.
3. Nenhuma task de código é despachada antes de `APROVADO`.
4. Em `REJEITADO`: dispatch de `dev-pleno` para corrigir os achados e reenviar ao mesmo
   `revisor-senior`. Segunda rejeição consecutiva: `dev-senior`. Terceira rejeição consecutiva:
   `dev-pleno` reescreve o plano dividindo em subtasks de responsabilidade única e o ciclo recomeça
   na Etapa 2 (fallbacks de disponibilidade conforme `AGENTS.md`).
5. Commit do plano aprovado na branch (`docs(plano): ... (#47)`).

### Etapa 3 — Código (`subagent-driven-development` + TDD)

1. Dispatch de `dev-junior` por task do plano aprovado; cada task toca apenas os arquivos da spec
   (tipo, página, locales, doc do painel, e2e).
2. `revisor-pleno` revisa o código de cada task antes de considerá-la concluída. Em rejeição,
   aplicar o ciclo `dev-pleno` → `dev-senior` → reescrita de subtasks, como em `AGENTS.md`.
3. Verificação (gates da spec):
   - `cd web/admin && npx playwright test e2e/bots-test-modal.spec.ts --reporter=list` — verde
     (4 testes: resposta da inferência, ausência de Confiança/Escalar, limpeza do card na
     pendência e bloqueio de reenvio concorrente).
   - `cd web/admin && npx playwright test e2e/bots.spec.ts e2e/bots-custom.spec.ts --reporter=list`
     — verdes, sem regressão.
   - `cd web/admin && npm run build` — limpo.
   - Chaves i18n: `grep -rn "shouldEscalate" web/admin/src` vazio e, em
     `web/admin/src/app/(dashboard)/bots/[id]/page.tsx`, sem `t('confidence')`/`t('intent')`
     residuais; o token `intent` em outros namespaces (`flows/`, `escalationTypes`) permanece.
4. Commits somente pelo controller, por task, com apenas os arquivos da task;
   `code-review-graph update` antes de cada commit.
5. **Revisão consolidada do diff (AGENTS.md, stage 4):** com todas as tasks commitadas, dispatch
   de `revisor-pleno` carregando a skill `requesting-code-review` para revisar o diff completo da
   branch contra a base (`origin/main`). `APROVADO` é pré-requisito para abrir o PR (Etapa 4). Em
   `REJEITADO`, aplicar o ciclo de correção (`dev-pleno` → `dev-senior` → reescrita de subtasks) e
   reenviar ao mesmo revisor.

### Etapa 4 — Pull request (`github-cli`)

1. Push da branch.
2. `gh pr create --repo LeonardoDiasRR/linktor --base main --head fix/issue-47-bot-test-response`
   com:
   - link da issue #47, da spec e do plano aprovado;
   - resumo do escopo e arquivos alterados;
   - comandos de verificação executados e resultado (e2e vermelho → verde).
3. Registrar o número/URL do PR para a Etapa 5.

### Etapa 5 — Revisão do PR (`code-review` pelo `revisor-senior`)

1. Dispatch de `revisor-senior` com a URL/número do PR, a branch base e o caminho da spec.
2. `APROVADO` libera o merge. `REJEITADO` lista achados; dispatch do fixer do ciclo (`dev-pleno`,
   depois `dev-senior`, depois reescrita em subtasks) na mesma branch, push e reenvio ao mesmo
   `revisor-senior` até `APROVADO`.
3. Nenhum merge ocorre sem `APROVADO`.

### Etapa 6 — Merge

1. Confirmar verificações verdes conforme a Etapa 3.
2. Merge do PR na `main` via GitHub (`gh pr merge`), preservando a revisão aprovada (merge commit,
   padrão do repositório).
3. Pós-merge: atualizar `main` local (`git fetch origin && git switch main && git pull`), remover a
   branch (remota e local) e atualizar o code graph.

## Gates globais

- **Docs:** spec com self-review + revisão do dono; plano orquestrador `APROVADO` pelo
  `revisor-senior`.
- **Plano de implementação:** `APROVADO` pelo `revisor-senior` antes de qualquer código.
- **Código por task:** `revisor-pleno` aprova cada task; e2e do modal verde (4 testes); specs de
  bots verdes; build limpo; sem chaves i18n órfãs.
- **Código consolidado:** diff completo da branch aprovado pelo `revisor-pleno`
  (`requesting-code-review`) antes do PR.
- **PR:** `APROVADO` pelo `revisor-senior`; merge só após aprovação.

## Restrições globais

- **Somente frontend:** nenhum arquivo Go, Swagger ou do MCP é tocado.
- Specs não passam por subagente revisor (gate = self-review + dono); planos e PRs por
  `revisor-senior`; código por `revisor-pleno`.
- Fallbacks de disponibilidade do `AGENTS.md` (ciclo de desenvolvimento) valem para **todas** as
  etapas: revisor de plano/PR `revisor-senior` (fallback `revisor-pleno`); código por
  `revisor-pleno`; fixers `dev-pleno` → `dev-senior` → reescrita de subtasks por `dev-pleno`;
  implementador `dev-junior` (fallback `dev-pleno`).
- Commits apenas pelo controller. Code graph: `code-review-graph update` antes de cada commit; se o
  índice tiver sido construído em outra branch, `code-review-graph build` (AGENTS.md).
- Os arquivos não rastreados `.tmp-genhash/` e
  `docs/superpowers/2026-12-18-183546-bot-custom-api-style/achados-rejeicao-13.md` ficam fora de
  qualquer commit.
- Nenhuma alteração fora dos arquivos da spec.

## Fora de escopo

- Backend Go e Swagger.
- MCP `test_bot` e playground (mesmo descompasso de contrato; issue própria).
- Tratamento de erro da `testMutation`.
