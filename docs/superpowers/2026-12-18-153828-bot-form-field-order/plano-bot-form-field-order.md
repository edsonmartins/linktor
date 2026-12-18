# Ordem dos campos do formulário de bot (criar + configuração) — Plano de Implementação

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Reordenar os campos do modal de criar bot e da página de configuração do bot para Nome → Tipo → Provedor → Token+[Validar] → Modelo, cada um em uma linha de largura total, sem borda no bloco do token — sem qualquer mudança de lógica (handlers, validação, gating, i18n intactos).

**Architecture:** Reordenação cirúrgica de JSX em duas páginas client do admin (Next.js + TypeScript + Tailwind). O grid de duas colunas provedor+modelo é dissolvido (cada campo vira filho direto de largura total); o wrapper com borda do bloco do token perde `rounded-lg border p-4`; o campo de URL de Custom sobe para a linha imediatamente acima do token (protótipo aprovado). `ProviderTokenField` e `ModelCombobox` são consumidos inalterados (apenas composição/ordem muda); o status do token salvo continua sob o campo de token porque `ProviderTokenField` já renderiza `statusText` internamente (`provider-token-field.tsx:96`).

**Tech Stack:** Next.js + TypeScript + Tailwind + Radix UI (admin); verificação: `tsc --noEmit` + checklist manual (o admin não tem runner de testes de componente).

**Spec:** `docs/superpowers/2026-12-18-153828-bot-form-field-order/spec-bot-form-field-order.md` (protótipo aprovado: `proto-bot-form.html` na mesma pasta)

## Global Constraints

- Ordem nas DUAS telas, campo a campo, cada um em uma linha (largura total, sem grid de duas colunas para provedor+modelo): 1 Nome do bot, 2 Tipo do bot, 3 Provedor de IA, 4 Token do provedor + [Validar], 5 Modelo.
- O bloco do token **não tem borda** — o campo (label + input password + [Validar] à direita) tem o mesmo visual das demais linhas.
- Com provedor **Custom**, o campo de URL fica na linha imediatamente acima do token.
- Na tela de edição, o status do token salvo ("Token próprio salvo" + "Remover token do bot" + "Usar credencial global") permanece sob o campo de token.
- O combobox de modelos permanece autocomplete pesquisável (comportamento do PR #12 preservado); ocupa linha própria.
- Sem numeração/annotações visuais no produto final.
- **Comportamento NÃO muda** (spec, seção "Comportamento NÃO muda"): validação de token ([Validar]), precedência de credencial, gating de salvar/testar, tokenless em Custom, limpeza ao trocar provedor, modelo salvo selecionável na edição.
- Nenhuma chave i18n nova; nenhum locale, tipo ou backend alterado.
- Fora de escopo: ordem de outros campos (ex.: temperatura/maxTokens/conversa/escalation), refatorar `ProviderTokenField`/`ModelCombobox`, temas/cores.
- **Mudanças cirúrgicas (S3):** apenas reordenar JSX e ajustar classes de layout (`grid`/`space-y`/`border`); ZERO mudança de lógica — handlers, `useEffect`, mutações, props dos componentes e textos i18n permanecem byte-idênticos, somente movidos.
- Admin **sem runner de testes de componente**: verificação = `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` em `web/admin` + checklist manual (Task 3). **Pré-requisito**: `web/admin/node_modules` não existe em checkout novo (confirmado neste worktree); antes do primeiro type-check rodar `npm ci --prefix web/admin --no-audit --no-fund` (raiz do repo).
- Convenções do repo: mudanças cirúrgicas (S3); commits conventional-commit em pt-BR (histórico: `fix(admin): ...`). **Antes de cada commit**, na raiz do repo: `code-review-graph update` (se a saída informar índice de outra branch: `code-review-graph build`) — AGENTS.md.
- Âncoras de linha citadas no plano valem para a base `2e4125f` (spec sobre `32f10ae` = main com PR #12); ao editar, usar as âncoras de elemento/className como fonte primária.

## Divergências da spec (verificadas no código)

1. **A página de edição não tem campos Nome/Tipo.** A spec (Contexto, itens 1–2) descreve ambas as telas com "Nome do Bot" e "Tipo do Bot", mas `bots/[id]/page.tsx` não possui input de nome nem select de tipo (o nome aparece apenas no `Header`/card de status; a aba General edita somente configurações de modelo). **Resolução:** na edição, a ordem da spec se aplica apenas aos campos existentes — Provedor → Token → Modelo. Não criar campos Nome/Tipo (seria feature nova; a spec os trata como existentes, não como pedido de criação).
2. **O campo de URL de Custom está hoje ABAIXO do token, não acima.** A spec diz que a URL "permanece na linha imediatamente acima do token (comportamento existente do PR #12 preservado)" e o critério de aceite diz "inalterado", mas no código atual o campo de URL está dentro do bloco com borda, **depois** do `ProviderTokenField`, nas duas páginas (`bots/page.tsx:497-512`; `bots/[id]/page.tsx:812-824`). O protótipo aprovado e os critérios de aceite (linhas 27 e 48 da spec) mostram a URL **acima** do token. **Resolução:** seguir o protótipo/critérios de aceite — mover a URL para a linha imediatamente acima do token; "preservado" é interpretado como preservar o comportamento/gating da URL (só em Custom, `required`, mesmo handler), não a posição vertical.
3. **O switch tokenless (edição, Custom) não é mencionado na spec.** Hoje ele fica após o campo de URL dentro do bloco com borda (`bots/[id]/page.tsx:825-836`). **Resolução:** mantê-lo **depois** do `ProviderTokenField` (posição relativa ao campo de token inalterada), com as classes atuais intactas — a borda própria do switch não é o "bloco do token" da spec e movê-lo entre URL e token violaria "URL imediatamente acima do token".

## Review Focus

Modos de falha que a spec implica e onde cada um fica pinado (admin sem runner de componentes: os pinos são as âncoras das tasks + itens do checklist manual da Task 3):

1. **Trocar provedor nos blocos movidos perde a limpeza** (token/modelos/seleção): os handlers `onValueChange` do select de provedor chamam `clearDiscovery()`/`setToken('')` (criar: `bots/page.tsx:450-454`; edição: `bots/[id]/page.tsx:743-753`) — mover o bloco não pode descartá-los. → Tasks 1–2 movem os blocos byte-idênticos; checklist Task 3 itens 2–3.
2. **Quebrar o fragmento Custom duplica/perde a URL ou o tokenless** (edição): o condicional `{activeProvider === 'custom' && (<>...</>)}` (`bots/[id]/page.tsx:810-838`) é dividido em dois condicionais; o type-check não detecta duplicação. → Task 2 Step 3 (divisão exata); checklist Task 3 itens 2–3 (Custom nas duas telas).
3. **O campo de token perde os props que prendem status/limpeza/tokenless** (`statusText`, `onClearSavedToken`, `disabled={customTokenless}`, `validateDisabled={false}` — `bots/[id]/page.tsx:799-807`): o status salvo deve continuar sob o campo de token. → Task 2 Step 3 (props intocados); checklist Task 3 item 3.
4. **Gating de salvar/testar regride** (modelo vazio; required sem credencial): `canSubmit` (`bots/page.tsx:382-386`) e `canSaveModel` (`bots/[id]/page.tsx:327`) são intocados — risco é indireto (ex.: perder `required` do input de URL). → checklist Task 3 item 4.
5. **Layout colateral**: modal/combobox redimensionados ou campo de token com visual diferente das demais linhas. → checklist Task 3 item 1.

## File Structure

| Arquivo | Responsabilidade | Tasks |
|---|---|---|
| `web/admin/src/app/(dashboard)/bots/page.tsx` | Modal de criar bot: reordenar JSX + remover borda do bloco do token + URL acima do token | 1 |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | Página de configuração: idem + dividir o condicional Custom (URL sobe, tokenless fica depois do token) | 2 |
| — (nenhum arquivo) | Verificação final: type-check + revisão do diff + checklist manual + estado da branch | 3 |

Nenhum arquivo novo. `provider-token-field.tsx`, `model-combobox.tsx`, locales, `types/index.ts` e todo o backend ficam intocados.

## Nova ordem campo a campo (âncoras na base `2e4125f`)

**Modal de criar** (`web/admin/src/app/(dashboard)/bots/page.tsx`, dentro de `<div className="grid gap-4 py-4">` linha 405):

| # | Campo | Âncora atual | Mudança |
|---|---|---|---|
| 1 | Nome | linhas 406–415 (`grid gap-2`, `Label htmlFor="name"`) | nenhuma (posição 1) |
| 2 | Tipo | linhas 417–443 (`grid gap-2`, Select + descrição) | nenhuma (posição 2) |
| 3 | Provedor de IA | linhas 446–467, dentro do grid 2 colunas `grid grid-cols-2 gap-4` (445–481) | sair do grid: filho direto, largura total |
| 4 | (Custom) URL do endpoint | linhas 497–512, dentro do bloco do token | mover para dentro do bloco do token, **antes** de `ProviderTokenField` |
| 5 | Token + [Validar] | linhas 484–496; wrapper 483 `<div className="grid gap-4 rounded-lg border p-4">` | wrapper perde `rounded-lg border p-4` → `grid gap-4` |
| 6 | Modelo | linhas 469–480, dentro do grid 2 colunas | sair do grid: filho direto, largura total, **depois** do bloco do token |

**Página de configuração** (`web/admin/src/app/(dashboard)/bots/[id]/page.tsx`, dentro de `<CardContent className="space-y-6">` linha 737; a página não tem Nome/Tipo — divergência 1):

| # | Campo | Âncora atual | Mudança |
|---|---|---|---|
| 1 | Provedor de IA | linhas 739–766, dentro do grid 2 colunas `grid grid-cols-2 gap-4` (738–782) | sair do grid: filho direto, largura total |
| 2 | (Custom) URL do endpoint | linhas 812–824 (`space-y-2`), dentro do fragmento 810–838 | mover para **antes** de `ProviderTokenField` (linha 785), como condicional próprio |
| 3 | Token + [Validar] + status salvo | linhas 785–809; wrapper 784 `<div className="space-y-4 rounded-lg border p-4">` | wrapper perde `rounded-lg border p-4` → `space-y-4`; `statusText`/`onClearSavedToken` seguem sob o campo (renderizados por `ProviderTokenField` — `provider-token-field.tsx:96`) |
| 4 | (Custom) Tokenless | linhas 825–836 (card próprio `flex items-center justify-between rounded-lg border p-3`) | continua **depois** do token (divergência 3); classes intactas |
| 5 | Modelo | linhas 767–781, dentro do grid 2 colunas | sair do grid: filho direto, largura total, **depois** do bloco do token |
| 6 | Temperatura / maxTokens / confiança | linhas 841–856 / 858–884 | nenhuma (fora de escopo) |

---

### Task 1: Modal de criar bot — cada campo em uma linha

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx:405-514` (form do `CreateBotDialog`)

**Depends on:** [] (independente da Task 2 — arquivos diferentes)

**Interfaces:**
- Consumes: `ProviderTokenField` (`web/admin/src/components/provider-token-field.tsx`), `ModelCombobox` (`web/admin/src/components/model-combobox.tsx`), chaves i18n existentes (`bots.*`, `settings.aiProviders.*`) — tudo intocado.
- Produces: JSX reordenado (nenhum símbolo novo; a Task 3 verifica o resultado).

- [ ] **Step 0: Pré-requisito do type-check** (raiz do repo)

Run: `npm ci --prefix web/admin --no-audit --no-fund`
Expected: exit 0; `web/admin/node_modules/typescript/bin/tsc` existe; `git status --short -- web/admin/package-lock.json` vazio (lockfile intacto).

- [ ] **Step 1: Dissolver o grid de duas colunas provedor+modelo** (linhas 445–481)

Remover o wrapper `<div className="grid grid-cols-2 gap-4">` (linha 445) e seu `</div>` de fechamento (linha 481). O bloco do Provedor (446–467) permanece filho direto de `<div className="grid gap-4 py-4">` (405), na mesma posição (após o campo Tipo). O bloco do Modelo (469–480) muda de posição: passa a filho direto **depois** do bloco do token (ver Steps 2–3). Conteúdo dos blocos byte-idêntico — Select de provedor com `onValueChange` (450–454, `clearDiscovery()` + `setToken('')`), `ModelCombobox` com todas as props (471–479), labels e `t(...)` intactos. Ajustar indentação para o nível dos irmãos.

- [ ] **Step 2: Tirar a borda do bloco do token** (linha 483)

Trocar `className="grid gap-4 rounded-lg border p-4"` por `className="grid gap-4"`. O wrapper continua existindo (agrupa URL + token); só perdem borda/padding, para que o campo tenha o mesmo visual das demais linhas.

- [ ] **Step 3: URL de Custom acima do token** (linhas 497–512)

Mover o condicional `{formData.provider === 'custom' && (...)}` (497–512, Label + Input `type="url"` com `required` e handlers) para dentro do wrapper do token, **antes** de `<ProviderTokenField` (484). Nada mais muda no condicional. Ordem final no wrapper: URL (só Custom) → `ProviderTokenField`. Ordem final do form: Nome → Tipo → Provedor → [URL] → Token+Validar → Modelo, cada um em uma linha.

- [ ] **Step 4: Type-check**

Run (em `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0.

- [ ] **Step 5: Commit**

```bash
code-review-graph update   # na raiz; `code-review-graph build` se o índice for de outra branch
git add "web/admin/src/app/(dashboard)/bots/page.tsx"
git commit -m "fix(admin): ordem dos campos no modal de criar bot, cada campo em uma linha"
```

---

### Task 2: Página de configuração do bot — cada campo em uma linha

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx:737-884` (aba General, `CardContent`)

**Depends on:** [] (independente da Task 1 — arquivos diferentes; pode executar em paralelo)

**Interfaces:**
- Consumes: `ProviderTokenField` (props `statusText`, `onClearSavedToken`, `disabled`, `validateDisabled` — intocados), `ModelCombobox`, chaves i18n existentes — tudo intocado.
- Produces: JSX reordenado (nenhum símbolo novo; a Task 3 verifica o resultado).

- [ ] **Step 1: Dissolver o grid de duas colunas provedor+modelo** (linhas 738–782)

Remover o wrapper `<div className="grid grid-cols-2 gap-4">` (linha 738) e seu `</div>` de fechamento (linha 782). O bloco do Provedor (739–766) permanece filho direto de `<CardContent className="space-y-6">` (737), na mesma posição (após o `CardHeader` 733–736). O bloco do Modelo (767–781) muda de posição: passa a filho direto **depois** do bloco do token (Steps 2–3). Conteúdo byte-idêntico — Select de provedor com `onValueChange` (743–753, `setToken('')`/`setClearProviderToken(false)`/`clearDiscovery()`/`setHasChanges(true)`), `ModelCombobox` com `modelOptions`/`activeModel` e handlers (769–780) intactos. Ajustar indentação. Nota: a página não tem campos Nome/Tipo (divergência 1) — a ordem da spec se aplica só aos campos existentes.

- [ ] **Step 2: Tirar a borda do bloco do token** (linha 784)

Trocar `className="space-y-4 rounded-lg border p-4"` por `className="space-y-4"`.

- [ ] **Step 3: URL de Custom acima do token; tokenless continua depois do token** (linhas 810–838)

Dividir o condicional `{activeProvider === 'custom' && (<>...</>)}` (810–838) em dois condicionais próprios:
1. Mover o `<div className="space-y-2">` da URL (812–824, Label + Input `type="url"` com handlers) para **antes** de `<ProviderTokenField` (785), dentro do wrapper, como `{activeProvider === 'custom' && (...)}`.
2. Manter o `<div className="flex items-center justify-between rounded-lg border p-3">` do tokenless (825–836, Label + `Switch`) **depois** do `ProviderTokenField`, também como `{activeProvider === 'custom' && (...)}`. Classes do tokenless intactas (a borda própria dele não é o "bloco do token" da spec — divergência 3).

Todos os props do `ProviderTokenField` (785–809) — incluindo `disabled={customTokenless}`, `validateDisabled={false}`, `statusText={tokenStatusText}`, `onClearSavedToken` — permanecem byte-idênticos. Ordem final do bloco: [URL] → Token+Validar+status → [tokenless]; ordem final da aba: Provedor → [URL] → Token → [tokenless] → Modelo → Temperatura → maxTokens/confiança (841–884, intocados).

- [ ] **Step 4: Type-check**

Run (em `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0.

- [ ] **Step 5: Commit**

```bash
code-review-graph update
git add "web/admin/src/app/(dashboard)/bots/[id]/page.tsx"
git commit -m "fix(admin): ordem dos campos na pagina de configuracao do bot, cada campo em uma linha"
```

---

### Task 3: Verificação final

**Files:** nenhum (gate de verificação; correções, se necessárias, entram em commits `fix(admin): ...` na própria task que as originou).

**Depends on:** [1, 2]

- [ ] **Step 1: Type-check do admin**

Run (em `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0.

- [ ] **Step 2: Revisão cirúrgica do diff**

Run (raiz): `git diff 32f10ae..HEAD -- "web/admin/src/app/(dashboard)/bots/page.tsx" "web/admin/src/app/(dashboard)/bots/[id]/page.tsx"`
Expected: apenas reordenação de JSX e troca de classes de layout (`grid grid-cols-2 gap-4` removido; `rounded-lg border p-4` removido dos wrappers do token; quebra do fragmento Custom em dois condicionais). **Proibido no diff:** mudança em handlers (`handleValidate`, `handleSave`, `clearDiscovery`, mutações), props dos componentes, textos i18n, imports, tipos ou locales.
Run: `git status --short` → somente os dois arquivos acima alterados ao longo da branch (nada de locales/types).

- [ ] **Step 3: Checklist manual (admin)** — a spec não tem runner de componentes no admin; executar com admin+backend no ar e registrar o resultado:

  1. **Criar bot**: ordem Nome → Tipo → Provedor → Token+[Validar] → Modelo, cada um em uma linha de largura total; sem grid de duas colunas; bloco do token sem borda (mesmo visual das demais linhas).
  2. **Custom (criar)**: campo de URL aparece na linha imediatamente acima do token e continua `required`; [Validar] lista modelos (toast de aceite/rejeição); trocar de provedor limpa token/modelos/seleção.
  3. **Editar bot**: mesma ordem (Provedor → Token → Modelo); status "Token próprio salvo" + botão "Remover token do bot" sob o campo de token; token em branco (nunca prefilled); modelo salvo selecionável mesmo se a listagem falhar; Custom com tokenless sob o token (switch desabilita o input de token e mantém [Validar] clicável).
  4. **Gating**: salvar/testar bloqueados com modelo vazio; bloqueados quando provedor `required` sem credencial efetiva; salvar persiste (token digitado vira `provider_api_key`, redigido na resposta).
  5. **Sem efeitos colaterais**: nenhum token em resposta/erro visível no devtools; nenhuma chave i18n nova (locales intactos).

- [ ] **Step 4: Estado da branch**

Run (raiz): `git status --short` → sem arquivos não intencionais; `git log --oneline 2e4125f..HEAD` → um commit por task das Tasks 1–2 (a Task 3 não commita se nada mudou; `2e4125f` é o commit da spec, já no HEAD antes das Tasks).

---

## Mapa de cobertura da spec

| Seção da spec | Tasks |
|---|---|
| Requisito — ordem Nome → Tipo → Provedor → Token+Validar → Modelo, cada um em uma linha | 1 (modal), 2 (edição — sem Nome/Tipo, divergência 1) |
| Detalhe — bloco do token sem borda | 1 (Step 2), 2 (Step 2) |
| Detalhe — Custom: URL na linha acima do token | 1 (Step 3), 2 (Step 3) — divergência 2 registrada e resolvida |
| Detalhe — status do token salvo sob o campo de token (edição) | 2 (props intactos; renderizado por `ProviderTokenField`) |
| Detalhe — combobox pesquisável em linha própria | 1 (Step 1), 2 (Step 1) |
| Detalhe — sem numeração/annotações no produto | implícito (nenhum elemento numérico é criado) |
| Comportamento NÃO muda (validação, precedência, gating, tokenless, limpeza ao trocar provedor, modelo salvo) | Tasks 1–2 (S3: zero mudança de lógica) + Task 3 (diff + checklist) |
| Fora de escopo (outros campos, refatorar componentes, temas) | nada implementado além do pedido (YAGNI) |
| Critério de aceite — type-check verde | Tasks 1 (Step 4), 2 (Step 4), 3 (Steps 1–2) |
| Critério de aceite — comportamento funcional idêntico (verificação manual) | Task 3 (Step 3) |