# Spec — Ícones na coluna AÇÕES das data-tables

Data: 2026-12-22
App: `web/admin` (painel administrativo)
Branch: `feat/table-actions-icons`

## Contexto

As data-tables do painel têm colunas AÇÕES inconsistentes:

| Tabela | Arquivo | Situação atual |
|---|---|---|
| Tenants | `src/app/(dashboard)/tenants/page.tsx` | Botões de TEXTO "Editar / Inativar / Reativar" |
| Itens de base de conhecimento | `src/app/(dashboard)/knowledge-base/components/knowledge-item-table.tsx` | Menu "..." com só 2 ações |
| Sandbox allowlist | `src/app/(dashboard)/sandbox-allowlist/page.tsx` | Já usa ícone (`Trash2`) |
| Canned responses | `src/app/(dashboard)/canned-responses/page.tsx` | Já usa ícones (`Pencil`, `Trash2`) |
| Roles | `src/app/(dashboard)/roles/page.tsx` | Já usa ícones (`Pencil`, `Trash2`) |
| Campaigns | `src/app/(dashboard)/campaigns/page.tsx` | Chevron de navegação (não é ação) |
| Audit logs, campanhas [id], channel logs, analytics | — | Sem coluna de ações |

## Regra (vale para todas as data-tables)

1. Ações na coluna AÇÕES são **apenas ícones**: `Button variant="ghost" size="icon"` com ícone lucide. Botões de texto são proibidos.
2. **Máximo 3 ícones** diretos, com as ações mais comuns primeiro (editar, excluir/inativar).
3. **Mais de 3 ações**: os 3 primeiros como ícones diretos; as demais em menu "..." (`MoreVertical` + `DropdownMenu`). Nenhuma tabela atual tem mais de 3 ações, então o menu **não é implementado neste change**; a regra fica documentada para tabelas futuras (padrão de referência no app: `bots/page.tsx`, `users/page.tsx`, `contacts/page.tsx`).
4. Todo ícone carrega `aria-label` igual ao rótulo da ação (nome acessível preservado).
5. Mapeamento de ícones (consistente com o app existente):

| Ação | Ícone | Estilo |
|---|---|---|
| Editar | `Pencil` | padrão |
| Excluir / remover | `Trash2` | `text-destructive` |
| Inativar | `Ban` | padrão |
| Reativar | `RotateCcw` | padrão |
| Overflow "..." | `MoreVertical` | padrão |

`Ban`/`RotateCcw` já são usados para as mesmas operações em `campaigns/[id]/page.tsx`.

## Mudanças

### 1. Tenants — `web/admin/src/app/(dashboard)/tenants/page.tsx`

Na célula AÇÕES da linha do tenant (hoje dois `Button size="sm"` com texto):

- Editar → `Button variant="ghost" size="icon"` com `Pencil`; `aria-label={t('actions.edit')}`.
- Tenant ativo → ícone `Ban` com `aria-label={t('actions.deactivate')}`.
- Tenant inativo → ícone `RotateCcw` com `aria-label={t('actions.reactivate')}`.
- Manter o wrapper `div className="flex justify-end gap-1"` e o `TableCell className="text-right"`.
- Nenhuma chave i18n nova: `tenants.actions.edit/deactivate/reactivate` já existem em pt-BR, en e es.
- **Restrição de e2e**: `e2e/tenants.spec.ts` clica `getByRole('button', { name: 'Edit' | 'Deactivate' | 'Reactivate' })`. Os `aria-label` existentes preservam esses nomes acessíveis; o e2e não deve ser alterado.

### 2. Knowledge items — `web/admin/src/app/(dashboard)/knowledge-base/components/knowledge-item-table.tsx`

A tabela tem só 2 ações (editar, excluir) → regra 2: ícones diretos, sem menu.

- Remover o `DropdownMenu` (trigger `MoreVertical` + itens Edit/Delete).
- Renderizar dois `Button variant="ghost" size="icon"`:
  - `Pencil` com `aria-label="Edit"`.
  - `Trash2` com `className="text-destructive"` e `aria-label="Delete"`.
- Remover imports que ficam sem uso (`DropdownMenu*`, `MoreVertical`); `Pencil`/`Trash2` permanecem.
- Rótulos em inglês fixo, como o restante do arquivo (convenção existente do arquivo).

## Fora de escopo

- Sandbox allowlist, canned responses, roles: já seguem a regra, ficam intactos.
- Chevron de campaigns: é navegação, não ação.
- Tabelas sem coluna de ações: inalteradas.
- `web/landing` e `web/passkey-extension`: sem data-tables.
- Componente compartilhado de overflow "..." e testes novos: não há chamador hoje (regra 3 documentada; YAGNI).

## Verificação

1. `npm run build` em `web/admin` (typecheck do Next) passa.
2. E2Es existentes continuam verdes: `e2e/tenants.spec.ts` (nomes acessíveis preservados) e `e2e/knowledge-base.spec.ts` (não toca no menu de linha).
3. Inspeção visual das duas tabelas (ícones alinhados à direita, sem texto).
4. Sem testes unitários: o admin não tem infraestrutura de unit tests (só Playwright e2e); nada a adicionar aqui.

## Riscos

- Ícone sem texto perde clareza imediata → mitigado por `aria-label` + ícones padrão já usados no app; tabelas de ícones existentes (canned, roles, sandbox) não usam tooltip e a regra 4 mantém-se consistente com elas.