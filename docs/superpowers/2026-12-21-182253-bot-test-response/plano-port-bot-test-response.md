# Plano — PR 8: Modal de teste de bot exibe a resposta da inferência

Branch: `fix/bot-test-response-upstream` (posição 7; empilhada sobre `fix/custom-endpoint-error-detail-upstream`, posição 6) · Issue upstream: **#158** (existente, fechada `NOT_PLANNED` — decisão confirmada do usuário: **manter a referência a #158, sem criar issue nova**) · Origem: pick `0bf4c29e -m 1` (fork PR #48; issue fork #47)

## Por quê
O modal **Testar Bot** lia `testResult.response`, mas `POST /bots/:id/test` retorna `BotResponse`
(`content` = texto da inferência; `confidence` fixo em `0.8`; `should_escalate` não preenchido pelo
teste). A **Resposta** saía vazia e os campos **Confiança** (80.0%) e **Escalar?** (Não) eram
exibidos no lugar. No reenvio, o card da resposta anterior permanecia visível até a nova requisição
terminar.

## O que muda
1. **Contrato alinhado**: `BotTestResult` (`web/admin/src/types/index.ts`) passa a `{ content: string }`;
   o modal (`web/admin/src/app/(dashboard)/bots/[id]/page.tsx`) consome `testResult.content` e exibe
   só o texto; blocos **Confiança**/**Intenção**/**Escalar?** removidos, junto com as chaves i18n
   órfãs `bots.detail.confidence`, `bots.detail.intent` e `bots.detail.shouldEscalate` nos três
   locales (`pt-BR`, `en`, `es`).
2. **Limpeza no reenvio**: `testMutation.onMutate: () => setTestResult(null)` limpa o card antes da
   requisição; `handleTest` vira no-op com `testMutation.isPending` (o botão Enviar já fica
   desabilitado; o guard fecha a entrada por **Enter** e evita reenvio concorrente).
3. **Regressão e2e**: `web/admin/e2e/bots-test-modal.spec.ts` (4 testes) cobrindo resposta visível,
   ausência de Confiança/Escalar?, limpeza do card durante o reenvio pendente e bloqueio de reenvio
   concorrente.
4. **Doc do painel**: `web/docs/docs/painel/bots.md` descreve o resultado do teste só como **Resposta**.

Backend Go, Swagger, MCP e `web/docs/docs/api/bots-e-ia.md` intocados (o endpoint já devolve
`content`; o consumidor do tipo é só a página de detalhe do bot).

## Critérios de aceite da issue #158 (mapeamento explícito)
Critérios da proposta registrada para a #158 (issue existente, fechada `NOT_PLANNED`; sem issue nova):

- [ ] **1. O modal exibe o texto retornado como resposta da inferência.** Atendido por
      `BotTestResult { content: string }` (`web/admin/src/types/index.ts`) + `{testResult.content}`
      no modal (`page.tsx`); e2e 1 `shows the inference response content returned by the test
      endpoint` — o texto de `content` (`Boa Vista é a capital de Roraima.`) fica visível no modal.
- [ ] **2. O modal não exibe os campos Confiança nem Escalar?.** Atendido pela remoção do bloco
      `flex gap-4` (Confiança/Intenção/Escalar?) e das 3 chaves i18n órfãs nos 3 locales; e2e 2
      `does not show Confidence or Escalate fields` — rótulo `Response` visível e
      `Confidence`/`Escalate?` ausentes (`toHaveCount(0)`).
- [ ] **3. Ao enviar um novo teste, o card da resposta anterior desaparece imediatamente enquanto a
      nova requisição está pendente.** Atendido por `onMutate: () => setTestResult(null)`; e2e 3
      `clears the previous response while a new test is pending` — `Response` ausente durante a
      pendência e, ao final, só `Segunda resposta` visível (`Primeira resposta` ausente).
- [ ] **4. Os testes e2e de regressão passam (`web/admin/e2e/bots-test-modal.spec.ts`).** 4 testes:
      os 3 de regressão acima + 4º `blocks a second submission while a test is pending` (com request
      pendente, **Enter** não dispara segunda requisição: `requests === 1`; guard `isPending` de
      `handleTest`). Verificação local na seção Verificação (antes da F4) e confirmação no CI
      após a abertura do PR (antes do merge/aprovação).

## Adaptações e resoluções de conflito
Nenhuma — pick limpo (auto-merge só em i18n). Sem revert de #146/#160/#161.

> **Nota sobre o plano do fork (preservado, não editado)**: o `plano-bot-test-response.md` do fork
> (em `docs/superpowers/2026-12-21-182253-bot-test-response/`, cópia em `artifacts/pr-08/`) é
> registro **histórico** do TDD do fork: os "Expected FAIL" das Tasks 1/2/4 baselines do estado
> ANTES do pick — a mudança **já está no branch** (`fix/bot-test-response-upstream`, pick
> `0bf4c29e -m 1`: `content`, `onMutate`, guard `isPending`, 4 testes e2e com callbacks `!`), logo
> esses comandos hoje dão PASS. As referências de linha do plano do fork são do estado pré-mudança e
> **não batem com o branch** (ex.: `testMutation` está em 586-592, não 572-578; bloco do card em
> 1386-1411, não 1280-1305 — onde está a aba de regras de escalação; `<Input>`/`<Button>` em
> 1376-1384; locales pt-BR 1348-1350 / `escalationTypes.intent` 1359; en/es 1343-1345 / 1354).
> Para localizar código no branch, usar os **blocos antes/depois** (únicos) citados no plano, não as
> linhas. A execução do port é este plano (`plan-08-bot-test-response.md`).

## Evidência visual (print obrigatório — CONTRIBUTING.md:76)
- **Regra**: `CONTRIBUTING.md:76` — "Mudança visual no admin: inclua print ou gif." O PR 8 é
  mudança visual no admin (modal **Testar Bot**). A ausência do PR 8 na enumeração da spec do fluxo
  §7 (Entregáveis), item 5 (prints dos PRs 5, 10, 11, 12, 13, 14) **não dispensa** a regra; o print do PR 8 é obrigatório.
- **F3a (captura + commit)**: com o branch `fix/bot-test-response-upstream` buildado, abrir o detalhe
  de um bot → **Testar Bot** → enviar uma mensagem e capturar o modal corrigido (card **Resposta**
  com o texto da inferência; sem **Confiança**/**Escalar?**). Salvar em
  `docs/screenshots/bot-test-modal-response.png` e commitar na branch (pass de prints bottom-up da
  F3a). Ambiente de captura conforme spec do fluxo §2: login por `http://127.0.0.1:3000` (admin
  buildado com API em `127.0.0.1:8081`), credenciais demo `superadmin@demo.com`/`superadmin123`
  ou `admin@demo.com`/`admin123`.
- **F4 (referência no body)**: o `pr-08.md` referencia o print na seção de evidência visual com a
  **URL absoluta do fork** (PR cross-repo — link relativo não renderizaria até o merge; precedente
  plan-12/plan-13/plan-14):
  `https://raw.githubusercontent.com/LeonardoDiasRR/linktor/fix/bot-test-response-upstream/docs/screenshots/bot-test-modal-response.png`;
  conferir a renderização no PR aberto, antes da aprovação/merge (nenhum `[PRINT` restante no body).

## Verificação (específica)
> `npx tsc --noEmit` e `npm run build` verificam apenas tipos/compilação — **não** verificam o
> comportamento corrigido (resposta visível, campos removidos, limpeza no reenvio). Esse
> comportamento é verificado pelos E2E de `bots-test-modal.spec.ts`.

Checks por branch (spec do fluxo §4, item 2):
- `go vet ./...` — limpo (branch frontend-only; backend intocado).
- `go build ./...` — limpo.
- `go test ./...` (local, Windows) — sem falhas novas; as 3 falhas pré-existentes de ambiente
  (`TestDescarteSaiNoLog`, `TestInferMimeType` e `TestLocalClient_Upload_InvalidDirectory`;
  confirmadas na baseline `upstream/main`) são idênticas à baseline; com
  `-skip` desses três, a suíte local fica verde. `make test` (`Makefile`: `go test -v ./...`, sem
  `-race`) é só local e carrega as mesmas 3 falhas de ambiente — não é o comando do CI. O CI
  equivalente é o job `backend` (Linux, `.github/workflows/ci.yml`: `go test -race -count=1 ./...`,
  integral, sem `-skip`; testes NATS-dependentes (burst/JetStream de `cmd/server`) fazem `t.Skip` — o CI não provisiona NATS).
- `cd web/admin; npx tsc --noEmit` — limpo (inclui `web/admin/e2e/**/*.ts`).
- `cd web/admin; npm run build` — **pendente de execução local na branch antes da F4** (F3d): o
  build de produção exige env — usar `NEXT_PUBLIC_API_URL`/`NEXT_PUBLIC_WS_URL` (ex.:
  `web/admin/.env.example`; sem env, `next.config.ts:17-25` lança `NEXT_PUBLIC_API_URL must be set
  for production builds`). O job `admin` do CI roda só `npx tsc --noEmit` + `npx playwright test`;
  não roda build — exigir o build local na branch.

Comportamento (spec do fork, `docs/superpowers/2026-12-21-182253-bot-test-response/spec-bot-test-response.md` no branch):
- E2E **locais, antes da F4** (obrigatórios na branch; execução local pendente):
  - `cd web/admin; npx playwright test e2e/bots-test-modal.spec.ts --reporter=list` — 4 testes
    verdes: (1) resposta da inferência visível (`content`); (2) ausência de `Confidence`/`Escalate?`
    com `Response` visível; (3) limpeza do card anterior durante o reenvio pendente e só a nova
    resposta depois; (4) bloqueio de reenvio concorrente (`Enter` com request pendente não dispara
    segunda requisição, `requests === 1`). Evidência do fork: os 3 testes de regressão eram
    vermelhos antes da correção e verdes depois.
  - `cd web/admin; npx playwright test e2e/bots.spec.ts e2e/bots-custom.spec.ts --reporter=list` —
    verdes, sem regressão.
- i18n: `rg -n "shouldEscalate" web/admin/src` vazio; `rg -n '"confidence"|"shouldEscalate"'
  web/admin/src/i18n/locales` vazio; `rg -n "t\('(confidence|intent|shouldEscalate)'\)"
  "web/admin/src/app/(dashboard)/bots/[id]/page.tsx"` vazio; `intent` **preservado em
  `bots.detail.escalationTypes.intent`** (dentro de `bots.detail` — é a chave que o probe JSON exige
  via `d.escalationTypes.intent`; NÃO apagar) e as 3 ocorrências fora de `bots.detail`
  (`flows.intent`, `flows.createDialog.triggers.intent`, `reasons.intent` — ex.:
  `web/admin/src/app/(dashboard)/flows/page.tsx:151`).
- **Confirmação no CI (após a abertura do PR, antes do merge/aprovação — não é pré-condição da
  F4)**: o gatilho do CI é `pull_request` para `main` (`.github/workflows/ci.yml:7-8`), logo o CI
  roda depois de o PR ser aberto. O job `admin` roda `npx tsc --noEmit` e `npx playwright test`
  (suíte e2e inteira, incluindo `bots-test-modal.spec.ts`); o job `backend` roda `go vet ./...`,
  `go build ./...` e `go test -race -count=1 ./...` no Linux; o job `docs` roda o build da doc; o job `migrations` (`ci.yml:38-69`, `-tags=integration` em
   `./internal/infrastructure/database/...`) existe na cadeia e deve estar verde.
  Depois de aberto o PR, confirmar que o job `admin` passa com os 4 testes de
  `bots-test-modal.spec.ts` verdes (resposta visível, remoção dos campos e limpeza durante o
  reenvio) e que `backend`/`docs` passam.

## Dependências (alinhadas ao body `pr-08.md:13`)
- **Depende de #167** (PR 7 — detalhe sanitizado do erro do endpoint custom; branch
  `fix/custom-endpoint-error-detail-upstream`, posição 6) — **mergeado antes** (cadeia empilhada
  `1→2→3→4→6→7→8→9→10→11→12→13→14`, merge por squash em ordem, base `main`). A branch
  `fix/bot-test-response-upstream` (posição 7) é empilhada sobre a branch do PR 7; sem sobreposição
  de arquivos (o PR 7 é backend-only) — a dependência é da ordem da cadeia.
- **Dependência de saída**: o PR 9 (`feat/ai-multimodal-all-providers-upstream`, posição 8) é
  empilhado sobre este branch.

## Pendente
- **F3a**: commit deste plano em
  `docs/superpowers/2026-12-21-182253-bot-test-response/plano-port-bot-test-response.md` na branch
  (nome distinto — preservar o `plano-bot-test-response.md` e o `spec-bot-test-response.md`
  originais do fork); captura + commit do print do modal corrigido em
  `docs/screenshots/bot-test-modal-response.png`; rebase dos branches acima e force-push.
- **F3d (antes da F4)**: rodar localmente na branch os E2E (`bots-test-modal.spec.ts` — 4 testes;
  `bots.spec.ts` e `bots-custom.spec.ts` — sem regressão) e `npm run build` em `web/admin` (com env
  `NEXT_PUBLIC_API_URL`/`NEXT_PUBLIC_WS_URL` — `web/admin/.env.example`); o CI
  não é pré-condição da F4 (roda após a abertura do PR).
- **F4**: criação do PR com body `pr-08.md` (referência ao print e à issue #158); após a abertura,
  confirmar o CI verde (todos os jobs: `backend`, `admin`, `docs`, `migrations`) e os 4 E2E de `bots-test-modal.spec.ts`
  no job `admin`, antes do merge/aprovação.

## Nota de CI (pós-abertura)

Run de CI do head `fa6d57d3` (job `admin`): 1 falha transitória em
`changing the API style clears models and validates the chosen style` (retry 1 também falhou;
`created` vazio após o clique em Create Bot). O mesmo teste passa localmente 3/3
(`--repeat-each=3`, dev server :3100) e passou nos runs anteriores do PR; tratado como flake de
timing. Commit docs-only para disparar novo run do CI no head corrigido.

## PR
Body: `pr-bodies/pr-08.md` (checklist honesto — checks locais `[x]`; suíte integral no CI, `npm run build`
local, E2E local+CI e print pendentes `[ ]`; dependência #167) · Spec do fork:
`docs/superpowers/2026-12-21-182253-bot-test-response/spec-bot-test-response.md` (no branch; plano
original do fork `plano-bot-test-response.md` preservado; port em
`plano-port-bot-test-response.md`) · Spec do fluxo:
`C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md` (cópia acessível).
