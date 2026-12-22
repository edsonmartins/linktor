# Spec — Tooltips nos ícones da coluna AÇÕES das data-tables

Data: 2026-12-22
App: `web/admin` (painel administrativo)
Branch: `feat/table-actions-tooltips`
Depende de: PR #57 (ícones na coluna AÇÕES, já mergeado)

## Contexto

Inventário aprovado (nesta sessão): a coluna AÇÕES das 5 data-tables usa 10 botões só-ícone, e nenhum mostra tooltip com o nome da ação:

| Tabela | Arquivo | Ícones (linha aprox.) | Estado atual |
|---|---|---|---|
| Tenants | `src/app/(dashboard)/tenants/page.tsx` | `Pencil` ~238, `Ban` ~250, `RotateCcw` ~259 | só `aria-label` |
| Knowledge items | `src/app/(dashboard)/knowledge-base/components/knowledge-item-table.tsx` | `Pencil` ~133, `Trash2` ~138 | só `aria-label` |
| Canned responses | `src/app/(dashboard)/canned-responses/page.tsx` | `Pencil` ~133, `Trash2` ~136 | sem tooltip nem `aria-label` |
| Roles | `src/app/(dashboard)/roles/page.tsx` | `Pencil` ~129, `Trash2` ~136 | `title` nativo com texto errado ("save"/systemReadonly) no `Pencil`; nada no `Trash2` |
| Sandbox allowlist | `src/app/(dashboard)/sandbox-allowlist/page.tsx` | `Trash2` ~220 | só `aria-label` |

O app já tem o padrão de tooltip: `SimpleTooltip` em `src/components/ui/tooltip.tsx` (Radix), com `TooltipProvider delayDuration={300}` global em `src/components/providers.tsx`. Usos existentes: `chat-view.tsx:477-490`, `layout/header.tsx:61,76`, `layout/sidebar.tsx:73,87`, `flows/components/node-toolbar.tsx:76`, `coexistence-status-widget.tsx:147`.

## Regra

Todo ícone da coluna AÇÕES das data-tables:

1. Mostra tooltip com o nome da ação via `SimpleTooltip` (componente existente; sem criar abstração nova).
2. Carrega `aria-label` igual ao rótulo do tooltip (nome acessível preservado).
3. O rótulo usa chaves i18n **existentes** (sem chaves novas), exceto Knowledge Items, que mantém inglês fixo como o restante do arquivo.

## Mudanças por tabela

### 1. Tenants — `tenants/page.tsx`
- Envolver os 3 botões com `SimpleTooltip content={t('actions.edit' | 'actions.deactivate' | 'actions.reactivate')}`.
- `aria-label` existente preservado (é o mesmo rótulo).

### 2. Knowledge items — `knowledge-item-table.tsx`
- Envolver os 2 botões com `SimpleTooltip content="Edit"` / `content="Delete"` (inglês fixo, convenção do arquivo).
- `aria-label` existente preservado.

### 3. Canned responses — `canned-responses/page.tsx`
- Envolver os 2 botões com `SimpleTooltip`.
- Rótulos: `tCommon('edit')` / `tCommon('delete')` — o arquivo ainda não usa o namespace `common`, então adicionar `const tCommon = useTranslations('common')` no componente da lista (hoje `useTranslations('canned')`, ~linha 45).
- **Adicionar `aria-label`** com os mesmos rótulos (hoje ausentes).

### 4. Roles — `roles/page.tsx`
- Envolver os 2 botões com `SimpleTooltip`.
- Rótulos: `tCommon('edit')` / `tCommon('delete')` — adicionar `const tCommon = useTranslations('common')` no componente da lista (hoje `useTranslations('roles')`, ~linha 49), mesmo padrão de canned.
- **Remover o `title` nativo errado** do `Pencil` (hoje `t('save')`/`systemReadonly`) — substituído pelo tooltip.
- **Adicionar `aria-label`** nos dois botões (nome acessível passa a ser `Edit`/`Delete`).
- **Consequência no e2e (decisão do usuário, 2026-12-22)**: `e2e/roles.spec.ts` clicava o `Pencil` pelos nomes derivados do `title` antigo ("Save", linha ~217; "System roles cannot be edited", linhas ~251-254). Atualizar esses dois seletores para o nome acessível novo (`Edit`); a intenção dos testes é preservada — a mensagem de só-leitura ("System roles cannot be edited") continua assertada dentro do diálogo (~linha 257).

### 5. Sandbox allowlist — `sandbox-allowlist/page.tsx`
- Envolver o botão com `SimpleTooltip content={t('remove')}`.
- `aria-label` existente preservado.

## i18n

- Chaves existentes reutilizadas: `common.edit` / `common.delete` (confirmadas em `en.json`, `pt-BR.json` e `es.json`), `tenants.actions.edit/deactivate/reactivate` (confirmadas nos 3 locales), `remove` do namespace do sandbox-allowlist (já usado no `aria-label`).
- Nenhuma chave nova. Knowledge Items fica em inglês fixo (fora de escopo traduzir o arquivo).

## Fora de escopo

- Demais controles só-ícone fora da coluna AÇÕES (refresh, filter, eye, copy, menus "..." de cards, etc. — inventário completo feito nesta sessão; ficam para spec futura se desejado).
- Chevron de navegação de `campaigns/page.tsx`.
- Componente compartilhado (ex.: `IconAction`) — a abordagem escolhida foi inline, seguindo o padrão existente.
- `web/landing`, `web/passkey-extension`.

## Verificação

1. `npx tsc --noEmit` em `web/admin` sem erros.
2. `npm run build` em `web/admin` (com `NEXT_PUBLIC_API_URL`/`NEXT_PUBLIC_WS_URL` do ambiente) compila.
3. E2Es verdes: `e2e/tenants.spec.ts` e `e2e/knowledge-base.spec.ts` (nomes acessíveis inalterados) e `e2e/roles.spec.ts` com os dois seletores atualizados para `Edit` (único e2e tocado; demais intactos).
4. Inspeção visual com hover nas 5 tabelas (dev server ou deploy local): o tooltip mostra o nome da ação em cada ícone; em Roles o tooltip substitui o `title` antigo.
5. Sem testes unitários (admin não tem infra de unit tests; só Playwright e2e).

## Riscos

- `SimpleTooltip` depende do `TooltipProvider` global; já presente em `providers.tsx` — nenhum provider novo necessário.
- Hover não é verificável por e2e automatizado existente; a verificação 4 é manual/Playwright descartável.