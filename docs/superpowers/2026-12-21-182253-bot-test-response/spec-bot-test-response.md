# Spec — Teste de bot exibe a resposta da inferência e limpa o card no reenvio

**Issue:** #47 (`LeonardoDiasRR/linktor`)
**Data:** 2026-12-21
**Status:** rascunho para revisão do usuário

## Contexto

O modal **Testar Bot** (`web/admin/src/app/(dashboard)/bots/[id]/page.tsx`) envia a mensagem para
`POST /bots/:id/test` e exibe o resultado. Há um descompasso de contrato entre backend e frontend:

- **Backend:** `BotHandler.Test` (`internal/api/handlers/bot.go:735`) → `BotServiceImpl.TestBot`
  (`internal/application/service/bot.go:951`) retorna `BotResponse`
  (`internal/application/service/ai_provider.go:531`), serializado como `content` (texto da
  inferência), `confidence` (fixo em `0.8`), `should_escalate` (nunca preenchido pelo teste),
  `tokens_used` e `latency_ms`.
- **Frontend:** `BotTestResult` (`web/admin/src/types/index.ts:842`) declara `response`,
  `confidence`, `intent`, `entities`, `knowledge_used`, `should_escalate` e `escalation_reason`. O
  modal lê `testResult.response` — campo que o endpoint nunca envia (`undefined` → card "Resposta"
  vazio) — e renderiza os blocos **Confiança** (`0.8 × 100 = 80.0%`) e **Escalar?**
  (`should_escalate` ausente → "Não").

Além disso, `testMutation` (`bots/[id]/page.tsx:573-578`) só define `testResult` em `onSuccess`;
nada limpa o resultado anterior ao submeter um novo teste. O card da resposta anterior permanece
visível durante toda a requisição pendente — o usuário não sabe se o novo teste foi executado.

Testes e2e de regressão já confirmam o problema (vermelhos): `web/admin/e2e/bots-test-modal.spec.ts`
(commit `2b5e5d6`), cujos mocks usam o contrato real do endpoint (`content`).

## Objetivos

- **R1** — O modal exibe o texto da resposta da inferência: o campo `content` da resposta de
  `POST /bots/:id/test`.
- **R2** — O modal não exibe os campos **Confiança** nem **Escalar?** (nem o bloco de **Intenção**,
  que o endpoint de teste nunca preenche — código morto).
- **R3** — Ao submeter um novo teste, o card da resposta anterior desaparece imediatamente
  (durante a requisição pendente); após a resposta, apenas a nova resposta é exibida. O reenvio é
  bloqueado enquanto há teste pendente: `handleTest` não dispara a mutação com
  `testMutation.isPending`, fechando também a entrada por **Enter** no input — que, diferente do
  botão Enviar (desabilitado na pendência), não tem esse bloqueio — e evitando que uma requisição
  concorrente reverta o card com resposta obsoleta.
- **R4** — `BotTestResult` alinhado ao contrato real do endpoint; consumidor único é a página de
  detalhe do bot.
- **R5** — Regressão e2e: os testes de `bots-test-modal.spec.ts` (3 vermelhos hoje + o novo do
  reenvio concorrente) passam; as demais specs de bots (`bots.spec.ts`, `bots-custom.spec.ts`)
  seguem verdes; build limpo.

## Abordagem: alinhar o tipo ao contrato real (frontend-only)

Backend intocado. O tipo `BotTestResult` passa a refletir o que o endpoint realmente retorna e o
modal consome `content`. O card mantém o rótulo "Resposta" e exibe o texto da inferência. A limpeza
do card anterior acontece em `onMutate` da mutation — cobre clique no botão **e** Enter no input e
limpa antes mesmo do request (em caso de erro, nenhum resultado obsoleto fica na tela).

**Racional:** o descompasso é um tipo frontend que mente sobre o contrato; alinhá-lo elimina a
causa raiz em vez de mapear `content → response` na borda (o que esconderia o problema e manteria o
tipo errado). YAGNI: o tipo carrega apenas o campo consumido (`content`); os demais campos reais do
`BotResponse` (`tokens_used`, `latency_ms`, ...) não têm consumidor no admin.

## Pontos de alteração

| Arquivo | Linha(s) | Mudança |
|---|---|---|
| `web/admin/src/types/index.ts` | 842-850 | `BotTestResult` → `{ content: string }` (remove `response`, `confidence`, `intent`, `entities`, `knowledge_used`, `should_escalate`, `escalation_reason`) |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | 1285 | `{testResult.response}` → `{testResult.content}` |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | 1287-1302 | remover o bloco `flex gap-4` com os rótulos Confiança/Intenção/Escalar? |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | 573-578 | `testMutation` ganha `onMutate: () => setTestResult(null)` |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | 731-735 | `handleTest` vira no-op quando `testMutation.isPending` (bloqueia reenvio concorrente por Enter) |
| `web/admin/src/i18n/locales/pt-BR.json` | 1346-1348 | remover as chaves órfãs `bots.detail.confidence`, `bots.detail.intent`, `bots.detail.shouldEscalate` |
| `web/admin/src/i18n/locales/en.json` | 1341-1343 | remover as mesmas chaves órfãs |
| `web/admin/src/i18n/locales/es.json` | 1341-1343 | remover as mesmas chaves órfãs |
| `web/docs/docs/painel/bots.md` | 133 | descrever o resultado do teste apenas como **Resposta** (remover a menção a Confiança/Intenção/Escalar?) |

**Verificação das chaves i18n:** grep de confirmação de que os únicos consumidores de `t('confidence')`,
`t('intent')` e `t('shouldEscalate')` no namespace `bots.detail` eram os blocos removidos. As outras
ocorrências de `intent` (`flows/page.tsx:151`, chaves aninhadas em `escalationTypes` e demais
seções) pertencem a outros namespaces e **permanecem**.

**Mantidos:** rótulo `bots.detail.response` (o card continua rotulado "Resposta"), `testBotTitle`,
`typeMessage`. `BotTestInput` (request) intocado. `web/docs/docs/api/bots-e-ia.md` intocado — ele
documenta o contrato real da API (`content`, `confidence`, `should_escalate`), que não muda.

## Semântica e compatibilidade

- **Card durante pendência:** com `onMutate` limpando `testResult`, o card some ao submeter e só
  reaparece com a nova resposta em `onSuccess`. Em erro da requisição, o card permanece limpo (não
  há resultado obsoleto); o erro segue o tratamento existente de mutations (não introduzir
  tratamento novo).
- **Reenvio concorrente:** o botão Enviar já fica desabilitado na pendência; a outra entrada é o
  Enter no input (`onKeyDown` chama `handleTest`). O guard em `handleTest` (`isPending` → no-op)
  impede uma segunda mutação simultânea, de modo que o `onSuccess` de uma requisição antiga não
  reverta o card com resposta obsoleta.
- **Intenção:** `BotResponse.Intent` é `*entity.Intent` (objeto) com `omitempty`; `TestBot` nunca o
  preenche → o bloco de Intenção é código morto e sai junto (o tipo já não tem o campo).
- **Contrato do request:** `BotTestInput.conversation_context` opcional continua existindo mas nunca
  é enviado (`handleTest` envia apenas `{ message }`); fora do escopo desta issue.

## Riscos

- **Tipo mínimo:** `BotTestResult { content: string }` não espelha todo o `BotResponse`; se o admin
  passar a consumir outros campos no futuro, o tipo será ampliado. Aceitável (YAGNI; consumidor
  único).
- **Remoção de chaves i18n:** risco mitigado pelo grep (consumidores únicos removidos); o build
  valida o uso das chaves restantes.
- **E2E:** os mocks já usam o contrato real (`content`); nenhum ajuste esperado nos testes
  existentes. Se a implementação mexer nos seletores, revalidar os testes do modal.

## Testes

**Regressão e2e:** `web/admin/e2e/bots-test-modal.spec.ts` — os 3 testes atuais (vermelhos hoje,
commit `2b5e5d6`) passam a verde, mais um novo teste cobrindo o reenvio concorrente (R3):

1. `shows the inference response content returned by the test endpoint` — o texto de `content`
   aparece no modal.
2. `does not show Confidence or Escalate fields` — rótulo "Response" visível; "Confidence"/
   "Escalate?" ausentes.
3. `clears the previous response while a new test is pending` — card anterior ausente durante a
   pendência; nova resposta visível depois.
4. `blocks a second submission while a test is pending` (novo) — com uma requisição pendente,
   Enter no input não dispara nova requisição (contagem de requests permanece 1) e o card fica limpo.

**Comandos de verificação:**

- `cd web/admin && npx playwright test e2e/bots-test-modal.spec.ts --reporter=list` — verde (4 testes).
- `cd web/admin && npx playwright test e2e/bots.spec.ts e2e/bots-custom.spec.ts --reporter=list` — verdes, sem regressão.
- `cd web/admin && npm run build` — limpo.
- Chaves i18n removidas: `grep -rn "shouldEscalate" web/admin/src` vazio; em
  `web/admin/src/app/(dashboard)/bots/[id]/page.tsx`, sem `t('confidence')` nem `t('intent')`
  residuais. O token `intent` permanece apenas em outros namespaces (`flows/`, `escalationTypes`),
  que não devem ser tocados.

**Não há** teste Go a alterar: o backend não muda.

## Fora de escopo

- Backend Go (`TestBot`, `BotResponse`, handler, Swagger) — intocado.
- MCP `test_bot` (`mcp/linktor-mcp-server/src/api/types.ts:302` espera `response`) e o spec do
  playground (`documentos/LINKTOR-PLAYGROUND-SPEC.md`): mesmo descompasso de contrato, follow-up em
  issue própria.
- Tratamento de erro da `testMutation` (não existe hoje; não introduzir).
- `BotTestInput.conversation_context` (campo de request não enviado).
