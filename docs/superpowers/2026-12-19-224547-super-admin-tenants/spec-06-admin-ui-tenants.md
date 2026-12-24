# Spec 06 — UI admin: tenants, owner e gating de `super_admin`

**Issue-mãe:** #13 — feat(admin): perfil de super administrador e gestão de tenants.
**Onda:** 3 (pode iniciar contra os contratos das specs 02 e 05 antes do merge dos backends; depende da spec 01 para o papel `super_admin`).
**Branch sugerido:** `feat/issue-13-admin-ui-tenants`.

## Contexto

- `web/admin` é Next.js (App Router) em `src/app/(dashboard)/`; menu em `src/components/layout/nav-config.ts` e `sidebar.tsx`; RBAC de UI em `src/lib/rbac.ts`; API em `src/lib/api.ts`; tipos em `src/types/index.ts`; i18n em `src/i18n/locales/{pt-BR,en,es}.json`; e2e em `web/admin/e2e/`.
- `rbac.ts` hoje: `Role = 'owner' | 'admin' | 'supervisor' | 'agent' | string`; `isAdmin` = owner/admin; `ADMIN_ONLY_ROUTES = ['/users','/roles','/audit-logs','/observability','/sandbox-allowlist']`; `canAccessRoute` libera o resto para qualquer papel.
- A página `/observability` existe em `(dashboard)/observability/page.tsx` e hoje é acessível a admin/owner.
- Padrão de telas: páginas de usuários/roles com listagem paginada, formulários modais/drawers, `toast` de erro/sucesso; seguir componentes e estilo existentes (shadcn/ui do projeto), sem criar design novo.

## Objetivo

Dar ao `super_admin` telas para listar, criar, editar, inativar/reativar tenants e gerenciar o owner de cada tenant; esconder/negar essas telas a usuários de tenant e restringir a UI de acordo com o novo gating do backend (`/observability` e `/tenants` só `super_admin`).

## Requisitos

### R1 — RBAC e navegação

- `Role` inclui `'super_admin'`; helpers `isSuperAdmin(role)` e regras de acesso:
  - `/tenants` (e subrotas) e `/observability` (e subrotas) exigem `super_admin`.
  - Usuário de tenant (`owner`, `admin`, `supervisor`, `agent`) em `/tenants` ou `/observability` → tela de acesso negado existente (não renderizar conteúdo nem disparar chamadas).
  - `super_admin` não acessa rotas de tenant: no layout do dashboard, se `role === 'super_admin'` e a rota atual não for de plataforma (`/tenants`, `/observability`), redirecionar para `/tenants` (ou tela de acesso negado); não exibir menus de tenant (`conversations`, `channels`, `bots`, etc.) para ele.
- Sidebar/`nav-config`: item "Tenants" visível somente para `super_admin`; item "Observability" passa a ser visível somente para `super_admin` (remover de admin/owner). Itens de tenant continuam visíveis apenas para papéis de tenant (comportamento atual de admin/owner/etc. preservado).
- Header/avatar: exibir nome/e-mail do super_admin logado (reaproveitar `stores/auth-store.ts` e `components/layout/header.tsx`; `/me` funciona para super_admin). Após o login, o `super_admin` deve cair em `/tenants` (redirecionamento do layout ou do login).

### R2 — Lista de tenants (`/tenants`)

- Tabela com colunas: nome, slug, plano (`free`), status (badge `active`/`suspended`/`cancelled`), criado em, ações.
- Paginação via `GET /admin/tenants?page&page_size` usando `meta` (`page`, `page_size`, `total_pages`, `total_items`, `has_next`, `has_previous`) no mesmo padrão das outras listagens.
- Filtro de status: todos / ativo / inativo / cancelado (valores `""`, `active`, `suspended`, `cancelled`); opção "inativo" mapeia `suspended`.
- Busca por nome ou slug (`q`), com submit/debounce, preservando filtro e resetando página para 1.
- Botão "Novo tenant" abre formulário de criação.
- Ações por linha: "Editar", "Inativar" (quando `active`, com diálogo de confirmação) e "Reativar" (quando `suspended` ou `cancelled`, confirmação). Inativar envia `PUT /admin/tenants/:id` com `{"status":"suspended"}`; reativar com `{"status":"active"}`. Atualizar a lista após sucesso.
- Estados de carregamento, vazio, erro (toast/mensagem padrão) e 403 (acesso negado).

### R3 — Criar e editar tenant

- Criar: campos nome e slug (texto; hint "minúsculas, números e hífen"); settings opcional editável como pares chave/valor (adicionar/remover linha; valores string). Enviar `POST /admin/tenants` com `{name, slug, settings?}`. Erros: 400 exibidos por campo/mensagem; 409 de slug duplicado destacado no campo slug. Sucesso: toast, fechar, recarregar lista.
- Editar: carrega os dados do tenant (`GET` ou linha selecionada); campos nome, status (`active`/`suspended`/`cancelled` — ou apenas ativo/inativo na UI, mantendo valor atual se cancelado), settings (pares chave/valor; ao salvar envia o mapa completo se alterado, senão omite). Slug somente leitura (imutável; não enviar no PUT). Enviar `PUT /admin/tenants/:id` com apenas campos alterados (ou nome/status/settings quando alterados). 400/404 exibidos; sucesso recarrega lista.

### R4 — Gestão do owner do tenant

- Na tela de editar tenant (ou painel/drawer "Owner" acessado pela linha), seção "Owner":
  - Carrega `GET /admin/tenants/:id/owner`; 404 = "Tenant sem owner" e mostra formulário de criação.
  - Criar owner: campos nome, e-mail, senha inicial (mín. 8; sem autofill); envia `POST /admin/tenants/:id/owner`. 409 (já tem owner / e-mail em uso), 400 e 404 exibidos; sucesso atualiza a seção.
  - Owner existente: mostra nome, e-mail, status; ações "Redefinir senha" (diálogo com nova senha mín. 8 → `PUT /admin/tenants/:id/owner/password`) e "Desativar" (quando `active`) / "Reativar" (quando `inactive`) (confirmação → `PUT /admin/tenants/:id/owner/status` com `active`/`inactive`). Erros 400/404 exibidos; sucesso atualiza.
- Sem campos de senha em texto plano após envio; não logar senha.

### R5 — Tipos, API e i18n

- `src/types/index.ts`: `UserRole`/`Role` com `super_admin`; tipos `Tenant`, `TenantStatus`, `CreateTenantInput`, `UpdateTenantInput`, `TenantOwner`/owner types alinhados aos contratos das specs 02/05.
- `src/lib/api.ts`: funções para os endpoints de tenants e owner (list com params, get, create, update, getOwner, createOwner, resetOwnerPassword, setOwnerStatus) seguindo o cliente existente.
- i18n: **todos** os textos novos (menu, títulos, colunas, botões, diálogos, erros, estados vazios) em `pt-BR.json`, `en.json` e `es.json` — nenhuma string hardcoded na UI.

### R6 — Observability

- Página `/observability` continua funcional para `super_admin` (agora escopo de plataforma, conforme spec 01), sem mudar o layout; apenas o gating de acesso passa a ser `super_admin`.

## Testes

- Unit (se houver setup de testes de UI) / e2e Playwright:
  - `super_admin`: vê menu Tenants e Observability; acessa `/tenants`; lista com paginação/filtro/busca (API mockada); cria tenant (inclui erro 409 de slug); edita nome/status/settings; inativa (confirma → PUT status suspended) e reativa; cria owner, redefine senha e desativa/reativa; rota de tenant redireciona/bloqueia.
  - `admin`/`owner` de tenant: não vê menu Tenants; `/observability` mostra acesso negado (sem chamar API); `/tenants` mostra acesso negado; menus de tenant continuam funcionando.
  - `agent`/`supervisor`: comportamento de acesso negado mantido.
- Verificações: `npx tsc --noEmit`, lint/build do `web/admin` e e2e novos verdes; checar chaves i18n nos três locales.

## Critérios de aceite

- Menu e rotas de plataforma (`/tenants`, `/observability`) acessíveis somente por `super_admin`; usuários de tenant veem acesso negado/sem menu.
- Tela de tenants permite listar (paginação, filtro por status, busca nome/slug), criar, editar e inativar/reativar.
- Tela permite criar e gerenciar o owner do tenant (criar, redefinir senha, desativar/reativar).
- Textos nos três idiomas; `npx tsc --noEmit` e e2e verdes.

## Fora do escopo

- Novas telas de plataforma além de tenants/owner/observability existente.
- Alterações de design system, temas ou refatoração de telas de tenant.
- Gestão de planos/cobrança na UI.
