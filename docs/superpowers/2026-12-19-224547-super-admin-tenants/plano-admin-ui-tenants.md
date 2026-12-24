# Plano de Implementação — UI admin: tenants, owner e gating de `super_admin` (spec 06)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Dar ao `super_admin` da plataforma (sem tenant) as telas `/tenants` (listar/criar/editar/inativar/reativar tenants e gerenciar o owner de cada tenant) e `/observability`, e isolar os dois lados do gating (menu e rota) entre `super_admin` e usuários de tenant, com i18n nos três locales.

**Architecture:** Tudo em `web/admin/**`. O RBAC de UI (`src/lib/rbac.ts`) passa a espelhar os grupos de rota do backend (`/tenants` e `/observability` só `super_admin`; `super_admin` sem acesso a rota de tenant). O `RoleGuard` nega usuários de tenant nas rotas de plataforma (sem montar a página, portanto sem chamadas de API) e redireciona `super_admin` de qualquer rota de tenant para `/tenants` (o que também resolve o pouso após o login). A `Sidebar` filtra os itens por `PLATFORM_ONLY_ROUTES` (fonte única no `rbac.ts`), e o `DashboardLayout` não monta o `WebSocketProvider` (escopado por tenant) para `super_admin`. A tela `/tenants` reusa os componentes `src/components/ui/*`, `react-query`, `toast` e o padrão de tabela paginada/formulário em dialog existente; a API de plataforma é isolada em `tenantsApi` (`src/lib/api.ts`). Os e2e Playwright usam API mockada (inclusive um backend em memória em `e2e/helpers.ts`) e locale fixado em `en` pelo `setupAuth`.

**Tech Stack:** Next.js 16.3.0 (App Router), React 19, TypeScript 5.7, TanStack Query 5, next-intl 4, Radix/shadcn (`src/components/ui/*`), Tailwind; Playwright 1.58 para e2e; Node 24 / npm 11.

## Global Constraints

- **Escopo:** apenas `web/admin/**`; nenhum arquivo do backend Go, specs, docs ou migrações. Arquivos tocados: os listados nas 20 tarefas abaixo (os extras declarados em relação ao mapa do orquestrador são `src/types/index.ts`, `src/lib/query.tsx`, `src/lib/rbac.ts`, `src/components/layout/nav-config.ts`, `src/components/layout/sidebar.tsx`, `src/components/role-guard.tsx`, `src/app/(dashboard)/layout.tsx`, `src/app/(dashboard)/observability/components/channel-logs-viewer.tsx`, os três locales, `src/app/(dashboard)/tenants/**`, `e2e/helpers.ts`, `e2e/observability.spec.ts` e os três `e2e/tenants*.spec.ts`).
- **Ambiente:** Node 24 / npm 11. O worktree novo não tem `web/admin/node_modules`: antes de qualquer verificação, em `web/admin`, rodar `npm ci` (o `package-lock.json` está versionado; `node_modules` é gitignored). Se os navegadores do Playwright não estiverem instalados na máquina, rodar `npx playwright install chromium`. Nenhum arquivo versionado é criado por esses comandos.
- **Build:** `npm run build` exige `NEXT_PUBLIC_API_URL` e `NEXT_PUBLIC_WS_URL` definidos (ver `web/admin/next.config.ts:assertBuildTimeEnv`). Usar, em PowerShell, `$env:NEXT_PUBLIC_API_URL='http://localhost:8081/api/v1'; $env:NEXT_PUBLIC_WS_URL='ws://localhost:8081/api/v1/ws'` antes de `npm run build`.
- **Sem dependências novas:** usar somente o que já está em `web/admin/package.json` e os componentes de `web/admin/src/components/ui/*`; seguir o padrão de página/tabela/dialog/formulário/toast de `users/page.tsx`, `roles/page.tsx`, `audit-logs/page.tsx` e `sandbox-allowlist/page.tsx`.
- **i18n obrigatório:** todo texto novo (menu, títulos, colunas, botões, diálogos, erros, estados vazios, toasts) existe em `src/i18n/locales/pt-BR.json`, `en.json` e `es.json`; nenhuma string hardcoded na UI. Os e2e fixam `locale=en` via `setupAuth`, então os seletores dos testes usam os valores de `en.json`.
- **Contratos das specs 02/05:** `POST/GET /admin/tenants`, `GET/PUT /admin/tenants/:id`, `GET/POST /admin/tenants/:id/owner`, `PUT /admin/tenants/:id/owner/password`, `PUT /admin/tenants/:id/owner/status`; resposta de lista com envelope `{ success, data, meta }` (`page`, `page_size`, `total_pages`, `total_items`, `has_next`, `has_previous`); `PUT /admin/tenants/:id` aceita só campos alterados e nunca envia `slug`; senhas nunca ficam em texto plano na tela nem são logadas.
- **TDD:** os arquivos de teste novos/alterados são tarefas próprias e são escritos **antes** da implementação que os faz passar (cada um registra o baseline vermelho); a tarefa de implementação consumidora declara a tarefa de teste em `Depends on:`. O gate de saída exige a suíte Playwright completa verde.
- **Commits:** o implementador não commita; o agente principal commita somente o arquivo de `Files:` de cada tarefa, após a aprovação da revisão da tarefa.
- **Idioma:** plano e relatórios em pt-BR; código, comentários e chaves i18n seguem o estilo do repositório.

## Dispensa explícita (waiver) — lint da spec 06

O único item da spec 06 dispensado é o **lint** citado em "Verificações: `npx tsc --noEmit`, lint/build do `web/admin` e e2e novos verdes":

- `web/admin` não configura linter (não há config/dependência de ESLint nem script correspondente) e o `package.json` só define os scripts `dev`, `build`, `start` e `test:e2e:real` (não existe `lint`).
- O Next.js 16.3.0 não oferece mais `next lint`.
- Portanto **não há comando de lint a executar** nesta track; essa parte da spec 06 fica explicitamente dispensada.
- `npx tsc --noEmit` e `npm run build` continuam **obrigatórios** no gate de saída e **não** executam lint.

## Rastreabilidade (spec 06 → tarefas → verificação)

| Critério de aceite / requisito da spec 06 | Tarefas | Verificação |
|---|---|---|
| **AC1 / R1** — Menu e rotas de plataforma (`/tenants`, `/observability`) acessíveis somente por `super_admin`; usuários de tenant veem acesso negado/sem menu; `super_admin` não vê navegação de tenant e rota de tenant redireciona/bloqueia sem chamada de API de tenant | 1 (`helpers.ts`), 2 (`types`), 4–6 (i18n `nav.tenants`/`nav.groups.platform`/`tenants.*`), 8 (`observability.spec.ts` super_admin), 11 (`tenants-gating.spec.ts`, red), 12 (`rbac.ts`), 15 (`sidebar.tsx`), 16 (`role-guard.tsx`), 17 (`layout.tsx` sem WebSocket para `super_admin`), 18 (`channel-logs-viewer.tsx` sem `/channels` para `super_admin`), 19 (`nav-config.ts`), 20 (`tenants/page.tsx`) | Task 12: `npx tsc --noEmit` + probe Node do RBAC (`RBAC_PROBE_OK`); Task 20: `npx playwright test e2e/observability.spec.ts e2e/tenants.spec.ts e2e/tenants-owner.spec.ts e2e/tenants-gating.spec.ts` verde (testes de menu, redirect de `/conversations` para `/tenants` com espião de rotas zerado, login do `super_admin` caindo em `/tenants`, negação de `/tenants` e `/observability` para admin/owner/agent/supervisor com espião de `/api/v1/admin/tenants*` e `/api/v1/observability*` zerado, `/observability` do `super_admin` sem `/channels`); Gate: suíte completa `npx playwright test` verde |
| **AC1 / R1 (header/avatar)** — nome/e-mail do `super_admin` logado exibidos (reaproveita `auth-store`/`header`/`sidebar`) | 1 (`helpers.ts` modela `super_admin` com `tenant_id: ''`), 15 (`sidebar.tsx` mantém o rodapé de usuário para plataforma), 11/20 (e2e usa `Super Admin`/`superadmin@platform.local`) | Gate: `helpers.ts` contém `super_admin` e `tenant_id: ''`; Task 11 (`tenants-gating.spec.ts`) assevera `Super Admin`/`superadmin@platform.local` no rodapé da sidebar; `npx playwright test` verde |
| **AC2 / R2** — `/tenants` lista com colunas nome/slug/plano/status/criado em/ações, paginação via `meta`, filtro de status (todos/ativo/inativo→`suspended`/cancelado), busca por nome/slug preservando filtro e resetando página, botão "Novo tenant", ações Editar/Inativar (confirmação, `PUT {status:"suspended"}`)/Reativar (confirmação, `PUT {status:"active"}`), estados carregando/vazio/erro/403 | 2 (`types`: `TenantStatus`, inputs), 3 (`queryKeys.tenants`), 4–6 (i18n), 7 (`tenantsApi`), 9 (`tenants.spec.ts`, red), 13 (`owner-section`), 14 (`tenant-form-dialog`), 15/16/17/18/19 (gating), 20 (`tenants/page.tsx`) | Task 9: spec criado e roda vermelho contra a rota `/tenants` inexistente; Task 20: `npx playwright test e2e/tenants.spec.ts` verde (paginação/filtro/busca verificados por `URL.searchParams` capturados no mock; criar; 409 de slug; 400; editar só campos alterados sem `slug`; inativar/reativar com confirmação e corpo do `PUT`); Gate: `npx playwright test` completo verde |
| **AC2 / R3** — Criar tenant: nome/slug (hint "minúsculas, números e hífen"), settings opcional em pares chave/valor, `POST {name, slug, settings?}`, 400 por mensagem, 409 de slug destacado no campo slug, sucesso toast/fecha/recarrega. Editar: nome, status (active/suspended/cancelled), settings (mapa completo só se alterado), slug somente leitura e não enviado, `PUT` só com campos alterados, 400/404 exibidos, sucesso recarrega | 2, 4–6, 7, 9 (`tenants.spec.ts`), 14 (`tenant-form-dialog.tsx`), 20 (`tenants/page.tsx`) | Task 20: `tenants.spec.ts` verde (`POST` body exato com `settings`, erro 409 "This slug is already in use" no dialog, erro 400 do backend exibido, `PUT` exato `{ name }` quando só o nome muda e `{ name, status, settings }` quando mudam, `#tenant-slug` desabilitado e ausente do body); Gate: suíte completa verde |
| **AC3 / R4** — Gestão do owner na tela de editar tenant: `GET /admin/tenants/:id/owner` (404 = "Tenant sem owner" + formulário), criar owner (nome/e-mail/senha mín. 8, sem autofill, `POST`), 409/400/404 exibidos, sucesso atualiza; owner existente mostra nome/e-mail/status; "Redefinir senha" (diálogo, mín. 8, `PUT .../owner/password`) e "Desativar"/"Reativar" (confirmação, `PUT .../owner/status` com `active`/`inactive`); sem senha em texto plano após envio nem em log | 2 (`TenantOwner`, `CreateTenantOwnerInput`), 3 (`queryKeys.tenants.owner`), 4–6 (i18n `tenants.owner.*`), 7 (`tenantsApi.getOwner/createOwner/resetOwnerPassword/setOwnerStatus`), 10 (`tenants-owner.spec.ts`, red), 13 (`owner-section.tsx`), 14 (`tenant-form-dialog.tsx`), 20 (`tenants/page.tsx`) | Task 10: spec criado e roda vermelho (rota `/tenants` inexistente); Task 20: `npx playwright test e2e/tenants-owner.spec.ts` verde (404→formulário, validação de senha mín. 8 sem request, `POST` body exato, campo de senha some e texto não aparece, 409 e-mail em uso e 409 owner existente, `PUT` de senha com body exato, desativar/reativar com confirmação e `PUT {status}`); Gate: suíte completa verde |
| **AC4 / R5** — `types/index.ts` com `UserRole`/`Role` contendo `super_admin`, `Tenant`, `TenantStatus`, `CreateTenantInput`, `UpdateTenantInput`, `TenantOwner`; `api.ts` com list/get/create/update/getOwner/createOwner/resetOwnerPassword/setOwnerStatus; i18n nos três locales sem string hardcoded | 2 (`types/index.ts`), 3 (`query.tsx`), 4 (`pt-BR.json`), 5 (`en.json`), 6 (`es.json`), 7 (`api.ts`), 12 (`rbac.ts` com `Role` incluindo `super_admin`) | Tasks 2, 3, 7, 12: `npx tsc --noEmit` exit 0 (e probe Node do RBAC na Task 12); Tasks 4, 5: probe Node com a lista completa de chaves em cada arquivo; Task 6: probe Node de paridade das chaves `tenants.*` + `nav.tenants` + `nav.groups.platform` entre os três locales; Gate: `npx tsc --noEmit`, `npm run build`, suíte Playwright e probe de i18n verdes |
| **AC4 / R6** — `/observability` continua funcional para `super_admin` sem mudar o layout; gating passa a ser `super_admin` (e tenant não chama `/channels` na página de plataforma) | 8 (`observability.spec.ts` para `super_admin`), 12 (`rbac.ts` remove `/observability` de `ADMIN_ONLY_ROUTES` e o põe em `PLATFORM_ONLY_ROUTES`), 16 (`role-guard.tsx`), 18 (`channel-logs-viewer.tsx` desabilita `/channels` para `super_admin`), 19 (`nav-config.ts` move Observability para o grupo `platform`) | Task 8: baseline vermelho do spec atualizado; Task 20: `npx playwright test e2e/observability.spec.ts e2e/tenants-gating.spec.ts` verde, incluindo `/observability` do `super_admin` sem chamadas a `/api/v1/channels` e tenant negado sem chamar `/observability`; Gate: suíte completa verde |
| **Spec 06 — Testes** (Playwright `super_admin`, `admin`/`owner` de tenant, `agent`/`supervisor`; `npx tsc --noEmit`; build; chaves i18n nos três locales) | 1 (`UserRole` inclui `owner`), 8, 9, 10, 11 (gating parametrizado para `admin`/`owner`, `agent` e `supervisor`), 20 e gate | Gate de saída (seção ao final): Node 24/npm 11, `npx tsc --noEmit`, `npm run build` com envs, `npx playwright test` (suíte completa), probe de paridade i18n, conferência de `helpers.ts`; lint dispensado conforme waiver acima |
| **Spec 06 — Waiver de lint** | — | Seção "Dispensa explícita (waiver) — lint da spec 06" e Gate de saída; nenhum comando de lint é exigido |

---

## Phase 1: Fundação de tipos, helpers e chaves i18n

> **Execution:** non-blocking — level 1 of the dependency graph. 5 tasks, one subagent each, dispatched immediately.

### Task 1: `e2e/helpers.ts` — `super_admin`, `tenant_id` vazio e mock backend de tenants/owner

**Depends on:** []

**Files:**
- Modify: `web/admin/e2e/helpers.ts`

**Verify:** em `web/admin`, `npx tsc --noEmit` — esperado exit 0 e nenhuma saída. (Depois de Task 20, os specs usam os helpers; o type-check cobre este arquivo porque `tsconfig.json` inclui `**/*.ts`.)

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/e2e/helpers.ts` após o retorno do implementador, antes da revisão da tarefa.

**Interfaces:**
- Consumes: nada.
- Produces: `UserRole` (inclui `'owner'` e `'super_admin'`), `setupAuth(page, role)` (para `super_admin` usa `tenant_id: ''`, e-mail `superadmin@platform.local`, nome `Super Admin`; para `owner` mantém o usuário de tenant com `role: 'owner'`), `setupSuperAdminAuth(page)`, `mockTenantsBackend(page, initial?)` devolvendo `TenantsBackendState` mutável (`tenants`, `owners`, `requests`, `listError`), `makeTenant(overrides)`, `makeOwner(overrides)`, tipos `MockTenant`, `MockTenantOwner`, `TenantsBackendRequest`, `TenantsBackendState`.

- [ ] **Step 1: Registrar baseline**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0 (baseline verde antes da edição).

- [ ] **Step 2: Atualizar o arquivo**

Substitua a união `UserRole` e a assinatura/construção do usuário em `setupAuth`:

```ts
export type UserRole = 'admin' | 'owner' | 'supervisor' | 'agent' | 'viewer' | 'super_admin'
```

```ts
export async function setupAuth(page: Page, role: UserRole = 'admin') {
  const mockUser =
    role === 'super_admin'
      ? {
          ...baseMockUser,
          id: 'super-admin-1',
          tenant_id: '',
          email: 'superadmin@platform.local',
          name: 'Super Admin',
          role,
        }
      : { ...baseMockUser, role }
```

Mantenha o restante de `setupAuth` igual (cookies `linktor_authed`/`locale`, `auth-storage`, mocks de refresh/logout/me/stats usando `mockUser`). Depois de `setupViewerAuth`, adicione:

```ts
export const setupSuperAdminAuth = (page: Page) => setupAuth(page, 'super_admin')
```

No fim do arquivo, acrescente o mock backend em memória (os specs `tenants*.spec.ts` usam este helper):

```ts
export interface MockTenant {
  id: string
  name: string
  slug: string
  plan: string
  status: 'active' | 'suspended' | 'cancelled'
  settings: Record<string, string>
  limits: Record<string, number>
  created_at: string
  updated_at: string
}

export interface MockTenantOwner {
  id: string
  tenant_id: string
  name: string
  email: string
  role: 'owner'
  status: 'active' | 'inactive'
  created_at: string
  updated_at: string
}

export interface TenantsBackendRequest {
  method: string
  path: string
  query: Record<string, string>
  body: Record<string, unknown> | null
}

export interface TenantsBackendState {
  tenants: MockTenant[]
  owners: Record<string, MockTenantOwner>
  requests: TenantsBackendRequest[]
  listError: { status: number; message: string } | null
}

export function makeTenant(
  overrides: Partial<MockTenant> & Pick<MockTenant, 'id' | 'name' | 'slug'>
): MockTenant {
  return {
    plan: 'free',
    status: 'active',
    settings: {},
    limits: { max_channels: 2, max_users: 5, max_contacts: 100, max_messages_per_month: 1000 },
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  }
}

export function makeOwner(
  overrides: Partial<MockTenantOwner> & Pick<MockTenantOwner, 'tenant_id' | 'name' | 'email'>
): MockTenantOwner {
  return {
    id: `owner-${overrides.tenant_id}`,
    role: 'owner',
    status: 'active',
    created_at: '2026-01-02T00:00:00Z',
    updated_at: '2026-01-02T00:00:00Z',
    ...overrides,
  }
}

/**
 * Mock em memória da API de plataforma de tenants/owner (specs 02/05),
 * com registro de requests para os e2e verificarem query/body.
 */
export async function mockTenantsBackend(
  page: Page,
  initial: { tenants?: MockTenant[]; owners?: Record<string, MockTenantOwner> } = {}
): Promise<TenantsBackendState> {
  const state: TenantsBackendState = {
    tenants: [...(initial.tenants ?? [])],
    owners: { ...(initial.owners ?? {}) },
    requests: [],
    listError: null,
  }
  let nextTenant = state.tenants.length + 1

  await page.route('**/api/v1/admin/tenants**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname.replace(/^\/api\/v1/, '')
    let body: Record<string, unknown> | null = null
    try {
      body = req.postDataJSON() as Record<string, unknown>
    } catch {
      body = null
    }
    state.requests.push({
      method: req.method(),
      path,
      query: Object.fromEntries(url.searchParams.entries()),
      body,
    })

    const ok = (status: number, data: unknown, meta?: unknown) =>
      route.fulfill({
        status,
        contentType: 'application/json',
        body: JSON.stringify({ success: true, data, ...(meta ? { meta } : {}) }),
      })
    const fail = (status: number, code: string, message: string) =>
      route.fulfill({
        status,
        contentType: 'application/json',
        body: JSON.stringify({ success: false, error: { code, message } }),
      })

    const method = req.method()

    const ownerMatch = path.match(/^\/admin\/tenants\/([^/]+)\/owner(?:\/(password|status))?$/)
    if (ownerMatch) {
      const [, tenantId, action] = ownerMatch
      const tenant = state.tenants.find((t) => t.id === tenantId)
      if (!tenant) return fail(404, 'TENANT_NOT_FOUND', 'Tenant not found')
      const owner = state.owners[tenantId]
      if (method === 'GET' && !action) {
        if (!owner) return fail(404, 'USER_NOT_FOUND', 'Owner not found')
        return ok(200, owner)
      }
      if (method === 'POST' && !action) {
        if (owner) return fail(409, 'CONFLICT', 'Tenant already has an owner')
        const name = String(body?.name ?? '').trim()
        const email = String(body?.email ?? '').trim().toLowerCase()
        const password = String(body?.password ?? '')
        if (!name || !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email) || password.length < 8) {
          return fail(400, 'VALIDATION_ERROR', 'invalid owner payload')
        }
        const emailTaken = Object.values(state.owners).some(
          (o) => o && o.email.toLowerCase() === email
        )
        if (emailTaken) return fail(409, 'CONFLICT', 'Email already in use')
        const created = makeOwner({ tenant_id: tenantId, name, email })
        state.owners[tenantId] = created
        return ok(201, created)
      }
      if (method === 'PUT' && action === 'password') {
        if (!owner) return fail(404, 'USER_NOT_FOUND', 'Owner not found')
        const password = String(body?.password ?? '')
        if (password.length < 8) {
          return fail(400, 'VALIDATION_ERROR', 'Password must be at least 8 characters')
        }
        owner.updated_at = '2026-01-03T00:00:00Z'
        return ok(200, { message: 'Owner password updated' })
      }
      if (method === 'PUT' && action === 'status') {
        if (!owner) return fail(404, 'USER_NOT_FOUND', 'Owner not found')
        const status = String(body?.status ?? '')
        if (status !== 'active' && status !== 'inactive') {
          return fail(400, 'VALIDATION_ERROR', 'invalid status')
        }
        owner.status = status
        owner.updated_at = '2026-01-03T00:00:00Z'
        return ok(200, owner)
      }
      return fail(404, 'NOT_FOUND', 'Not found')
    }

    const idMatch = path.match(/^\/admin\/tenants\/([^/]+)$/)
    if (idMatch) {
      const tenant = state.tenants.find((t) => t.id === idMatch[1])
      if (!tenant) return fail(404, 'TENANT_NOT_FOUND', 'Tenant not found')
      if (method === 'GET') return ok(200, tenant)
      if (method === 'PUT') {
        if (body && ('slug' in body || 'plan' in body || 'limits' in body)) {
          return fail(400, 'VALIDATION_ERROR', 'slug, plan and limits cannot be changed')
        }
        if (body && 'name' in body) {
          const name = String(body.name ?? '').trim()
          if (!name) return fail(400, 'VALIDATION_ERROR', 'name is required')
          tenant.name = name
        }
        if (body && 'status' in body) {
          const status = String(body.status ?? '')
          if (!['active', 'suspended', 'cancelled'].includes(status)) {
            return fail(400, 'VALIDATION_ERROR', 'invalid status')
          }
          tenant.status = status as MockTenant['status']
        }
        if (body && 'settings' in body) {
          const settings = body.settings
          if (!settings || typeof settings !== 'object' || Array.isArray(settings)) {
            return fail(400, 'VALIDATION_ERROR', 'invalid settings')
          }
          tenant.settings = Object.fromEntries(
            Object.entries(settings as Record<string, unknown>).map(([k, v]) => [k, String(v)])
          )
        }
        tenant.updated_at = '2026-01-03T00:00:00Z'
        return ok(200, tenant)
      }
      return fail(405, 'METHOD_NOT_ALLOWED', 'Method not allowed')
    }

    if (path === '/admin/tenants' && method === 'GET') {
      if (state.listError) {
        return fail(state.listError.status, String(state.listError.status), state.listError.message)
      }
      const pageParam = Math.max(1, Number(url.searchParams.get('page') || '1') || 1)
      const pageSize = Math.max(1, Number(url.searchParams.get('page_size') || '20') || 20)
      const status = url.searchParams.get('status') || ''
      const q = (url.searchParams.get('q') || '').trim().toLowerCase()
      if (status && !['active', 'suspended', 'cancelled'].includes(status)) {
        return fail(400, 'VALIDATION_ERROR', 'invalid status')
      }
      const filtered = state.tenants.filter(
        (t) =>
          (!status || t.status === status) &&
          (!q || t.name.toLowerCase().includes(q) || t.slug.toLowerCase().includes(q))
      )
      const totalItems = filtered.length
      const totalPages = Math.max(1, Math.ceil(totalItems / pageSize))
      const start = (pageParam - 1) * pageSize
      const data = filtered.slice(start, start + pageSize)
      return ok(200, data, {
        page: pageParam,
        page_size: pageSize,
        total_pages: totalPages,
        total_items: totalItems,
        has_next: pageParam < totalPages,
        has_previous: pageParam > 1,
      })
    }

    if (path === '/admin/tenants' && method === 'POST') {
      const name = String(body?.name ?? '').trim()
      const slug = String(body?.slug ?? '')
      if (!name || name.length > 255) {
        return fail(400, 'VALIDATION_ERROR', name.length > 255 ? 'name is too long' : 'name is required')
      }
      if (!/^[a-z0-9]+(?:-[a-z0-9]+)*$/.test(slug)) {
        return fail(400, 'VALIDATION_ERROR', 'invalid slug')
      }
      if (body && 'plan' in body) return fail(400, 'VALIDATION_ERROR', 'plan is not accepted')
      if (state.tenants.some((t) => t.slug === slug)) {
        return fail(409, 'CONFLICT', 'Slug already in use')
      }
      const settings =
        body?.settings && typeof body.settings === 'object' && !Array.isArray(body.settings)
          ? Object.fromEntries(
              Object.entries(body.settings as Record<string, unknown>).map(([k, v]) => [
                k,
                String(v),
              ])
            )
          : {}
      const created = makeTenant({ id: `tenant-${nextTenant++}`, name, slug, settings })
      state.tenants.push(created)
      return ok(201, created)
    }

    return fail(404, 'NOT_FOUND', 'Not found')
  })

  return state
}
```

- [ ] **Step 3: Rodar a verificação**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0, sem saída.

---

### Task 2: `src/types/index.ts` — `UserRole`, `TenantStatus`, inputs de tenant e tipos de owner

**Depends on:** []

**Files:**
- Modify: `web/admin/src/types/index.ts`

**Verify:** em `web/admin`, `npx tsc --noEmit` — esperado exit 0. (Probe adicional sem escrita: `node -e "const fs=require('fs');const s=fs.readFileSync('src/types/index.ts','utf8');for(const t of ['UserRole','TenantStatus','CreateTenantInput','UpdateTenantInput','TenantOwner','CreateTenantOwnerInput'])if(!s.includes('export '+(t==='TenantStatus'||t==='UserRole'?'type':'interface')+' '+t))process.exit(1);console.log('TYPES_OK')"` — esperado `TYPES_OK`.)

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/types/index.ts`.

**Interfaces:**
- Consumes: nada.
- Produces: `UserRole = 'super_admin' | 'owner' | 'admin' | 'supervisor' | 'agent'`; `TenantStatus = 'active' | 'suspended' | 'cancelled'`; `Tenant.status: TenantStatus`; `TenantOwner` (id, tenant_id, name, email, role: `'owner'`, status `'active' | 'inactive' | 'suspended'`, timestamps opcionais); `CreateTenantOwnerInput { name; email; password }`; `CreateTenantInput { name; slug; settings?: Record<string,string> }`; `UpdateTenantInput { name?; status?: TenantStatus; settings?: Record<string,string> }`.

- [ ] **Step 1: Registrar baseline**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0.

- [ ] **Step 2: Editar o arquivo**

Antes de `export interface User`, adicione:

```ts
// Platform + tenant roles (mirrors internal/domain/entity/user.go).
export type UserRole = 'super_admin' | 'owner' | 'admin' | 'supervisor' | 'agent'
```

Em `User`, mantenha `role` como está (`'admin' | 'agent' | 'supervisor'`): `/users` é rota de tenant e nunca lista `super_admin`; ampliar `User.role` quebraria os tipos de `users/page.tsx` (fora do escopo). O papel de plataforma é modelado em `rbac.ts` (`Role`) e em `TenantOwner`.

Substitua o bloco `// Tenant` (de `export interface Tenant` até o fim de `TenantLimits`) por:

```ts
// Tenant
export type TenantStatus = 'active' | 'suspended' | 'cancelled'

export interface Tenant {
  id: string
  name: string
  slug: string
  plan: 'free' | 'starter' | 'professional' | 'enterprise'
  status: TenantStatus
  settings: Record<string, unknown>
  limits: TenantLimits
  created_at: string
  updated_at: string
}

export interface CreateTenantInput {
  name: string
  slug: string
  settings?: Record<string, string>
}

export interface UpdateTenantInput {
  name?: string
  status?: TenantStatus
  settings?: Record<string, string>
}

export interface TenantOwner {
  id: string
  tenant_id: string
  name: string
  email: string
  role: 'owner'
  status: 'active' | 'inactive' | 'suspended'
  avatar_url?: string | null
  created_at?: string
  updated_at?: string
}

export interface CreateTenantOwnerInput {
  name: string
  email: string
  password: string
}

export interface TenantLimits {
  max_channels: number
  max_users: number
  max_contacts: number
  max_messages_per_month: number
}
```

(O bloco `TenantLimits` original fica logo abaixo de `Tenant`; o código acima apenas o recoloca depois dos novos tipos — mantenha uma única definição.)

- [ ] **Step 3: Rodar a verificação**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0, sem saída. Depois rode o probe do **Verify**; esperado `TYPES_OK`.

---

### Task 3: `src/lib/query.tsx` — `queryKeys.tenants`

**Depends on:** []

**Files:**
- Modify: `web/admin/src/lib/query.tsx`

**Verify:** em `web/admin`, `npx tsc --noEmit` — esperado exit 0.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/lib/query.tsx`.

**Interfaces:**
- Consumes: nada.
- Produces: `queryKeys.tenants.all`, `queryKeys.tenants.lists()`, `queryKeys.tenants.list(filters)`, `queryKeys.tenants.owner(tenantId)`.

- [ ] **Step 1: Registrar baseline**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0.

- [ ] **Step 2: Editar o arquivo**

Dentro do objeto `queryKeys`, antes de `sandboxAllowlist`, adicione:

```ts
  // Platform tenants (specs 02/05)
  tenants: {
    all: ['tenants'] as const,
    lists: () => [...queryKeys.tenants.all, 'list'] as const,
    list: (filters: Record<string, unknown>) =>
      [...queryKeys.tenants.lists(), filters] as const,
    owner: (tenantId: string) => [...queryKeys.tenants.all, 'owner', tenantId] as const,
  },
```

- [ ] **Step 3: Rodar a verificação**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0, sem saída.

---

### Task 4: `src/i18n/locales/pt-BR.json` — chaves de tenants, owner e menu de plataforma

**Depends on:** []

**Files:**
- Modify: `web/admin/src/i18n/locales/pt-BR.json`

**Verify:** em `web/admin`, `node -e "const j=require('./src/i18n/locales/pt-BR.json'); const need=[['nav','tenants','Tenants'],['nav','groups','platform','Plataforma'],['tenants','title','Tenants'],['tenants','newTenant','Novo tenant'],['tenants','filter','inactive','Inativo'],['tenants','status','suspended','Suspenso'],['tenants','actions','deactivate','Inativar'],['tenants','form','errors','slugTaken','Este slug já está em uso'],['tenants','owner','createOwner','Criar owner'],['tenants','owner','deactivate','Desativar']]; for (const path of need) { let v=j; for (const k of path.slice(0,-1)) v=v && v[k]; const val=v; if (typeof val !== 'string' || val!==path[path.length-1]) { console.error('missing', path); process.exit(1) } } const req=['title','subtitle','newTenant','editTenant','searchPlaceholder','filterByStatus','deactivateTitle','deactivateConfirm','reactivateTitle','reactivateConfirm','empty','emptyHint','loadError','retry','accessDenied','accessDeniedDescription']; for (const k of req) if (typeof j.tenants?.[k] !== 'string') { console.error('missing tenants.'+k); process.exit(1) } console.log('PTBR_I18N_OK')"` — esperado `PTBR_I18N_OK`.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/i18n/locales/pt-BR.json`.

**Interfaces:**
- Consumes: nada.
- Produces: `nav.tenants`, `nav.groups.platform`, e o namespace top-level `tenants` (`title`, `subtitle`, `newTenant`, `editTenant`, `searchPlaceholder`, `filterByStatus`, `filter.{all,active,inactive,cancelled}`, `columns.{name,slug,plan,status,createdAt,actions}`, `status.{active,suspended,cancelled}`, `actions.{edit,deactivate,reactivate}`, `deactivateTitle`, `deactivateConfirm`, `reactivateTitle`, `reactivateConfirm`, `empty`, `emptyHint`, `loadError`, `retry`, `accessDenied`, `accessDeniedDescription`, `toast.{created,updated,deactivated,reactivated}`, `form.*` e `owner.*`).

- [ ] **Step 1: Editar o arquivo (3 inserções)**

1. Dentro de `"nav"` → `"groups"`, adicione `"platform": "Plataforma"`.
2. Dentro de `"nav"`, adicione `"tenants": "Tenants"`.
3. No objeto raiz, adicione a chave `"tenants"` com o objeto abaixo (ex.: logo após `"sandboxAllowlist"`), preservando a vírgula/JSON válido:

```json
"tenants": {
  "title": "Tenants",
  "subtitle": "Gerencie os tenants da plataforma e seus owners.",
  "newTenant": "Novo tenant",
  "editTenant": "Editar tenant",
  "searchPlaceholder": "Buscar por nome ou slug",
  "filterByStatus": "Filtrar por status",
  "filter": {
    "all": "Todos os status",
    "active": "Ativo",
    "inactive": "Inativo",
    "cancelled": "Cancelado"
  },
  "columns": {
    "name": "Nome",
    "slug": "Slug",
    "plan": "Plano",
    "status": "Status",
    "createdAt": "Criado em",
    "actions": "Ações"
  },
  "status": {
    "active": "Ativo",
    "suspended": "Suspenso",
    "cancelled": "Cancelado"
  },
  "actions": {
    "edit": "Editar",
    "deactivate": "Inativar",
    "reactivate": "Reativar"
  },
  "deactivateTitle": "Inativar tenant",
  "deactivateConfirm": "Inativar o tenant \"{name}\"? Os usuários perderão o acesso; nenhum dado é apagado.",
  "reactivateTitle": "Reativar tenant",
  "reactivateConfirm": "Reativar o tenant \"{name}\"?",
  "empty": "Nenhum tenant encontrado",
  "emptyHint": "Crie o primeiro tenant para começar.",
  "loadError": "Não foi possível carregar os tenants.",
  "retry": "Tentar novamente",
  "accessDenied": "Acesso negado",
  "accessDeniedDescription": "Você não tem permissão para gerenciar tenants.",
  "toast": {
    "created": "Tenant criado",
    "updated": "Tenant atualizado",
    "deactivated": "Tenant inativado",
    "reactivated": "Tenant reativado"
  },
  "form": {
    "name": "Nome",
    "namePlaceholder": "Nome da empresa",
    "slug": "Slug",
    "slugPlaceholder": "nome-da-empresa",
    "slugHint": "Letras minúsculas, números e hífen",
    "slugImmutable": "O slug não pode ser alterado após a criação",
    "status": "Status",
    "settings": "Configurações",
    "settingsHint": "Pares chave/valor opcionais",
    "settingKey": "Chave",
    "settingValue": "Valor",
    "addSetting": "Adicionar configuração",
    "removeSetting": "Remover",
    "save": "Salvar",
    "saving": "Salvando...",
    "errors": {
      "nameRequired": "Nome é obrigatório",
      "slugInvalid": "Use apenas letras minúsculas, números e hífen",
      "slugTaken": "Este slug já está em uso",
      "notFound": "Tenant não encontrado",
      "forbidden": "Acesso negado",
      "generic": "Algo deu errado"
    }
  },
  "owner": {
    "title": "Owner",
    "noOwner": "Este tenant ainda não tem owner",
    "createOwner": "Criar owner",
    "creating": "Criando...",
    "name": "Nome",
    "email": "E-mail",
    "password": "Senha inicial",
    "passwordHint": "Mínimo de 8 caracteres",
    "resetPassword": "Redefinir senha",
    "resetPasswordTitle": "Redefinir senha do owner",
    "newPassword": "Nova senha",
    "resetPasswordSuccess": "Senha do owner atualizada",
    "deactivate": "Desativar",
    "reactivate": "Reativar",
    "deactivateTitle": "Desativar owner",
    "deactivateConfirm": "Desativar o owner \"{name}\"?",
    "reactivateTitle": "Reativar owner",
    "reactivateConfirm": "Reativar o owner \"{name}\"?",
    "created": "Owner criado",
    "deactivated": "Owner desativado",
    "reactivated": "Owner reativado",
    "loadError": "Não foi possível carregar o owner.",
    "statusActive": "Ativo",
    "statusInactive": "Inativo",
    "errors": {
      "nameRequired": "Nome é obrigatório",
      "emailInvalid": "Informe um e-mail válido",
      "passwordMin": "A senha deve ter pelo menos 8 caracteres",
      "alreadyHasOwner": "Este tenant já tem um owner",
      "emailInUse": "Este e-mail já está em uso",
      "notFound": "Owner não encontrado",
      "forbidden": "Acesso negado",
      "generic": "Algo deu errado"
    }
  }
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `cd web/admin; node -e "const j=require('./src/i18n/locales/pt-BR.json'); ..."` (comando completo no **Verify** acima)
Expected: `PTBR_I18N_OK`.

---

### Task 5: `src/i18n/locales/en.json` — chaves de tenants, owner e menu de plataforma

**Depends on:** []

**Files:**
- Modify: `web/admin/src/i18n/locales/en.json`

**Verify:** em `web/admin`, `node -e "const j=require('./src/i18n/locales/en.json'); if(j.nav.tenants!=='Tenants'||j.nav.groups.platform!=='Platform'||j.tenants?.newTenant!=='New tenant'||j.tenants?.empty!=='No tenants found'||j.tenants?.toast?.created!=='Tenant created'||j.tenants?.form?.errors?.slugTaken!=='This slug is already in use'||j.tenants?.owner?.createOwner!=='Create owner'||j.tenants?.owner?.statusInactive!=='Inactive'||j.tenants?.owner?.errors?.emailInUse!=='This email is already in use'||j.tenants?.accessDeniedDescription!=='You do not have permission to manage tenants.') { console.error('en keys mismatch'); process.exit(1) } const req=['title','subtitle','newTenant','editTenant','searchPlaceholder','filterByStatus','deactivateTitle','deactivateConfirm','reactivateTitle','reactivateConfirm','empty','emptyHint','loadError','retry','accessDenied','accessDeniedDescription']; for (const k of req) if (typeof j.tenants?.[k] !== 'string') { console.error('missing tenants.'+k); process.exit(1) } console.log('EN_I18N_OK')"` — esperado `EN_I18N_OK`.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/i18n/locales/en.json`.

**Interfaces:**
- Consumes: nada.
- Produces: as mesmas chaves da Task 4 em inglês, com os valores usados pelos seletores dos e2e (`setupAuth` fixa `locale=en`).

- [ ] **Step 1: Editar o arquivo (3 inserções)**

1. Em `"nav"` → `"groups"`: `"platform": "Platform"`.
2. Em `"nav"`: `"tenants": "Tenants"`.
3. No objeto raiz, adicione `"tenants"` (ex.: após `"sandboxAllowlist"`):

```json
"tenants": {
  "title": "Tenants",
  "subtitle": "Manage platform tenants and their owners.",
  "newTenant": "New tenant",
  "editTenant": "Edit tenant",
  "searchPlaceholder": "Search by name or slug",
  "filterByStatus": "Filter by status",
  "filter": {
    "all": "All statuses",
    "active": "Active",
    "inactive": "Inactive",
    "cancelled": "Cancelled"
  },
  "columns": {
    "name": "Name",
    "slug": "Slug",
    "plan": "Plan",
    "status": "Status",
    "createdAt": "Created at",
    "actions": "Actions"
  },
  "status": {
    "active": "Active",
    "suspended": "Suspended",
    "cancelled": "Cancelled"
  },
  "actions": {
    "edit": "Edit",
    "deactivate": "Deactivate",
    "reactivate": "Reactivate"
  },
  "deactivateTitle": "Deactivate tenant",
  "deactivateConfirm": "Deactivate tenant \"{name}\"? Its users will lose access; no data is deleted.",
  "reactivateTitle": "Reactivate tenant",
  "reactivateConfirm": "Reactivate tenant \"{name}\"?",
  "empty": "No tenants found",
  "emptyHint": "Create the first tenant to get started.",
  "loadError": "Could not load tenants.",
  "retry": "Retry",
  "accessDenied": "Access denied",
  "accessDeniedDescription": "You do not have permission to manage tenants.",
  "toast": {
    "created": "Tenant created",
    "updated": "Tenant updated",
    "deactivated": "Tenant deactivated",
    "reactivated": "Tenant reactivated"
  },
  "form": {
    "name": "Name",
    "namePlaceholder": "Company name",
    "slug": "Slug",
    "slugPlaceholder": "company-name",
    "slugHint": "Lowercase letters, numbers and hyphens",
    "slugImmutable": "The slug cannot be changed after creation",
    "status": "Status",
    "settings": "Settings",
    "settingsHint": "Optional key/value pairs",
    "settingKey": "Key",
    "settingValue": "Value",
    "addSetting": "Add setting",
    "removeSetting": "Remove",
    "save": "Save",
    "saving": "Saving...",
    "errors": {
      "nameRequired": "Name is required",
      "slugInvalid": "Use lowercase letters, numbers and hyphens only",
      "slugTaken": "This slug is already in use",
      "notFound": "Tenant not found",
      "forbidden": "Access denied",
      "generic": "Something went wrong"
    }
  },
  "owner": {
    "title": "Owner",
    "noOwner": "This tenant has no owner yet",
    "createOwner": "Create owner",
    "creating": "Creating...",
    "name": "Owner name",
    "email": "Owner email",
    "password": "Initial password",
    "passwordHint": "At least 8 characters",
    "resetPassword": "Reset password",
    "resetPasswordTitle": "Reset owner password",
    "newPassword": "New password",
    "resetPasswordSuccess": "Owner password updated",
    "deactivate": "Deactivate",
    "reactivate": "Reactivate",
    "deactivateTitle": "Deactivate owner",
    "deactivateConfirm": "Deactivate the owner \"{name}\"?",
    "reactivateTitle": "Reactivate owner",
    "reactivateConfirm": "Reactivate the owner \"{name}\"?",
    "created": "Owner created",
    "deactivated": "Owner deactivated",
    "reactivated": "Owner reactivated",
    "loadError": "Could not load owner.",
    "statusActive": "Active",
    "statusInactive": "Inactive",
    "errors": {
      "nameRequired": "Name is required",
      "emailInvalid": "Enter a valid email",
      "passwordMin": "Password must be at least 8 characters",
      "alreadyHasOwner": "This tenant already has an owner",
      "emailInUse": "This email is already in use",
      "notFound": "Owner not found",
      "forbidden": "Access denied",
      "generic": "Something went wrong"
    }
  }
}
```

- [ ] **Step 2: Rodar a verificação**

Run: o comando `node -e ...` do **Verify** acima.
Expected: `EN_I18N_OK`.

---

### Task 6: `src/i18n/locales/es.json` — chaves de tenants, owner e menu de plataforma

**Depends on:** [4, 5]

**Files:**
- Modify: `web/admin/src/i18n/locales/es.json`

**Verify:** em `web/admin`, `node -e "const fs=require('fs');const keys=(o,p='')=>Object.entries(o).flatMap(([k,v])=>v&&typeof v==='object'&&!Array.isArray(v)?keys(v,p+k+'.'):[p+k]);const files=['pt-BR','en','es'];const data=Object.fromEntries(files.map(f=>[f,JSON.parse(fs.readFileSync('src/i18n/locales/'+f+'.json','utf8'))]));const relevant=j=>keys(j).filter(k=>k.startsWith('tenants.')||k==='nav.tenants'||k==='nav.groups.platform').sort().join(',');const base=relevant(data['pt-BR']);for(const f of ['en','es']){if(relevant(data[f])!==base){console.error('i18n parity mismatch:',f);process.exit(1)}}if(!data['es'].tenants||data['es'].nav.tenants!=='Tenants'||data['es'].nav.groups.platform!=='Plataforma'){console.error('es nav/tenants missing');process.exit(1)}if(keys(data['es']).filter(k=>k.startsWith('tenants.')).length<60){console.error('es tenants keys incomplete');process.exit(1)}console.log('ES_I18N_OK')"` — esperado `ES_I18N_OK`.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/i18n/locales/es.json`.

**Interfaces:**
- Consumes: estrutura de chaves de `pt-BR.json`/`en.json` (Tasks 4 e 5).
- Produces: as mesmas chaves nos três idiomas, com paridade de estrutura em `tenants.*` e nas chaves de menu.

- [ ] **Step 1: Editar o arquivo (3 inserções)**

1. Em `"nav"` → `"groups"`: `"platform": "Plataforma"`.
2. Em `"nav"`: `"tenants": "Tenants"`.
3. No objeto raiz, adicione `"tenants"` (ex.: após `"sandboxAllowlist"`):

```json
"tenants": {
  "title": "Tenants",
  "subtitle": "Gestiona los tenants de la plataforma y sus owners.",
  "newTenant": "Nuevo tenant",
  "editTenant": "Editar tenant",
  "searchPlaceholder": "Buscar por nombre o slug",
  "filterByStatus": "Filtrar por estado",
  "filter": {
    "all": "Todos los estados",
    "active": "Activo",
    "inactive": "Inactivo",
    "cancelled": "Cancelado"
  },
  "columns": {
    "name": "Nombre",
    "slug": "Slug",
    "plan": "Plan",
    "status": "Estado",
    "createdAt": "Creado el",
    "actions": "Acciones"
  },
  "status": {
    "active": "Activo",
    "suspended": "Suspendido",
    "cancelled": "Cancelado"
  },
  "actions": {
    "edit": "Editar",
    "deactivate": "Desactivar",
    "reactivate": "Reactivar"
  },
  "deactivateTitle": "Desactivar tenant",
  "deactivateConfirm": "¿Desactivar el tenant \"{name}\"? Los usuarios perderán el acceso; no se elimina ningún dato.",
  "reactivateTitle": "Reactivar tenant",
  "reactivateConfirm": "¿Reactivar el tenant \"{name}\"?",
  "empty": "No se encontraron tenants",
  "emptyHint": "Crea el primer tenant para comenzar.",
  "loadError": "No se pudieron cargar los tenants.",
  "retry": "Reintentar",
  "accessDenied": "Acceso denegado",
  "accessDeniedDescription": "No tienes permiso para gestionar tenants.",
  "toast": {
    "created": "Tenant creado",
    "updated": "Tenant actualizado",
    "deactivated": "Tenant desactivado",
    "reactivated": "Tenant reactivado"
  },
  "form": {
    "name": "Nombre",
    "namePlaceholder": "Nombre de la empresa",
    "slug": "Slug",
    "slugPlaceholder": "nombre-de-la-empresa",
    "slugHint": "Letras minúsculas, números y guion",
    "slugImmutable": "El slug no se puede cambiar después de la creación",
    "status": "Estado",
    "settings": "Configuración",
    "settingsHint": "Pares clave/valor opcionales",
    "settingKey": "Clave",
    "settingValue": "Valor",
    "addSetting": "Agregar configuración",
    "removeSetting": "Eliminar",
    "save": "Guardar",
    "saving": "Guardando...",
    "errors": {
      "nameRequired": "El nombre es obligatorio",
      "slugInvalid": "Usa solo letras minúsculas, números y guion",
      "slugTaken": "Este slug ya está en uso",
      "notFound": "Tenant no encontrado",
      "forbidden": "Acceso denegado",
      "generic": "Algo salió mal"
    }
  },
  "owner": {
    "title": "Owner",
    "noOwner": "Este tenant aún no tiene owner",
    "createOwner": "Crear owner",
    "creating": "Creando...",
    "name": "Nombre del owner",
    "email": "Correo del owner",
    "password": "Contraseña inicial",
    "passwordHint": "Mínimo 8 caracteres",
    "resetPassword": "Restablecer contraseña",
    "resetPasswordTitle": "Restablecer contraseña del owner",
    "newPassword": "Nueva contraseña",
    "resetPasswordSuccess": "Contraseña del owner actualizada",
    "deactivate": "Desactivar",
    "reactivate": "Reactivar",
    "deactivateTitle": "Desactivar owner",
    "deactivateConfirm": "¿Desactivar el owner \"{name}\"?",
    "reactivateTitle": "Reactivar owner",
    "reactivateConfirm": "¿Reactivar el owner \"{name}\"?",
    "created": "Owner creado",
    "deactivated": "Owner desactivado",
    "reactivated": "Owner reactivado",
    "loadError": "No se pudo cargar el owner.",
    "statusActive": "Activo",
    "statusInactive": "Inactivo",
    "errors": {
      "nameRequired": "El nombre es obligatorio",
      "emailInvalid": "Ingresa un correo electrónico válido",
      "passwordMin": "La contraseña debe tener al menos 8 caracteres",
      "alreadyHasOwner": "Este tenant ya tiene un owner",
      "emailInUse": "Este correo electrónico ya está en uso",
      "notFound": "Owner no encontrado",
      "forbidden": "Acceso denegado",
      "generic": "Algo salió mal"
    }
  }
}
```

- [ ] **Step 2: Rodar a verificação**

Run: o comando `node -e ...` do **Verify** acima.
Expected: `ES_I18N_OK`.

---

## Phase 2: Cliente de API e baseline vermelho dos e2e

> **Execution:** non-blocking — level 2 of the dependency graph. 3 tasks, one subagent each, dispatched as they become available.

### Task 7: `src/lib/api.ts` — `tenantsApi` (tenants e owner)

**Depends on:** [2]

**Files:**
- Modify: `web/admin/src/lib/api.ts`

**Verify:** em `web/admin`, `npx tsc --noEmit` — esperado exit 0. Probe sem escrita: `node -e "const s=require('fs').readFileSync('src/lib/api.ts','utf8');for(const f of ['list','get','create','update','getOwner','createOwner','resetOwnerPassword','setOwnerStatus'])if(!s.includes(f+':'))process.exit(1);console.log('TENANTS_API_OK')"` — esperado `TENANTS_API_OK`.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/lib/api.ts`.

**Interfaces:**
- Consumes: `Tenant`, `TenantOwner`, `CreateTenantInput`, `UpdateTenantInput`, `CreateTenantOwnerInput` (Task 2); `api.getEnvelope`, `api.get`, `api.post`, `api.put` existentes.
- Produces: `tenantsApi` com `list(params: Record<string,string>) => Promise<ApiEnvelope<Tenant[]>>`, `get(id)`, `create(input)`, `update(id, input)`, `getOwner(tenantId)`, `createOwner(tenantId, input)`, `resetOwnerPassword(tenantId, password)`, `setOwnerStatus(tenantId, status)`.

- [ ] **Step 1: Registrar baseline**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0.

- [ ] **Step 2: Editar o arquivo**

No topo, após `import { getApiBaseUrl, WEBHOOK_BASE_URL } from './runtime-config'`, adicione:

```ts
import type {
  CreateTenantInput,
  CreateTenantOwnerInput,
  Tenant,
  TenantOwner,
  UpdateTenantInput,
} from '@/types'
```

Depois de `export const api = { ... }` (antes da linha `export { tokenStorage, ... }`), adicione:

```ts
/**
 * Platform tenant management (spec 02) and tenant owner provisioning (spec 05).
 * super_admin only; every route lives under /admin/tenants.
 */
export const tenantsApi = {
  list: (params: Record<string, string>) =>
    api.getEnvelope<Tenant[]>('/admin/tenants', params),
  get: (id: string) => api.get<Tenant>(`/admin/tenants/${id}`),
  create: (input: CreateTenantInput) => api.post<Tenant>('/admin/tenants', input),
  update: (id: string, input: UpdateTenantInput) =>
    api.put<Tenant>(`/admin/tenants/${id}`, input),
  getOwner: (tenantId: string) =>
    api.get<TenantOwner>(`/admin/tenants/${tenantId}/owner`),
  createOwner: (tenantId: string, input: CreateTenantOwnerInput) =>
    api.post<TenantOwner>(`/admin/tenants/${tenantId}/owner`, input),
  resetOwnerPassword: (tenantId: string, password: string) =>
    api.put<{ message?: string }>(`/admin/tenants/${tenantId}/owner/password`, { password }),
  setOwnerStatus: (tenantId: string, status: 'active' | 'inactive') =>
    api.put<TenantOwner>(`/admin/tenants/${tenantId}/owner/status`, { status }),
}
```

- [ ] **Step 3: Rodar a verificação**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0; depois o probe do **Verify** → `TENANTS_API_OK`.

---

### Task 8: `e2e/observability.spec.ts` — acessar como `super_admin` (baseline vermelho)

**Depends on:** [1]

**Files:**
- Modify: `web/admin/e2e/observability.spec.ts`

**Verify:** em `web/admin`, `npx playwright test e2e/observability.spec.ts --max-failures=1` — **esperado FALHAR (vermelho)**: o `super_admin` ainda é tratado como não-admin pelo `rbac.ts` atual e o `RoleGuard` mostra "Access denied" em vez da página "Observability". O teste vermelho é o entregável desta tarefa; ele fica verde na Task 12 (`rbac.ts`).

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/e2e/observability.spec.ts`.

**Interfaces:**
- Consumes: `setupSuperAdminAuth` (Task 1) e o mock `mockObservabilityEndpoints` já existente no spec.
- Produces: spec de observabilidade rodando como `super_admin` (papel exigido pela spec 06/01).

- [ ] **Step 1: Editar o arquivo**

Troque o import e o `beforeEach`:

```ts
// antes
import { setupAuth } from './helpers'
...
  test.beforeEach(async ({ page }) => {
    await setupAuth(page)
    await mockObservabilityEndpoints(page)
  })
```

```ts
// depois
import { setupSuperAdminAuth } from './helpers'
...
  test.beforeEach(async ({ page }) => {
    await setupSuperAdminAuth(page)
    await mockObservabilityEndpoints(page)
  })
```

Mantenha os três testes e os mocks como estão.

- [ ] **Step 2: Rodar o spec e registrar o vermelho**

Run: `cd web/admin; npx playwright test e2e/observability.spec.ts --max-failures=1`
Expected: **FAIL** — timeout esperando o texto `Observability` (página bloqueada pelo `RoleGuard` atual com "Access denied"). Registrar a saída como evidência do baseline vermelho.

---

### Task 9: `e2e/tenants.spec.ts` — listar, criar, editar, inativar/reativar (baseline vermelho)

**Depends on:** [1, 8] (a Task 8 serializa os specs Playwright no mesmo dev server/porta 3000 do worktree compartilhado)

**Files:**
- Create: `web/admin/e2e/tenants.spec.ts`

**Verify:** em `web/admin`, `npx playwright test e2e/tenants.spec.ts --max-failures=1` — **esperado FALHAR (vermelho)**: a rota `/tenants` ainda não existe (404), então o heading "Tenants" não aparece. O teste vermelho é o entregável desta tarefa; fica verde na Task 20 (`tenants/page.tsx`).

**Commit (controller only):** O implementador deixa o arquivo sem commit; o controlador commita somente `web/admin/e2e/tenants.spec.ts`.

**Interfaces:**
- Consumes: `setupSuperAdminAuth`, `makeTenant`, `mockTenantsBackend` (Task 1). Os seletores usam os textos de `en.json` (Tasks 5) e os ids `#tenant-name`, `#tenant-slug` e os aria-labels `Key`/`Value`/`Filter by status` definidos nas Tasks 14/20.
- Produces: cobertura e2e de R2/R3 e dos estados vazio/erro/403.

- [ ] **Step 1: Escrever o arquivo completo**

```ts
import { test, expect } from '@playwright/test'
import { setupSuperAdminAuth, makeTenant, mockTenantsBackend } from './helpers'

test.describe('Tenants management', () => {
  test.beforeEach(async ({ page }) => {
    await setupSuperAdminAuth(page)
  })

  test('lists tenants with pagination, status filter and search', async ({ page }) => {
    const tenants = Array.from({ length: 20 }, (_, i) =>
      makeTenant({
        id: `t-${i + 1}`,
        name: `Tenant ${String(i + 1).padStart(2, '0')}`,
        slug: `tenant-${String(i + 1).padStart(2, '0')}`,
      })
    )
    tenants.push(
      makeTenant({ id: 't-21', name: 'Zeta Suspended', slug: 'zeta-suspended', status: 'suspended' })
    )
    const backend = await mockTenantsBackend(page, { tenants })

    await page.goto('/tenants')
    await expect(page.getByRole('heading', { name: 'Tenants' })).toBeVisible({ timeout: 15000 })
    await expect(page.getByRole('cell', { name: 'Tenant 01' })).toBeVisible()
    await expect(page.getByRole('columnheader', { name: 'Name' })).toBeVisible()

    await page.getByRole('button', { name: 'Next' }).click()
    await expect(page.getByRole('cell', { name: 'Zeta Suspended' })).toBeVisible()
    expect(backend.requests.some((r) => r.method === 'GET' && r.query.page === '2')).toBe(true)

    await page.getByRole('combobox', { name: 'Filter by status' }).click()
    await page.getByRole('option', { name: 'Inactive' }).click()
    await expect
      .poll(() =>
        backend.requests.some(
          (r) => r.method === 'GET' && r.query.status === 'suspended' && r.query.page === '1'
        )
      )
      .toBe(true)
    await expect(page.getByRole('cell', { name: 'Zeta Suspended' })).toBeVisible()

    await page.getByPlaceholder('Search by name or slug').fill('zeta-suspended')
    await page.getByPlaceholder('Search by name or slug').press('Enter')
    await expect
      .poll(() =>
        backend.requests.some(
          (r) =>
            r.method === 'GET' &&
            r.query.q === 'zeta-suspended' &&
            r.query.status === 'suspended' &&
            r.query.page === '1'
        )
      )
      .toBe(true)

    await page.getByRole('combobox', { name: 'Filter by status' }).click()
    await page.getByRole('option', { name: 'All statuses' }).click()
    await page.getByPlaceholder('Search by name or slug').fill('Tenant 01')
    await page.getByPlaceholder('Search by name or slug').press('Enter')
    await expect
      .poll(() =>
        backend.requests.some(
          (r) =>
            r.method === 'GET' &&
            r.query.q === 'Tenant 01' &&
            !r.query.status &&
            r.query.page === '1'
        )
      )
      .toBe(true)
    await expect(page.getByRole('cell', { name: 'Tenant 01' })).toBeVisible()
  })

  test('shows empty, error and forbidden states', async ({ page }) => {
    const backend = await mockTenantsBackend(page, { tenants: [] })
    backend.listError = { status: 500, message: 'boom' }
    await page.goto('/tenants')
    await expect(page.getByText('Could not load tenants.')).toBeVisible({ timeout: 15000 })

    backend.listError = null
    await page.getByRole('button', { name: 'Retry' }).click()
    await expect(page.getByText('No tenants found')).toBeVisible()

    backend.listError = { status: 403, message: 'Forbidden' }
    await page.getByRole('button', { name: 'Refresh' }).click()
    await expect(page.getByText('Access denied', { exact: true })).toBeVisible()
  })

  test('creates a tenant, highlights slug conflict and shows 400 errors', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [makeTenant({ id: 't-1', name: 'Existing', slug: 'taken' })],
    })
    await page.goto('/tenants')
    await expect(page.getByRole('cell', { name: 'Existing' })).toBeVisible({ timeout: 15000 })

    await page.getByRole('button', { name: 'New tenant' }).click()
    const dialog = page.getByRole('dialog', { name: 'New tenant' })
    await expect(dialog).toBeVisible()
    await dialog.locator('#tenant-name').fill('Empresa Nova')
    await dialog.locator('#tenant-slug').fill('taken')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog.getByText('This slug is already in use')).toBeVisible()
    expect(backend.tenants).toHaveLength(1)

    await dialog.locator('#tenant-name').fill('a'.repeat(256))
    await dialog.locator('#tenant-slug').fill('empresa-nova')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog.getByText('name is too long')).toBeVisible()

    await dialog.locator('#tenant-name').fill('Empresa Nova')
    await dialog.getByRole('button', { name: 'Add setting' }).click()
    await dialog.getByLabel('Key').fill('tier')
    await dialog.getByLabel('Value').fill('gold')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toBeHidden()

    const post = backend.requests
      .filter((r) => r.method === 'POST' && r.path === '/admin/tenants')
      .pop()
    expect(post?.body).toEqual({
      name: 'Empresa Nova',
      slug: 'empresa-nova',
      settings: { tier: 'gold' },
    })
    const created = backend.tenants.find((t) => t.slug === 'empresa-nova')
    expect(created?.plan).toBe('free')
    expect(created?.status).toBe('active')
    await expect(page.getByRole('cell', { name: 'Empresa Nova' })).toBeVisible()
  })

  test('edits name, status and settings without sending the slug', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [
        makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme', settings: { region: 'br' } }),
      ],
    })
    await page.goto('/tenants')
    const row = page.getByRole('row').filter({ hasText: 'Acme Corp' })
    await expect(row).toBeVisible({ timeout: 15000 })
    await row.getByRole('button', { name: 'Edit' }).click()

    const dialog = page.getByRole('dialog', { name: 'Edit tenant' })
    await expect(dialog.locator('#tenant-slug')).toHaveValue('acme')
    await expect(dialog.locator('#tenant-slug')).toBeDisabled()
    await dialog.locator('#tenant-name').fill('Acme Renamed')
    await dialog.getByRole('combobox').click()
    await page.getByRole('option', { name: 'Suspended', exact: true }).click()
    await dialog.getByLabel('Value').fill('us')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toBeHidden()

    const put = backend.requests.filter((r) => r.method === 'PUT').pop()
    expect(put?.path).toBe('/admin/tenants/t-1')
    expect(put?.body).toEqual({
      name: 'Acme Renamed',
      status: 'suspended',
      settings: { region: 'us' },
    })
    await expect(
      page.getByRole('row').filter({ hasText: 'Acme Renamed' }).getByText('Suspended')
    ).toBeVisible()
  })

  test('edits only the changed fields', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [
        makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme', settings: { region: 'br' } }),
      ],
    })
    await page.goto('/tenants')
    const row = page.getByRole('row').filter({ hasText: 'Acme Corp' })
    await expect(row).toBeVisible({ timeout: 15000 })
    await row.getByRole('button', { name: 'Edit' }).click()

    const dialog = page.getByRole('dialog', { name: 'Edit tenant' })
    await dialog.locator('#tenant-name').fill('Acme 2')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toBeHidden()

    const put = backend.requests.filter((r) => r.method === 'PUT').pop()
    expect(put?.body).toEqual({ name: 'Acme 2' })
  })

  test('inactivates and reactivates a tenant after confirmation', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme', status: 'active' })],
    })
    await page.goto('/tenants')
    const row = page.getByRole('row').filter({ hasText: 'Acme Corp' })
    await expect(row).toBeVisible({ timeout: 15000 })

    await row.getByRole('button', { name: 'Deactivate' }).click()
    const offDialog = page.getByRole('alertdialog')
    await expect(offDialog.getByText('Deactivate tenant', { exact: true })).toBeVisible()
    await offDialog.getByRole('button', { name: 'Deactivate' }).click()
    await expect(offDialog).toBeHidden()
    await expect(row.getByText('Suspended', { exact: true })).toBeVisible()
    expect(backend.requests.filter((r) => r.method === 'PUT').pop()?.body).toEqual({
      status: 'suspended',
    })

    await row.getByRole('button', { name: 'Reactivate' }).click()
    const onDialog = page.getByRole('alertdialog')
    await expect(onDialog.getByText('Reactivate tenant', { exact: true })).toBeVisible()
    await onDialog.getByRole('button', { name: 'Reactivate' }).click()
    await expect(onDialog).toBeHidden()
    await expect(row.getByText('Active', { exact: true })).toBeVisible()
    expect(backend.requests.filter((r) => r.method === 'PUT').pop()?.body).toEqual({
      status: 'active',
    })
  })
})
```

- [ ] **Step 2: Rodar o spec e registrar o vermelho**

Run: `cd web/admin; npx playwright test e2e/tenants.spec.ts --max-failures=1`
Expected: **FAIL** — a rota `/tenants` não existe ainda (404); timeout esperando o heading "Tenants". Registrar a saída como baseline vermelho.

---

### Task 10: `e2e/tenants-owner.spec.ts` — gestão do owner (baseline vermelho)

**Depends on:** [1, 9] (serializa o Playwright no dev server/porta 3000 compartilhados)

**Files:**
- Create: `web/admin/e2e/tenants-owner.spec.ts`

**Verify:** em `web/admin`, `npx playwright test e2e/tenants-owner.spec.ts --max-failures=1` — **esperado FALHAR (vermelho)**: rota `/tenants` inexistente. O vermelho é o entregável; fica verde na Task 20 (com `owner-section.tsx` da Task 13 e `tenant-form-dialog.tsx` da Task 14).

**Commit (controller only):** O implementador deixa o arquivo sem commit; o controlador commita somente `web/admin/e2e/tenants-owner.spec.ts`.

**Interfaces:**
- Consumes: `setupSuperAdminAuth`, `makeTenant`, `makeOwner`, `mockTenantsBackend` (Task 1); ids `#owner-name`, `#owner-email`, `#owner-password`, `#owner-new-password` e a região acessível `Owner` da Task 13; textos de `en.json` (Task 5).
- Produces: cobertura e2e de R4.

- [ ] **Step 1: Escrever o arquivo completo**

```ts
import { test, expect, type Page } from '@playwright/test'
import { setupSuperAdminAuth, makeTenant, makeOwner, mockTenantsBackend } from './helpers'

async function openEditDialog(page: Page) {
  await page.goto('/tenants')
  await expect(page.getByRole('heading', { name: 'Tenants' })).toBeVisible({ timeout: 15000 })
  await page
    .getByRole('row')
    .filter({ hasText: 'Acme Corp' })
    .getByRole('button', { name: 'Edit' })
    .click()
  const dialog = page.getByRole('dialog', { name: 'Edit tenant' })
  await expect(dialog).toBeVisible()
  return dialog
}

test.describe('Tenant owner management', () => {
  test.beforeEach(async ({ page }) => {
    await setupSuperAdminAuth(page)
  })

  test('creates the tenant owner when none exists', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme' })],
    })

    const dialog = await openEditDialog(page)
    const ownerSection = dialog.getByRole('region', { name: 'Owner' })
    await expect(ownerSection.getByText('This tenant has no owner yet')).toBeVisible()

    await ownerSection.locator('#owner-name').fill('Dona Maria')
    await ownerSection.locator('#owner-email').fill('maria@empresa.com')
    await ownerSection.locator('#owner-password').fill('short')
    await ownerSection.getByRole('button', { name: 'Create owner' }).click()
    await expect(ownerSection.getByText('Password must be at least 8 characters')).toBeVisible()
    expect(
      backend.requests.some(
        (r) => r.method === 'POST' && r.path === '/admin/tenants/t-1/owner'
      )
    ).toBe(false)

    await ownerSection.locator('#owner-password').fill('senha-inicial')
    await ownerSection.getByRole('button', { name: 'Create owner' }).click()
    await expect(ownerSection.getByText('maria@empresa.com')).toBeVisible()
    await expect(ownerSection.getByText('Dona Maria')).toBeVisible()
    await expect(ownerSection.getByText('Active', { exact: true })).toBeVisible()

    const post = backend.requests
      .filter((r) => r.method === 'POST' && r.path === '/admin/tenants/t-1/owner')
      .pop()
    expect(post?.body).toEqual({
      name: 'Dona Maria',
      email: 'maria@empresa.com',
      password: 'senha-inicial',
    })
    await expect(ownerSection.locator('#owner-password')).toHaveCount(0)
    await expect(page.getByText('senha-inicial')).toHaveCount(0)
  })

  test('shows a conflict when the owner email is already in use', async ({ page }) => {
    await mockTenantsBackend(page, {
      tenants: [
        makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme' }),
        makeTenant({ id: 't-2', name: 'Beta LLC', slug: 'beta-llc' }),
      ],
      owners: {
        't-2': makeOwner({ tenant_id: 't-2', name: 'Dona Maria', email: 'maria@empresa.com' }),
      },
    })

    const dialog = await openEditDialog(page)
    const ownerSection = dialog.getByRole('region', { name: 'Owner' })
    await ownerSection.locator('#owner-name').fill('Outro Owner')
    await ownerSection.locator('#owner-email').fill('maria@empresa.com')
    await ownerSection.locator('#owner-password').fill('senha-inicial')
    await ownerSection.getByRole('button', { name: 'Create owner' }).click()

    await expect(ownerSection.getByText('This email is already in use')).toBeVisible()
  })

  test('shows a conflict when the tenant already has an owner on the server', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme' })],
    })

    const dialog = await openEditDialog(page)
    const ownerSection = dialog.getByRole('region', { name: 'Owner' })
    await expect(ownerSection.getByText('This tenant has no owner yet')).toBeVisible()
    backend.owners['t-1'] = makeOwner({
      tenant_id: 't-1',
      name: 'Dona Maria',
      email: 'maria@empresa.com',
    })

    await ownerSection.locator('#owner-name').fill('Outra Pessoa')
    await ownerSection.locator('#owner-email').fill('outra@empresa.com')
    await ownerSection.locator('#owner-password').fill('senha-inicial')
    await ownerSection.getByRole('button', { name: 'Create owner' }).click()

    await expect(ownerSection.getByText('This tenant already has an owner')).toBeVisible()
  })

  test('resets the owner password', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme' })],
      owners: {
        't-1': makeOwner({ tenant_id: 't-1', name: 'Dona Maria', email: 'maria@empresa.com' }),
      },
    })

    const dialog = await openEditDialog(page)
    const ownerSection = dialog.getByRole('region', { name: 'Owner' })
    await expect(ownerSection.getByText('maria@empresa.com')).toBeVisible()
    await ownerSection.getByRole('button', { name: 'Reset password' }).click()

    const resetDialog = page.getByRole('dialog', { name: 'Reset owner password' })
    await expect(resetDialog).toBeVisible()
    await resetDialog.locator('#owner-new-password').fill('abc')
    await resetDialog.getByRole('button', { name: 'Reset password' }).click()
    await expect(resetDialog.getByText('Password must be at least 8 characters')).toBeVisible()
    expect(
      backend.requests.some((r) => r.method === 'PUT' && r.path.endsWith('/owner/password'))
    ).toBe(false)

    await resetDialog.locator('#owner-new-password').fill('nova-senha-1')
    await resetDialog.getByRole('button', { name: 'Reset password' }).click()
    await expect(resetDialog).toBeHidden()

    const put = backend.requests
      .filter((r) => r.method === 'PUT' && r.path.endsWith('/owner/password'))
      .pop()
    expect(put?.body).toEqual({ password: 'nova-senha-1' })
    await expect(page.getByText('nova-senha-1')).toHaveCount(0)
    await expect(ownerSection.locator('#owner-new-password')).toHaveCount(0)
  })

  test('deactivates and reactivates the owner with confirmation', async ({ page }) => {
    const backend = await mockTenantsBackend(page, {
      tenants: [makeTenant({ id: 't-1', name: 'Acme Corp', slug: 'acme' })],
      owners: {
        't-1': makeOwner({ tenant_id: 't-1', name: 'Dona Maria', email: 'maria@empresa.com' }),
      },
    })

    const dialog = await openEditDialog(page)
    const ownerSection = dialog.getByRole('region', { name: 'Owner' })
    await expect(ownerSection.getByText('Active', { exact: true })).toBeVisible()

    await ownerSection.getByRole('button', { name: 'Deactivate' }).click()
    const confirmOff = page.getByRole('alertdialog')
    await expect(confirmOff.getByText('Deactivate owner', { exact: true })).toBeVisible()
    await confirmOff.getByRole('button', { name: 'Deactivate' }).click()
    await expect(confirmOff).toBeHidden()
    await expect(ownerSection.getByText('Inactive', { exact: true })).toBeVisible()

    await ownerSection.getByRole('button', { name: 'Reactivate' }).click()
    const confirmOn = page.getByRole('alertdialog')
    await expect(confirmOn.getByText('Reactivate owner', { exact: true })).toBeVisible()
    await confirmOn.getByRole('button', { name: 'Reactivate' }).click()
    await expect(confirmOn).toBeHidden()
    await expect(ownerSection.getByText('Active', { exact: true })).toBeVisible()

    const statusPuts = backend.requests
      .filter((r) => r.method === 'PUT' && r.path.endsWith('/owner/status'))
      .map((r) => r.body)
    expect(statusPuts).toEqual([{ status: 'inactive' }, { status: 'active' }])
  })
})
```

- [ ] **Step 2: Rodar o spec e registrar o vermelho**

Run: `cd web/admin; npx playwright test e2e/tenants-owner.spec.ts --max-failures=1`
Expected: **FAIL** — rota `/tenants` inexistente (404). Registrar a saída como baseline vermelho.

---

### Task 11: `e2e/tenants-gating.spec.ts` — gating menu/rota dos dois lados + espião de API (baseline vermelho)

**Depends on:** [1, 10] (serializa o Playwright no dev server/porta 3000 compartilhados)

**Files:**
- Create: `web/admin/e2e/tenants-gating.spec.ts`

**Verify:** em `web/admin`, `npx playwright test e2e/tenants-gating.spec.ts --max-failures=1` — **esperado FALHAR (vermelho)**: a rota `/tenants` ainda não existe (Task 20 depende desta tarefa), então o menu/redirect/gating não podem passar. O vermelho é o entregável; fica verde na Task 20.

**Commit (controller only):** O implementador deixa o arquivo sem commit; o controlador commita somente `web/admin/e2e/tenants-gating.spec.ts`.

**Interfaces:**
- Consumes: `setupAuth`, `setupAgentAuth`, `setupSuperAdminAuth`, `mockEmptyEndpoints`, `mockTenantsBackend` (Task 1); textos `en.json` (Tasks 5); rotas `/tenants`, `/observability`, `/contacts` e `/login` (Tasks 12, 15–20).
- Produces: cobertura e2e dos dois lados do gating de menu e rota para `super_admin`, `admin`/`owner` de tenant, `agent` e `supervisor`, incluindo "nenhuma chamada de API de plataforma quando negado" e "nenhuma chamada de API de tenant para o `super_admin`" via espião de requisições.

- [ ] **Step 1: Escrever o arquivo completo**

```ts
import { test, expect, type Page } from '@playwright/test'
import {
  setupAgentAuth,
  setupAuth,
  setupSuperAdminAuth,
  mockEmptyEndpoints,
  mockTenantsBackend,
} from './helpers'

const TENANT_API_RE =
  /\/api\/v1\/(conversations|channels|contacts|bots|flows|dashboard|users|tenant|stats)(\/|\?|$)/
const PLATFORM_API_RE = /\/api\/v1\/(admin\/tenants|observability)(\/|\?|$)/

function spyRequests(page: Page, pattern: RegExp): string[] {
  const hits: string[] = []
  page.on('request', (req) => {
    if (pattern.test(req.url())) hits.push(req.url())
  })
  return hits
}

async function mockObservability(page: Page) {
  await page.route('**/api/v1/observability/**', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ success: true, data: {} }),
    })
  })
}

test.describe('Platform gating (super_admin vs tenant roles)', () => {
  test('super_admin sees only platform navigation', async ({ page }) => {
    await setupSuperAdminAuth(page)
    await mockTenantsBackend(page, { tenants: [] })
    const tenantCalls = spyRequests(page, TENANT_API_RE)

    await page.goto('/tenants')
    await expect(page.getByRole('heading', { name: 'Tenants' })).toBeVisible({ timeout: 15000 })
    await expect(page.getByText('Super Admin', { exact: true })).toBeVisible()
    await expect(page.getByText('superadmin@platform.local', { exact: true })).toBeVisible()
    await expect(page.getByRole('link', { name: 'Tenants' })).toBeVisible()
    await expect(page.getByRole('link', { name: 'Observability' })).toBeVisible()
    await expect(page.getByRole('link', { name: 'Conversations' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'Channels' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'Bots' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'Contacts' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'Settings' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'Team' })).toHaveCount(0)
    expect(tenantCalls).toEqual([])
  })

  test('super_admin opening a tenant route is redirected to /tenants with no tenant API calls', async ({ page }) => {
    await setupSuperAdminAuth(page)
    await mockTenantsBackend(page, { tenants: [] })
    const tenantCalls = spyRequests(page, TENANT_API_RE)

    await page.goto('/conversations')
    await expect(page).toHaveURL(/\/tenants$/, { timeout: 15000 })
    await expect(page.getByRole('heading', { name: 'Tenants' })).toBeVisible({ timeout: 15000 })
    expect(tenantCalls).toEqual([])
  })

  test('super_admin login lands on /tenants', async ({ page }) => {
    await page.context().addCookies([
      { name: 'locale', value: 'en', domain: 'localhost', path: '/' },
    ])
    await page.addInitScript(() => {
      localStorage.removeItem('access_token')
      localStorage.removeItem('refresh_token')
      localStorage.removeItem('auth-storage')
    })
    await page.route('**/api/v1/auth/login', async (route) => {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          success: true,
          data: {
            user: {
              id: 'super-admin-1',
              tenant_id: '',
              email: 'superadmin@platform.local',
              name: 'Super Admin',
              role: 'super_admin',
              status: 'active',
            },
          },
        }),
      })
    })
    await mockTenantsBackend(page, { tenants: [] })

    await page.goto('/login')
    await page.fill('input[type="email"]', 'superadmin@platform.local')
    await page.fill('input[type="password"]', 'super-secret')
    await page.click('button[type="submit"]')
    await expect(page).toHaveURL(/\/tenants$/, { timeout: 15000 })
    await expect(page.getByRole('heading', { name: 'Tenants' })).toBeVisible({ timeout: 15000 })
  })

  for (const role of ['admin', 'owner'] as const) {
    test(`tenant ${role} has no platform navigation and is denied platform routes without API calls`, async ({ page }) => {
      await setupAuth(page, role)
      await mockEmptyEndpoints(page)
      const platformCalls = spyRequests(page, PLATFORM_API_RE)

      await page.goto('/contacts')
      await expect(page.getByRole('link', { name: 'Conversations' })).toBeVisible({ timeout: 15000 })
      await expect(page.getByRole('link', { name: 'Channels' })).toBeVisible()
      await expect(page.getByRole('link', { name: 'Team' })).toBeVisible()
      await expect(page.getByRole('link', { name: 'Tenants' })).toHaveCount(0)
      await expect(page.getByRole('link', { name: 'Observability' })).toHaveCount(0)

      await page.goto('/tenants')
      await expect(page.getByText('Access denied', { exact: true })).toBeVisible({ timeout: 15000 })
      await page.goto('/observability')
      await expect(page.getByText('Access denied', { exact: true })).toBeVisible({ timeout: 15000 })
      expect(platformCalls).toEqual([])
    })
  }

  test('agent remains denied platform routes without platform API calls', async ({ page }) => {
    await setupAgentAuth(page)
    await mockEmptyEndpoints(page)
    const platformCalls = spyRequests(page, PLATFORM_API_RE)

    await page.goto('/tenants')
    await expect(page.getByText('Access denied', { exact: true })).toBeVisible({ timeout: 15000 })
    await page.goto('/observability')
    await expect(page.getByText('Access denied', { exact: true })).toBeVisible({ timeout: 15000 })
    expect(platformCalls).toEqual([])
  })

  test('supervisor remains denied /observability without platform API calls', async ({ page }) => {
    await setupAuth(page, 'supervisor')
    const platformCalls = spyRequests(page, PLATFORM_API_RE)

    await page.goto('/observability')
    await expect(page.getByText('Access denied', { exact: true })).toBeVisible({ timeout: 15000 })
    expect(platformCalls).toEqual([])
  })

  test('super_admin on /observability does not call tenant APIs', async ({ page }) => {
    await setupSuperAdminAuth(page)
    await mockObservability(page)
    const tenantCalls = spyRequests(page, TENANT_API_RE)

    await page.goto('/observability')
    await expect(page.getByText('Observability').first()).toBeVisible({ timeout: 15000 })
    await expect(page.getByRole('tab', { name: /Logs/i })).toBeVisible()
    expect(tenantCalls).toEqual([])
  })
})
```

- [ ] **Step 2: Rodar o spec e registrar o vermelho**

Run: `cd web/admin; npx playwright test e2e/tenants-gating.spec.ts --max-failures=1`
Expected: **FAIL** — rota `/tenants` inexistente (404). Registrar a saída como baseline vermelho.

---

## Phase 3: RBAC, seção de owner e especificação de tipos/fixtures

> **Execution:** non-blocking — level 3 of the dependency graph. 3 tasks, one subagent each, dispatched as they become available.

### Task 12: `src/lib/rbac.ts` — `super_admin`, rotas de plataforma e regras de acesso

**Depends on:** [8] (teste vermelho de `observability.spec.ts` que esta tarefa faz passar)

**Files:**
- Modify: `web/admin/src/lib/rbac.ts`

**Verify:** em `web/admin`, `npx tsc --noEmit` — exit 0; e probe Node sem escrita:
`node --input-type=module -e "import assert from 'node:assert'; import { canAccessRoute, isSuperAdmin, isPlatformOnlyRoute } from './src/lib/rbac.ts'; assert.equal(isSuperAdmin('super_admin'), true); assert.equal(isPlatformOnlyRoute('/observability/sub'), true); assert.equal(canAccessRoute('/tenants','super_admin'), true); assert.equal(canAccessRoute('/observability','super_admin'), true); assert.equal(canAccessRoute('/conversations','super_admin'), false); assert.equal(canAccessRoute('/dashboard','super_admin'), false); assert.equal(canAccessRoute('/tenants','admin'), false); assert.equal(canAccessRoute('/observability','owner'), false); assert.equal(canAccessRoute('/users','admin'), true); assert.equal(canAccessRoute('/users','agent'), false); assert.equal(canAccessRoute('/conversations','agent'), true); console.log('RBAC_PROBE_OK')"` — esperado `RBAC_PROBE_OK`. (O `observability.spec.ts` da Task 8 fica verde a partir desta tarefa; a prova verde em Playwright é executada na Task 20 e no gate.)

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/lib/rbac.ts`.

**Interfaces:**
- Consumes: nada (arquivo autocontido).
- Produces: `Role` com `'super_admin'`; `isSuperAdmin(role)`; `PLATFORM_ONLY_ROUTES = ['/tenants','/observability'] as const`; `isPlatformOnlyRoute(pathname)`; `ADMIN_ONLY_ROUTES` sem `/observability`; `canAccessRoute(pathname, role)` com a semântica: rota de plataforma só `super_admin`; `super_admin` nunca acessa rota não-plataforma; rota admin-only exige `isAdmin`; resto liberado.

- [ ] **Step 1: Registrar baseline vermelho**

Run: `cd web/admin; npx tsc --noEmit` (baseline verde de tipos) e (se quiser registrar) `npx playwright test e2e/observability.spec.ts --max-failures=1` — **FAIL** (o papel `super_admin` ainda é negado em `/observability`).

- [ ] **Step 2: Substituir o conteúdo do arquivo por**

```ts
/**
 * Frontend RBAC helpers — mirror the backend's role gating so the UI does not
 * surface features the API will reject with 403.
 *
 * Source of truth is the backend: routes guarded by RequireRole("admin","owner")
 * are admin-only (users/team, roles, audit logs, sandbox allowlist). Routes
 * guarded by RequireRole("super_admin") are platform-only (tenants,
 * observability) and closed to every tenant role; the platform role has no
 * tenant and cannot access tenant routes either. Keep this list in sync with
 * cmd/server/main.go.
 */

export type Role = 'super_admin' | 'owner' | 'admin' | 'supervisor' | 'agent' | string

const ADMIN_ROLES = new Set(['owner', 'admin'])

/** Roles that may manage users, roles, audit logs, etc. */
export function isAdmin(role: Role | undefined | null): boolean {
  return !!role && ADMIN_ROLES.has(role)
}

/** Platform role (no tenant): manages tenants and platform observability. */
export function isSuperAdmin(role: Role | undefined | null): boolean {
  return role === 'super_admin'
}

/**
 * Dashboard routes that require an admin/owner role. A non-admin reaching one
 * of these (by typing the URL) should see an access-denied screen rather than
 * a wall of 403s.
 */
export const ADMIN_ONLY_ROUTES = [
  '/users',
  '/roles',
  '/audit-logs',
  '/sandbox-allowlist',
] as const

/** Routes that require super_admin; tenant roles are denied without API calls. */
export const PLATFORM_ONLY_ROUTES = ['/tenants', '/observability'] as const

export function isAdminOnlyRoute(pathname: string): boolean {
  return ADMIN_ONLY_ROUTES.some(
    (route) => pathname === route || pathname.startsWith(`${route}/`)
  )
}

export function isPlatformOnlyRoute(pathname: string): boolean {
  return PLATFORM_ONLY_ROUTES.some(
    (route) => pathname === route || pathname.startsWith(`${route}/`)
  )
}

export function canAccessRoute(pathname: string, role: Role | undefined | null): boolean {
  if (isPlatformOnlyRoute(pathname)) return isSuperAdmin(role)
  if (isSuperAdmin(role)) return false
  if (isAdminOnlyRoute(pathname)) return isAdmin(role)
  return true
}
```

- [ ] **Step 3: Rodar as verificações**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0.

Run: `cd web/admin; npx playwright test e2e/observability.spec.ts`
Expected: PASS (o teste vermelho da Task 8 fica verde com o RBAC novo). (Se o dev server do Playwright estiver ocupado/instável, registrar o resultado e repetir no gate; o probe Node do **Verify** é a verificação determinística desta tarefa.)

---

### Task 13: `tenants/components/owner-section.tsx` — seção Owner (criar, redefinir senha, desativar/reativar)

**Depends on:** [2, 3, 4, 5, 6, 7] (tipos, `queryKeys.tenants.owner`, chaves i18n `tenants.owner.*`, `tenantsApi`)

**Files:**
- Create: `web/admin/src/app/(dashboard)/tenants/components/owner-section.tsx`

**Verify:** em `web/admin`, `npx tsc --noEmit` — esperado exit 0. (Cobertura funcional em `e2e/tenants-owner.spec.ts`, escrito como vermelho na Task 10 e executado verde na Task 20.)

**Commit (controller only):** O implementador deixa o arquivo sem commit; o controlador commita somente o arquivo criado.

**Interfaces:**
- Consumes: `tenantsApi.getOwner/createOwner/resetOwnerPassword/setOwnerStatus` e `ApiError` (Task 7); `queryKeys.tenants.owner(tenantId)` e `queryKeys.tenants.lists()` (Task 3); `TenantOwner`/`CreateTenantOwnerInput` (Task 2); chaves `tenants.owner.*` (Tasks 4–6).
- Produces: componente exportado `OwnerSection({ tenantId }: { tenantId: string })`: região `<section aria-label="Owner">`; `GET` owner com `retry: false` e `skipGlobalError`; em 404 mostra `<p>Tenant has no owner…</p>` + formulário (`#owner-name`, `#owner-email`, `#owner-password`, botão `Create owner`); com owner mostra nome/e-mail/badge de status e botões `Reset password` (dialog `Reset owner password`, `#owner-new-password`, botão de submit com nome `Reset password`) e `Deactivate`/`Reactivate` (AlertDialog de confirmação). Não usa `<form>` aninhado no formulário do tenant (o componente fica fora do `<form>` do dialog; seus forms são próprios).

- [ ] **Step 1: Criar o arquivo com o conteúdo**

```tsx
'use client'

import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslations } from 'next-intl'
import { KeyRound, UserCheck, UserPlus, UserX } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { toastError, toastSuccess } from '@/hooks/use-toast'
import { ApiError, tenantsApi } from '@/lib/api'
import { queryKeys } from '@/lib/query'
import type { CreateTenantOwnerInput } from '@/types'

function ownerErrorMessage(error: unknown, t: (key: string) => string): string {
  if (error instanceof ApiError) {
    if (error.status === 404) return t('errors.notFound')
    if (error.status === 403) return t('errors.forbidden')
    if (error.status === 409) {
      const message = error.message.toLowerCase()
      if (message.includes('already has an owner')) return t('errors.alreadyHasOwner')
      return t('errors.emailInUse')
    }
  }
  return error instanceof Error ? error.message : t('errors.generic')
}

export function OwnerSection({ tenantId }: { tenantId: string }) {
  const t = useTranslations('tenants.owner')
  const tCommon = useTranslations('common')
  const queryClient = useQueryClient()

  const [name, setName] = useState('')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [formError, setFormError] = useState('')
  const [resetOpen, setResetOpen] = useState(false)
  const [newPassword, setNewPassword] = useState('')
  const [resetError, setResetError] = useState('')
  const [confirmStatusOpen, setConfirmStatusOpen] = useState(false)

  const ownerKey = queryKeys.tenants.owner(tenantId)
  const { data: owner, isLoading, isError, error } = useQuery({
    queryKey: ownerKey,
    queryFn: () => tenantsApi.getOwner(tenantId),
    retry: false,
    meta: { skipGlobalError: true },
  })

  const ownerMissing = isError && error instanceof ApiError && error.status === 404

  const createMutation = useMutation({
    mutationFn: (input: CreateTenantOwnerInput) => tenantsApi.createOwner(tenantId, input),
    onSuccess: () => {
      toastSuccess(tCommon('success'), t('created'))
      setName('')
      setEmail('')
      setPassword('')
      setFormError('')
      queryClient.invalidateQueries({ queryKey: ownerKey })
      queryClient.invalidateQueries({ queryKey: queryKeys.tenants.lists() })
    },
    onError: (err) => {
      const message = ownerErrorMessage(err, t)
      setFormError(message)
      toastError(tCommon('error'), message)
    },
    meta: { skipGlobalError: true },
  })

  const resetMutation = useMutation({
    mutationFn: (pwd: string) => tenantsApi.resetOwnerPassword(tenantId, pwd),
    onSuccess: () => {
      toastSuccess(tCommon('success'), t('resetPasswordSuccess'))
      setResetOpen(false)
      setNewPassword('')
      setResetError('')
    },
    onError: (err) => {
      const message = ownerErrorMessage(err, t)
      setResetError(message)
      toastError(tCommon('error'), message)
    },
    meta: { skipGlobalError: true },
  })

  const statusMutation = useMutation({
    mutationFn: (status: 'active' | 'inactive') => tenantsApi.setOwnerStatus(tenantId, status),
    onSuccess: (updated, status) => {
      toastSuccess(tCommon('success'), status === 'active' ? t('reactivated') : t('deactivated'))
      setConfirmStatusOpen(false)
      queryClient.setQueryData(ownerKey, updated)
    },
    onError: (err) => {
      const message = ownerErrorMessage(err, t)
      toastError(tCommon('error'), message)
      setConfirmStatusOpen(false)
    },
    meta: { skipGlobalError: true },
  })

  if (isLoading) return <Skeleton className="h-24 w-full" />

  if (isError && !ownerMissing) {
    return (
      <section aria-label={t('title')} className="space-y-3 border-t pt-4">
        <h3 className="text-sm font-semibold">{t('title')}</h3>
        <p className="text-sm text-destructive">{t('loadError')}</p>
      </section>
    )
  }

  if (ownerMissing || !owner) {
    return (
      <section aria-label={t('title')} className="space-y-3 border-t pt-4">
        <h3 className="text-sm font-semibold">{t('title')}</h3>
        <form
          className="space-y-3"
          onSubmit={(e) => {
            e.preventDefault()
            const trimmedEmail = email.trim()
            if (!name.trim()) {
              setFormError(t('errors.nameRequired'))
              return
            }
            if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(trimmedEmail)) {
              setFormError(t('errors.emailInvalid'))
              return
            }
            if (password.length < 8) {
              setFormError(t('errors.passwordMin'))
              return
            }
            setFormError('')
            createMutation.mutate({ name: name.trim(), email: trimmedEmail, password })
          }}
        >
          <p className="text-sm text-muted-foreground">{t('noOwner')}</p>
          <div className="grid gap-2">
            <Label htmlFor="owner-name">{t('name')}</Label>
            <Input
              id="owner-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              autoComplete="off"
              required
            />
          </div>
          <div className="grid gap-2">
            <Label htmlFor="owner-email">{t('email')}</Label>
            <Input
              id="owner-email"
              type="email"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              autoComplete="off"
              required
            />
          </div>
          <div className="grid gap-2">
            <Label htmlFor="owner-password">{t('password')}</Label>
            <Input
              id="owner-password"
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              autoComplete="new-password"
              required
            />
            <p className="text-xs text-muted-foreground">{t('passwordHint')}</p>
          </div>
          {formError && (
            <p className="text-sm text-destructive" role="alert">
              {formError}
            </p>
          )}
          <Button type="submit" disabled={createMutation.isPending}>
            <UserPlus className="mr-2 h-4 w-4" />
            {createMutation.isPending ? t('creating') : t('createOwner')}
          </Button>
        </form>
      </section>
    )
  }

  const isActive = owner.status === 'active'

  return (
    <section aria-label={t('title')} className="space-y-3 border-t pt-4">
      <h3 className="text-sm font-semibold">{t('title')}</h3>
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-md border p-3">
        <div className="min-w-0">
          <p className="font-medium">{owner.name}</p>
          <p className="text-sm text-muted-foreground">{owner.email}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant={isActive ? 'success' : 'secondary'}>
            {isActive ? t('statusActive') : t('statusInactive')}
          </Badge>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              setNewPassword('')
              setResetError('')
              setResetOpen(true)
            }}
          >
            <KeyRound className="mr-2 h-4 w-4" />
            {t('resetPassword')}
          </Button>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => setConfirmStatusOpen(true)}
            disabled={statusMutation.isPending}
          >
            {isActive ? (
              <UserX className="mr-2 h-4 w-4" />
            ) : (
              <UserCheck className="mr-2 h-4 w-4" />
            )}
            {isActive ? t('deactivate') : t('reactivate')}
          </Button>
        </div>
      </div>

      <Dialog
        open={resetOpen}
        onOpenChange={(open) => {
          setResetOpen(open)
          if (!open) {
            setNewPassword('')
            setResetError('')
          }
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('resetPasswordTitle')}</DialogTitle>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault()
              if (newPassword.length < 8) {
                setResetError(t('errors.passwordMin'))
                return
              }
              setResetError('')
              resetMutation.mutate(newPassword)
            }}
          >
            <div className="grid gap-2">
              <Label htmlFor="owner-new-password">{t('newPassword')}</Label>
              <Input
                id="owner-new-password"
                type="password"
                value={newPassword}
                onChange={(e) => setNewPassword(e.target.value)}
                autoComplete="new-password"
                required
              />
              <p className="text-xs text-muted-foreground">{t('passwordHint')}</p>
            </div>
            {resetError && (
              <p className="text-sm text-destructive" role="alert">
                {resetError}
              </p>
            )}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setResetOpen(false)}>
                {tCommon('cancel')}
              </Button>
              <Button type="submit" disabled={resetMutation.isPending}>
                {t('resetPassword')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <AlertDialog open={confirmStatusOpen} onOpenChange={setConfirmStatusOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {isActive ? t('deactivateTitle') : t('reactivateTitle')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {isActive
                ? t('deactivateConfirm', { name: owner.name })
                : t('reactivateConfirm', { name: owner.name })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{tCommon('cancel')}</AlertDialogCancel>
            <AlertDialogAction
              className={
                isActive
                  ? 'bg-destructive text-destructive-foreground hover:bg-destructive/90'
                  : undefined
              }
              onClick={() => statusMutation.mutate(isActive ? 'inactive' : 'active')}
              disabled={statusMutation.isPending}
            >
              {isActive ? t('deactivate') : t('reactivate')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  )
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0, sem saída.

---

## Phase 4: Dialog de tenant, sidebar, role guard, layout e observability

> **Execution:** non-blocking — level 4 of the dependency graph. 6 tasks, one subagent each, dispatched as they become available.

### Task 14: `tenants/components/tenant-form-dialog.tsx` — criar/editar tenant com settings e seção Owner

**Depends on:** [2, 3, 4, 5, 6, 7, 13] (`types`, `queryKeys`, i18n, `tenantsApi`, `OwnerSection`)

**Files:**
- Create: `web/admin/src/app/(dashboard)/tenants/components/tenant-form-dialog.tsx`

**Verify:** em `web/admin`, `npx tsc --noEmit` — esperado exit 0. (Cobertura funcional em `e2e/tenants.spec.ts`/`e2e/tenants-owner.spec.ts`, executados verdes na Task 20.)

**Commit (controller only):** O implementador deixa o arquivo sem commit; o controlador commita somente o arquivo criado.

**Interfaces:**
- Consumes: `tenantsApi.create/update` (Task 7), `OwnerSection` (Task 13), `Tenant`/`TenantStatus`/`CreateTenantInput`/`UpdateTenantInput` (Task 2), chaves `tenants.*` (Tasks 4–6).
- Produces: componente exportado `TenantFormDialog({ open, onOpenChange, tenant, onSaved })`: dialog com título `New tenant`/`Edit tenant`, campos `#tenant-name`, `#tenant-slug` (desabilitado/readOnly ao editar), status (Select só ao editar), pares chave/valor (`Add setting`, inputs com aria-label `Key`/`Value`), `formError`/`slugError`, botão `Save` (`form="tenant-form"`), seção `OwnerSection` fora do `<form>` (evita form aninhado) apenas ao editar; `POST` cria com `{name, slug, settings?}` (omite settings vazio); `PUT` envia apenas campos alterados (nunca `slug`); 409 na criação vira erro no campo slug; toast + fecha + `onSaved()`.

- [ ] **Step 1: Criar o arquivo com o conteúdo**

```tsx
'use client'

import { useEffect, useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { useTranslations } from 'next-intl'
import { Plus, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { toastError, toastSuccess } from '@/hooks/use-toast'
import { ApiError, tenantsApi } from '@/lib/api'
import type {
  CreateTenantInput,
  Tenant,
  TenantStatus,
  UpdateTenantInput,
} from '@/types'
import { OwnerSection } from './owner-section'

type SettingsRow = { key: string; value: string }

const SLUG_RE = /^[a-z0-9]+(?:-[a-z0-9]+)*$/

function toRows(settings: Record<string, unknown>): SettingsRow[] {
  return Object.entries(settings).map(([key, value]) => ({ key, value: String(value) }))
}

function toSettingsMap(rows: SettingsRow[]): Record<string, string> {
  const map: Record<string, string> = {}
  for (const row of rows) {
    const key = row.key.trim()
    if (key) map[key] = row.value
  }
  return map
}

function sameSettings(a: Record<string, string>, b: Record<string, string>): boolean {
  const aKeys = Object.keys(a).sort()
  const bKeys = Object.keys(b).sort()
  return (
    aKeys.length === bKeys.length &&
    aKeys.every((key, index) => key === bKeys[index] && a[key] === b[key])
  )
}

function tenantErrorMessage(error: unknown, t: (key: string) => string): string {
  if (error instanceof ApiError) {
    if (error.status === 404) return t('form.errors.notFound')
    if (error.status === 403) return t('form.errors.forbidden')
    if (error.status === 409) return t('form.errors.slugTaken')
  }
  return error instanceof Error ? error.message : t('form.errors.generic')
}

export function TenantFormDialog({
  open,
  onOpenChange,
  tenant,
  onSaved,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  tenant?: Tenant
  onSaved: () => void
}) {
  const t = useTranslations('tenants')
  const tCommon = useTranslations('common')

  const [name, setName] = useState('')
  const [slug, setSlug] = useState('')
  const [status, setStatus] = useState<TenantStatus>('active')
  const [rows, setRows] = useState<SettingsRow[]>([])
  const [slugError, setSlugError] = useState('')
  const [formError, setFormError] = useState('')

  useEffect(() => {
    if (!open) return
    setName(tenant?.name ?? '')
    setSlug(tenant?.slug ?? '')
    setStatus(tenant?.status ?? 'active')
    setRows(tenant ? toRows(tenant.settings ?? {}) : [])
    setSlugError('')
    setFormError('')
  }, [open, tenant])

  const createMutation = useMutation({
    mutationFn: (input: CreateTenantInput) => tenantsApi.create(input),
    onSuccess: () => {
      toastSuccess(tCommon('success'), t('toast.created'))
      onOpenChange(false)
      onSaved()
    },
    onError: (err) => {
      if (err instanceof ApiError && err.status === 409) {
        setSlugError(t('form.errors.slugTaken'))
        return
      }
      const message = tenantErrorMessage(err, t)
      setFormError(message)
      toastError(tCommon('error'), message)
    },
    meta: { skipGlobalError: true },
  })

  const updateMutation = useMutation({
    mutationFn: (input: UpdateTenantInput) => tenantsApi.update(tenant!.id, input),
    onSuccess: () => {
      toastSuccess(tCommon('success'), t('toast.updated'))
      onOpenChange(false)
      onSaved()
    },
    onError: (err) => {
      const message = tenantErrorMessage(err, t)
      setFormError(message)
      toastError(tCommon('error'), message)
    },
    meta: { skipGlobalError: true },
  })

  const updateRow = (index: number, field: 'key' | 'value', value: string) => {
    setRows((prev) =>
      prev.map((row, i) => (i === index ? { ...row, [field]: value } : row))
    )
  }

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    setSlugError('')
    setFormError('')
    const trimmedName = name.trim()
    if (!trimmedName) {
      setFormError(t('form.errors.nameRequired'))
      return
    }
    const settings = toSettingsMap(rows)
    if (!tenant) {
      const trimmedSlug = slug.trim()
      if (!SLUG_RE.test(trimmedSlug)) {
        setSlugError(t('form.errors.slugInvalid'))
        return
      }
      createMutation.mutate({
        name: trimmedName,
        slug: trimmedSlug,
        ...(Object.keys(settings).length > 0 ? { settings } : {}),
      })
      return
    }
    const originalSettings = Object.fromEntries(
      Object.entries(tenant.settings ?? {}).map(([key, value]) => [key, String(value)])
    )
    const payload: UpdateTenantInput = {}
    if (trimmedName !== tenant.name) payload.name = trimmedName
    if (status !== tenant.status) payload.status = status
    if (!sameSettings(settings, originalSettings)) payload.settings = settings
    if (Object.keys(payload).length === 0) {
      onOpenChange(false)
      return
    }
    updateMutation.mutate(payload)
  }

  const isPending = createMutation.isPending || updateMutation.isPending

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-[560px]">
        <form id="tenant-form" onSubmit={handleSubmit} className="grid gap-4">
          <DialogHeader>
            <DialogTitle>{tenant ? t('editTenant') : t('newTenant')}</DialogTitle>
            <DialogDescription>
              {tenant ? t('form.slugImmutable') : t('form.slugHint')}
            </DialogDescription>
          </DialogHeader>

          <div className="grid gap-2">
            <Label htmlFor="tenant-name">{t('form.name')}</Label>
            <Input
              id="tenant-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={t('form.namePlaceholder')}
              required
            />
          </div>

          <div className="grid gap-2">
            <Label htmlFor="tenant-slug">{t('form.slug')}</Label>
            <Input
              id="tenant-slug"
              value={slug}
              onChange={(e) => setSlug(e.target.value)}
              placeholder={t('form.slugPlaceholder')}
              disabled={!!tenant}
              readOnly={!!tenant}
              required={!tenant}
            />
            <p className="text-xs text-muted-foreground">
              {tenant ? t('form.slugImmutable') : t('form.slugHint')}
            </p>
            {slugError && (
              <p className="text-xs text-destructive" role="alert">
                {slugError}
              </p>
            )}
          </div>

          {tenant && (
            <div className="grid gap-2">
              <Label htmlFor="tenant-status">{t('form.status')}</Label>
              <Select value={status} onValueChange={(value) => setStatus(value as TenantStatus)}>
                <SelectTrigger id="tenant-status">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="active">{t('status.active')}</SelectItem>
                  <SelectItem value="suspended">{t('status.suspended')}</SelectItem>
                  <SelectItem value="cancelled">{t('status.cancelled')}</SelectItem>
                </SelectContent>
              </Select>
            </div>
          )}

          <div className="grid gap-2">
            <Label>{t('form.settings')}</Label>
            <p className="text-xs text-muted-foreground">{t('form.settingsHint')}</p>
            {rows.map((row, index) => (
              <div key={index} className="flex gap-2">
                <Input
                  aria-label={t('form.settingKey')}
                  placeholder={t('form.settingKey')}
                  value={row.key}
                  onChange={(e) => updateRow(index, 'key', e.target.value)}
                />
                <Input
                  aria-label={t('form.settingValue')}
                  placeholder={t('form.settingValue')}
                  value={row.value}
                  onChange={(e) => updateRow(index, 'value', e.target.value)}
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  aria-label={t('form.removeSetting')}
                  onClick={() =>
                    setRows((prev) => prev.filter((_, i) => i !== index))
                  }
                >
                  <Trash2 className="h-4 w-4" />
                </Button>
              </div>
            ))}
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="w-fit"
              onClick={() => setRows((prev) => [...prev, { key: '', value: '' }])}
            >
              <Plus className="mr-2 h-4 w-4" />
              {t('form.addSetting')}
            </Button>
          </div>
        </form>

        {tenant && <OwnerSection tenantId={tenant.id} />}

        {formError && (
          <p className="text-sm text-destructive" role="alert">
            {formError}
          </p>
        )}

        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            {tCommon('cancel')}
          </Button>
          <Button type="submit" form="tenant-form" disabled={isPending}>
            {isPending ? t('form.saving') : t('form.save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
```

- [ ] **Step 2: Rodar a verificação**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0, sem saída.

---

### Task 15: `src/components/layout/sidebar.tsx` — filtrar itens de plataforma e esconder Settings/brand de tenant do `super_admin`

**Depends on:** [12] (`isSuperAdmin` e `isPlatformOnlyRoute` de `rbac.ts`; a filtragem por rota de plataforma dispensa um campo novo em `nav-config.ts` e funciona antes e depois da Task 19)

**Files:**
- Modify: `web/admin/src/components/layout/sidebar.tsx`

**Verify:** em `web/admin`, `npx tsc --noEmit` — esperado exit 0. (Regressão de menu de tenant coberta por `e2e/rbac.spec.ts` existente, executado no gate.)

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/components/layout/sidebar.tsx`.

**Interfaces:**
- Consumes: `isSuperAdmin`, `isPlatformOnlyRoute` (Task 12); `navGroups`, `settingsItem` existentes.
- Produces: `Sidebar` exibe para `super_admin` apenas itens cujo `href` é rota de plataforma (`/tenants`, `/observability`), oculta `settingsItem` e aponta o link da marca para `/tenants`; para papéis de tenant, oculta itens de plataforma e mantém a regra `adminOnly`/`isAdmin` existente.

- [ ] **Step 1: Registrar baseline**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0.

- [ ] **Step 2: Editar o arquivo**

Troque o import de RBAC:

```ts
// antes
import { isAdmin } from '@/lib/rbac'
```

```ts
// depois
import { isAdmin, isPlatformOnlyRoute, isSuperAdmin } from '@/lib/rbac'
```

Substitua o bloco de filtragem (linhas 33–40 do arquivo original):

```tsx
  // Hide admin-only entries from non-admin roles (the API enforces this too).
  const userIsAdmin = isAdmin(user?.role)
  const visibleGroups = navGroups
    .map((group) => ({
      ...group,
      items: group.items.filter((item) => !item.adminOnly || userIsAdmin),
    }))
    .filter((group) => group.items.length > 0)
```

por:

```tsx
  // super_admin sees only platform routes; tenant roles never see them.
  const userIsAdmin = isAdmin(user?.role)
  const userIsSuperAdmin = isSuperAdmin(user?.role)
  const visibleGroups = navGroups
    .map((group) => ({
      ...group,
      items: group.items.filter((item) =>
        isPlatformOnlyRoute(item.href)
          ? userIsSuperAdmin
          : !userIsSuperAdmin && (!item.adminOnly || userIsAdmin)
      ),
    }))
    .filter((group) => group.items.length > 0)
```

Troque o link da marca:

```tsx
// antes
      <Link href="/dashboard" className="lk-sidebar-brand" aria-label="Linktor">
```

```tsx
// depois
      <Link
        href={userIsSuperAdmin ? '/tenants' : '/dashboard'}
        className="lk-sidebar-brand"
        aria-label="Linktor"
      >
```

Substitua o bloco do item de configurações (linha 130 original):

```tsx
// antes
      <div className="border-t border-[var(--sb-divider)] px-2.5 pt-2">{renderItem(settingsItem)}</div>
```

```tsx
// depois
      {!userIsSuperAdmin && (
        <div className="border-t border-[var(--sb-divider)] px-2.5 pt-2">
          {renderItem(settingsItem)}
        </div>
      )}
```

- [ ] **Step 3: Rodar a verificação**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0, sem saída.

---

### Task 16: `src/components/role-guard.tsx` — negar rotas de plataforma a tenant e redirecionar `super_admin` para `/tenants`

**Depends on:** [12] (`canAccessRoute`/`isSuperAdmin`)

**Files:**
- Modify: `web/admin/src/components/role-guard.tsx`

**Verify:** em `web/admin`, `npx tsc --noEmit` — esperado exit 0. (Cobertura e2e em `tenants-gating.spec.ts`, verde na Task 20.)

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/components/role-guard.tsx`.

**Interfaces:**
- Consumes: `canAccessRoute`, `isSuperAdmin` (Task 12); `FullPageSpinner` de `@/components/ui/spinner` (já usado em `auth-guard.tsx`).
- Produces: `RoleGuard` que, para usuário de tenant sem acesso (ex.: `/tenants`, `/observability`, admin-only), renderiza a tela de acesso negado existente sem montar `children`; para `super_admin` sem acesso (qualquer rota fora de `/tenants`/`/observability`, inclusive `/dashboard`), renderiza `FullPageSpinner` e faz `router.replace('/tenants')` (isso também garante o pouso do `super_admin` após o login, que hoje navega para `/dashboard`).

- [ ] **Step 1: Registrar baseline**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0.

- [ ] **Step 2: Substituir o conteúdo do arquivo por**

```tsx
'use client'

import { useEffect } from 'react'
import { usePathname, useRouter } from 'next/navigation'
import { useTranslations } from 'next-intl'
import { ShieldAlert } from 'lucide-react'
import { useUser } from '@/stores/auth-store'
import { canAccessRoute, isSuperAdmin } from '@/lib/rbac'
import { FullPageSpinner } from '@/components/ui/spinner'

/**
 * RoleGuard - blocks tenant roles from platform/admin-only dashboard routes
 * reached by typing the URL directly (the sidebar already hides these entries),
 * and keeps super_admin out of tenant routes by sending it to /tenants. The
 * API enforces the same rule with 403; this is the matching UX layer.
 */
export function RoleGuard({ children }: { children: React.ReactNode }) {
  const pathname = usePathname()
  const router = useRouter()
  const user = useUser()
  const t = useTranslations('common')
  const allowed = canAccessRoute(pathname, user?.role)
  const platformUser = isSuperAdmin(user?.role)

  useEffect(() => {
    if (!allowed && platformUser) {
      router.replace('/tenants')
    }
  }, [allowed, platformUser, router])

  if (!allowed) {
    if (platformUser) return <FullPageSpinner />
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 p-8 text-center">
        <ShieldAlert className="h-12 w-12 text-muted-foreground" />
        <h2 className="text-lg font-semibold">{t('accessDeniedTitle')}</h2>
        <p className="max-w-md text-sm text-muted-foreground">
          {t('accessDeniedDescription')}
        </p>
      </div>
    )
  }

  return <>{children}</>
}
```

- [ ] **Step 3: Rodar a verificação**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0, sem saída.

---

### Task 17: `src/app/(dashboard)/layout.tsx` — não abrir o WebSocket (escopado por tenant) para `super_admin`

**Depends on:** [12] (`isSuperAdmin`)

**Files:**
- Modify: `web/admin/src/app/(dashboard)/layout.tsx`

**Verify:** em `web/admin`, `npx tsc --noEmit` — esperado exit 0.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/app/(dashboard)/layout.tsx`.

**Interfaces:**
- Consumes: `isSuperAdmin` (Task 12); `useUser` (`@/stores/auth-store`); `RoleGuard` existente (Task 16 altera o comportamento, mesma assinatura).
- Produces: `DashboardLayout` monta `WebSocketProvider` apenas para usuários de tenant; `super_admin` (tenant vazio) não tenta conexão WebSocket de tenant. `RoleGuard` continua envolvendo `children`.

- [ ] **Step 1: Registrar baseline**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0.

- [ ] **Step 2: Substituir o conteúdo do arquivo por**

```tsx
'use client'

import { AuthGuard } from '@/components/auth-guard'
import { RoleGuard } from '@/components/role-guard'
import { Sidebar } from '@/components/layout/sidebar'
import { WebSocketProvider } from '@/hooks/use-websocket'
import { usePathname } from 'next/navigation'
import { findNavSection } from '@/components/layout/nav-config'
import { useUser } from '@/stores/auth-store'
import { isSuperAdmin } from '@/lib/rbac'

export default function DashboardLayout({
  children,
}: {
  children: React.ReactNode
}) {
  const pathname = usePathname()
  const user = useUser()
  // The section's colour, inherited by metric cards and empty states.
  const accent = findNavSection(pathname)?.accent ?? 'lime'

  const content = (
    <div className="flex h-screen overflow-hidden">
      <Sidebar />
      <main className="lk-main flex-1 overflow-auto" data-accent={accent}>
        <RoleGuard>{children}</RoleGuard>
      </main>
    </div>
  )

  return (
    <AuthGuard>
      {/* super_admin has no tenant: the WebSocket endpoint is tenant-scoped. */}
      {isSuperAdmin(user?.role) ? content : <WebSocketProvider>{content}</WebSocketProvider>}
    </AuthGuard>
  )
}
```

- [ ] **Step 3: Rodar a verificação**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0, sem saída.

---

### Task 18: `observability/components/channel-logs-viewer.tsx` — não chamar `/channels` (tenant) para `super_admin`

**Depends on:** [12] (`isSuperAdmin`)

**Files:**
- Modify: `web/admin/src/app/(dashboard)/observability/components/channel-logs-viewer.tsx`

**Verify:** em `web/admin`, `npx tsc --noEmit` — esperado exit 0. (Cobertura e2e do espião sem `/api/v1/channels` em `tenants-gating.spec.ts`, verde na Task 20.)

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/app/(dashboard)/observability/components/channel-logs-viewer.tsx`.

**Interfaces:**
- Consumes: `useUser` (`@/stores/auth-store`), `isSuperAdmin` (Task 12).
- Produces: em `/observability`, o `useQuery` de `/channels` só é habilitado para usuário de tenant autenticado (`enabled: !isPlatform && !!user`); o filtro de canal (tenant-específico) não é renderizado para `super_admin`. O restante do layout/consultas `/observability/*` permanece igual.

- [ ] **Step 1: Registrar baseline**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0.

- [ ] **Step 2: Editar o arquivo**

Adicione os imports (junto aos demais `@/lib`/`@/types`):

```ts
import { useUser } from '@/stores/auth-store'
import { isSuperAdmin } from '@/lib/rbac'
```

No início de `ChannelLogsViewer()`, logo após `const tCommon = useTranslations('common')`, adicione:

```tsx
  const user = useUser()
  const isPlatform = isSuperAdmin(user?.role)
```

No `useQuery` de canais, adicione `enabled`:

```tsx
  const { data: channels } = useQuery({
    queryKey: queryKeys.channels.list(),
    queryFn: () => api.get<Channel[]>('/channels'),
    enabled: !isPlatform && !!user,
  })
```

Envolva o `Select` de canal (o segundo Select do bloco de filtros, que usa `channelId`/`channels`) em `{!isPlatform && ( ... )}`:

```tsx
          {!isPlatform && (
            <Select
              value={channelId || 'all'}
              onValueChange={(v) => {
                setChannelId(v === 'all' ? '' : v)
                setOffset(0)
              }}
            >
              <SelectTrigger className="w-[200px]">
                <SelectValue placeholder={t('channel')} />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t('allChannels')}</SelectItem>
                {channels?.map((channel) => (
                  <SelectItem key={channel.id} value={channel.id}>
                    {channel.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
```

- [ ] **Step 3: Rodar a verificação**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0, sem saída.

---

## Phase 5: Navegação de plataforma

> **Execution:** non-blocking — level 5 of the dependency graph. 1 task, one subagent, dispatched as soon as it is available.

### Task 19: `src/components/layout/nav-config.ts` — grupo `platform` com Tenants e Observability

**Depends on:** [12, 15] (a sidebar filtra por `isPlatformOnlyRoute`; os hrefs novos precisam estar em `PLATFORM_ONLY_ROUTES` para aparecer só ao `super_admin`; verificação de regressão lê `rbac.spec.ts` que exercita sidebar + nav-config)

**Files:**
- Modify: `web/admin/src/components/layout/nav-config.ts`

**Verify:** em `web/admin`, `npx tsc --noEmit` — esperado exit 0.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/components/layout/nav-config.ts`.

**Interfaces:**
- Consumes: `PLATFORM_ONLY_ROUTES` (Task 12: `/tenants`, `/observability`) e o filtro da `Sidebar` (Task 15); chaves `nav.tenants` e `nav.groups.platform` (Tasks 4–6).
- Produces: `navGroups` com grupo `{ key: 'platform', accent: 'blue', items: [Tenants (/tenants, Building2), Observability (/observability, Activity)] }` como primeiro grupo; `observability` removido do grupo `insights`; `NavItem` inalterado (a visibilidade é decidida por rota no `Sidebar`).

- [ ] **Step 1: Registrar baseline**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0.

- [ ] **Step 2: Editar o arquivo**

Adicione `Building2` ao import de `lucide-react` (ordem alfabética, após `BookOpen`):

```ts
  BookOpen,
  Bot,
  Building2,
```

Em `navGroups`, adicione o grupo `platform` como primeiro elemento do array:

```ts
export const navGroups: NavGroup[] = [
  {
    key: 'platform',
    accent: 'blue',
    items: [
      { labelKey: 'tenants', href: '/tenants', icon: Building2 },
      { labelKey: 'observability', href: '/observability', icon: Activity },
    ],
  },
  {
    key: 'service',
```

No grupo `insights`, remova o item de observability (que passa a viver em `platform`):

```ts
  {
    key: 'insights',
    accent: 'violet',
    items: [
      { labelKey: 'analytics', href: '/analytics', icon: BarChart3 },
    ],
  },
```

(O `Activity` continua importado e usado no grupo `platform`.)

- [ ] **Step 3: Rodar a verificação**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0, sem saída.

---

## Phase 6: Tela `/tenants` (integração) e verde dos e2e

> **Execution:** non-blocking — level 6 of the dependency graph. 1 task, one subagent, dispatched as soon as it is available.

### Task 20: `src/app/(dashboard)/tenants/page.tsx` — listagem/ações e integração final

**Depends on:** [2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19] (tipos, query keys, i18n, API, specs de teste, RBAC, seção owner, dialog de formulário, gating de menu/rota/layout/observability; a verificação roda os quatro specs Playwright)

**Files:**
- Create: `web/admin/src/app/(dashboard)/tenants/page.tsx`

**Verify:** em `web/admin`, `npx tsc --noEmit` — exit 0; e `npx playwright test e2e/observability.spec.ts e2e/tenants.spec.ts e2e/tenants-owner.spec.ts e2e/tenants-gating.spec.ts` — **esperado todos PASSAR (verde)**. (A suíte completa `npx playwright test` roda no gate de saída.)

**Commit (controller only):** O implementador deixa o arquivo sem commit; o controlador commita somente o arquivo criado.

**Interfaces:**
- Consumes: `tenantsApi`/`ApiError` (Task 7), `queryKeys.tenants` (Task 3), `TenantFormDialog` (Task 14), `OwnerSection` indireto (Task 13), `Header`, `Table`, `Badge`, `Select`, `AlertDialog`, `EmptyArt`, `toast` existentes, chaves `tenants.*`/`common.*` (Tasks 4–6), e o gating das Tasks 12/15–19.
- Produces: página default `TenantsPage` em `/tenants`: estados 403 (acesso negado) / carregando / erro com `Retry` / vazio / tabela com colunas Nome, Slug, Plano, Status, Criado em, Ações; paginação (`Previous`/`Next`, `meta.total_items · page/total_pages`) quando `total_pages > 1`; filtro de status nativo (`Filter by status`: todos, Active, Inactive→`suspended`, Cancelled) resetando página; formulário de busca por Enter (`Search by name or slug`) preservando filtro e resetando página para 1; botão `New tenant`; ações por linha `Edit` (abre dialog com tenant), `Deactivate` (alertdialog de confirmação → `PUT {status:'suspended'}`) quando `active`, `Reactivate` (confirmação → `PUT {status:'active'}`) nos demais; invalida `queryKeys.tenants.all` após sucesso; `Refresh` refaz a consulta.

- [ ] **Step 1: Registrar baseline vermelho dos specs**

Run: `cd web/admin; npx playwright test e2e/tenants.spec.ts e2e/tenants-owner.spec.ts e2e/tenants-gating.spec.ts --max-failures=1`
Expected: **FAIL** — rota `/tenants` inexistente (404). Registrar como baseline vermelho; esse é o vermelho que esta tarefa torna verde.

- [ ] **Step 2: Criar o arquivo com o conteúdo**

```tsx
'use client'

import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslations } from 'next-intl'
import {
  Building2,
  ChevronLeft,
  ChevronRight,
  Plus,
  RefreshCw,
  Search,
} from 'lucide-react'
import { Header } from '@/components/layout/header'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { EmptyArt } from '@/components/ui/empty-art'
import { toastError, toastSuccess } from '@/hooks/use-toast'
import { ApiError, tenantsApi } from '@/lib/api'
import { queryKeys } from '@/lib/query'
import { cn, formatDate } from '@/lib/utils'
import type { Tenant, TenantStatus } from '@/types'
import { TenantFormDialog } from './components/tenant-form-dialog'

const PAGE_SIZE = 20

type StatusFilter = '' | TenantStatus

export default function TenantsPage() {
  const t = useTranslations('tenants')
  const tCommon = useTranslations('common')
  const queryClient = useQueryClient()

  const [page, setPage] = useState(1)
  const [status, setStatus] = useState<StatusFilter>('')
  const [searchInput, setSearchInput] = useState('')
  const [search, setSearch] = useState('')
  const [formOpen, setFormOpen] = useState(false)
  const [editing, setEditing] = useState<Tenant | undefined>()
  const [statusTarget, setStatusTarget] = useState<Tenant | null>(null)

  const filters = { page, status, search }
  const { data: envelope, isLoading, isError, error, refetch, isFetching } = useQuery({
    queryKey: queryKeys.tenants.list(filters),
    queryFn: () =>
      tenantsApi.list({
        page: String(page),
        page_size: String(PAGE_SIZE),
        ...(status ? { status } : {}),
        ...(search ? { q: search } : {}),
      }),
  })

  const tenants = envelope?.data ?? []
  const meta = envelope?.meta

  const statusMutation = useMutation({
    mutationFn: ({ id, next }: { id: string; next: TenantStatus }) =>
      tenantsApi.update(id, { status: next }),
    onSuccess: (_data, vars) => {
      toastSuccess(
        tCommon('success'),
        vars.next === 'suspended' ? t('toast.deactivated') : t('toast.reactivated')
      )
      setStatusTarget(null)
      queryClient.invalidateQueries({ queryKey: queryKeys.tenants.all })
    },
    onError: (err) => {
      const message = err instanceof Error ? err.message : t('form.errors.generic')
      toastError(tCommon('error'), message)
    },
    meta: { skipGlobalError: true },
  })

  const submitSearch = (e: React.FormEvent) => {
    e.preventDefault()
    setSearch(searchInput.trim())
    setPage(1)
  }

  const onStatusFilterChange = (value: string) => {
    setStatus(value as StatusFilter)
    setPage(1)
  }

  const forbidden = isError && error instanceof ApiError && error.status === 403

  return (
    <div className="flex h-full flex-col">
      <Header title={t('title')}>
        <Button
          size="sm"
          onClick={() => {
            setEditing(undefined)
            setFormOpen(true)
          }}
        >
          <Plus className="mr-2 h-4 w-4" />
          {t('newTenant')}
        </Button>
      </Header>

      <div className="flex-1 space-y-4 overflow-auto p-6">
        <p className="text-sm text-muted-foreground">{t('subtitle')}</p>

        {forbidden ? (
          <div className="flex flex-col items-center justify-center rounded-lg border border-dashed py-16 text-center">
            <p className="text-lg font-semibold">{t('accessDenied')}</p>
            <p className="mt-1 text-sm text-muted-foreground">{t('accessDeniedDescription')}</p>
          </div>
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-2">
              <form onSubmit={submitSearch} className="relative max-w-sm flex-1">
                <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
                <Input
                  aria-label={t('searchPlaceholder')}
                  placeholder={t('searchPlaceholder')}
                  value={searchInput}
                  onChange={(e) => setSearchInput(e.target.value)}
                  className="pl-9"
                />
              </form>
              <Select
                value={status || 'all'}
                onValueChange={(value) => onStatusFilterChange(value === 'all' ? '' : value)}
              >
                <SelectTrigger className="w-[180px]" aria-label={t('filterByStatus')}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">{t('filter.all')}</SelectItem>
                  <SelectItem value="active">{t('filter.active')}</SelectItem>
                  <SelectItem value="suspended">{t('filter.inactive')}</SelectItem>
                  <SelectItem value="cancelled">{t('filter.cancelled')}</SelectItem>
                </SelectContent>
              </Select>
              <Button
                variant="outline"
                size="icon"
                onClick={() => refetch()}
                disabled={isFetching}
                aria-label={tCommon('refresh')}
              >
                <RefreshCw className={cn('h-4 w-4', isFetching && 'animate-spin')} />
              </Button>
            </div>

            {isLoading ? (
              <Skeleton className="h-64 w-full" />
            ) : isError ? (
              <div className="flex flex-col items-center justify-center rounded-lg border border-dashed py-16 text-center">
                <p className="text-sm text-muted-foreground">{t('loadError')}</p>
                <Button variant="outline" size="sm" className="mt-3" onClick={() => refetch()}>
                  {t('retry')}
                </Button>
              </div>
            ) : tenants.length === 0 ? (
              <div className="flex flex-col items-center justify-center rounded-lg border border-dashed py-16 text-center">
                <EmptyArt icon={Building2} className="mb-4" />
                <p className="text-sm font-medium">{t('empty')}</p>
                <p className="mt-1 text-xs text-muted-foreground">{t('emptyHint')}</p>
              </div>
            ) : (
              <>
                <div className="rounded-lg border">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>{t('columns.name')}</TableHead>
                        <TableHead>{t('columns.slug')}</TableHead>
                        <TableHead>{t('columns.plan')}</TableHead>
                        <TableHead>{t('columns.status')}</TableHead>
                        <TableHead>{t('columns.createdAt')}</TableHead>
                        <TableHead className="text-right">{t('columns.actions')}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {tenants.map((tenant) => (
                        <TableRow key={tenant.id}>
                          <TableCell className="font-medium">{tenant.name}</TableCell>
                          <TableCell className="font-mono text-xs text-muted-foreground">
                            {tenant.slug}
                          </TableCell>
                          <TableCell>
                            <Badge variant="outline">{tenant.plan}</Badge>
                          </TableCell>
                          <TableCell>
                            <Badge
                              variant={
                                tenant.status === 'active'
                                  ? 'success'
                                  : tenant.status === 'suspended'
                                    ? 'warning'
                                    : 'secondary'
                              }
                            >
                              {t(`status.${tenant.status}`)}
                            </Badge>
                          </TableCell>
                          <TableCell className="text-sm text-muted-foreground">
                            {formatDate(tenant.created_at)}
                          </TableCell>
                          <TableCell className="text-right">
                            <div className="flex justify-end gap-1">
                              <Button
                                variant="ghost"
                                size="sm"
                                aria-label={t('actions.edit')}
                                onClick={() => {
                                  setEditing(tenant)
                                  setFormOpen(true)
                                }}
                              >
                                {t('actions.edit')}
                              </Button>
                              {tenant.status === 'active' ? (
                                <Button
                                  variant="ghost"
                                  size="sm"
                                  aria-label={t('actions.deactivate')}
                                  onClick={() => setStatusTarget(tenant)}
                                >
                                  {t('actions.deactivate')}
                                </Button>
                              ) : (
                                <Button
                                  variant="ghost"
                                  size="sm"
                                  aria-label={t('actions.reactivate')}
                                  onClick={() => setStatusTarget(tenant)}
                                >
                                  {t('actions.reactivate')}
                                </Button>
                              )}
                            </div>
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>

                {meta && meta.total_pages > 1 && (
                  <div className="flex items-center justify-end gap-2 text-sm">
                    <span className="text-muted-foreground">
                      {meta.total_items} · {meta.page}/{meta.total_pages}
                    </span>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={!meta.has_previous}
                      onClick={() => setPage((p) => Math.max(1, p - 1))}
                    >
                      <ChevronLeft className="h-4 w-4" />
                      {tCommon('previous')}
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={!meta.has_next}
                      onClick={() => setPage((p) => p + 1)}
                    >
                      {tCommon('next')}
                      <ChevronRight className="h-4 w-4" />
                    </Button>
                  </div>
                )}
              </>
            )}
          </>
        )}
      </div>

      <TenantFormDialog
        open={formOpen}
        onOpenChange={(open) => {
          setFormOpen(open)
          if (!open) setEditing(undefined)
        }}
        tenant={editing}
        onSaved={() => queryClient.invalidateQueries({ queryKey: queryKeys.tenants.all })}
      />

      <AlertDialog open={!!statusTarget} onOpenChange={(open) => !open && setStatusTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {statusTarget?.status === 'active' ? t('deactivateTitle') : t('reactivateTitle')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {statusTarget?.status === 'active'
                ? t('deactivateConfirm', { name: statusTarget?.name ?? '' })
                : t('reactivateConfirm', { name: statusTarget?.name ?? '' })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{tCommon('cancel')}</AlertDialogCancel>
            <AlertDialogAction
              disabled={statusMutation.isPending}
              onClick={() => {
                if (!statusTarget) return
                statusMutation.mutate({
                  id: statusTarget.id,
                  next: statusTarget.status === 'active' ? 'suspended' : 'active',
                })
              }}
            >
              {statusTarget?.status === 'active'
                ? t('actions.deactivate')
                : t('actions.reactivate')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
```

- [ ] **Step 3: Rodar as verificações**

Run: `cd web/admin; npx tsc --noEmit`
Expected: exit 0, sem saída.

Run: `cd web/admin; npx playwright test e2e/observability.spec.ts e2e/tenants.spec.ts e2e/tenants-owner.spec.ts e2e/tenants-gating.spec.ts`
Expected: todos os testes PASSAM (verde): `observability.spec.ts` (3 testes), `tenants.spec.ts` (6 testes), `tenants-owner.spec.ts` (5 testes), `tenants-gating.spec.ts` (8 testes).

---

## Gate de saída (idêntico ao da Task 29 do orquestrador)

Executar após todas as tarefas aprovadas e commitadas, em `web/admin` (com `npm ci` feito e `npx playwright install chromium` se necessário):

- [ ] **Ambiente:** `node -v` → 24.x; `npm -v` → 11.x.
- [ ] **Type-check (obrigatório):** `npx tsc --noEmit` → exit 0, sem erros.
- [ ] **Build (obrigatório):**
  ```powershell
  $env:NEXT_PUBLIC_API_URL='http://localhost:8081/api/v1'
  $env:NEXT_PUBLIC_WS_URL='ws://localhost:8081/api/v1/ws'
  npm run build
  ```
  → exit 0 (build de produção do Next sem lint; ver waiver acima).
- [ ] **Lint:** dispensado conforme a seção "Dispensa explícita (waiver) — lint da spec 06"; nenhum comando de lint deve ser procurado/exigido, e nem `tsc` nem `npm run build` executam lint.
- [ ] **Suíte Playwright completa:** `npx playwright test` → toda a suíte verde no `web/admin` (todos os specs existentes + `e2e/observability.spec.ts` atualizado para `super_admin` + `e2e/tenants.spec.ts`, `e2e/tenants-owner.spec.ts` e `e2e/tenants-gating.spec.ts`). Se houver um dev server antigo na porta 3000, encerrá-lo antes (o `playwright.config.ts` usa `reuseExistingServer: !CI`).
- [ ] **`helpers.ts` atualizado:** conferir em `web/admin/e2e/helpers.ts` que `UserRole` inclui `owner` e `super_admin`, `setupSuperAdminAuth` existe e o usuário mockado de `super_admin` tem `tenant_id: ''`; e que `setupAuth` continua default `admin` para os specs existentes.
- [ ] **i18n nos três locales:** rodar o probe de paridade da Task 6 (chaves `tenants.*`, `nav.tenants`, `nav.groups.platform` idênticas em `pt-BR`, `en`, `es`) e o de chaves obrigatórias da Task 4/5; todos devem imprimir `*_I18N_OK`.
- [ ] **Evidência (a) — gating dos dois lados:** `npx playwright test e2e/tenants-gating.spec.ts e2e/observability.spec.ts` verde, comprovando: `super_admin` vê menu e acessa `/tenants` e `/observability`; não vê navegação de tenant (conversas, canais, bots, contatos, settings, equipe); ao abrir `/conversations` diretamente é redirecionado para `/tenants` com espião de API de tenant vazio; login do `super_admin` cai em `/tenants`; usuários de tenant (admin/owner/agent/supervisor) não veem o menu de plataforma e recebem acesso negado em `/tenants` e `/observability` com espião de `/api/v1/admin/tenants*` e `/api/v1/observability*` vazio (nenhuma chamada de API de plataforma); `/observability` do `super_admin` não chama `/api/v1/channels`.
- [ ] **Evidência (b) — tenants:** `npx playwright test e2e/tenants.spec.ts` verde: listar com paginação (`page=2`), filtro de status (`Inactive`→`status=suspended`, página 1), busca nome/slug (`q` preservando status e página 1), criar (POST com settings), 409 de slug no campo, 400 exibido, editar só campos alterados sem `slug` (`PUT` exato), inativar (`{status:"suspended"}`) e reativar (`{status:"active"}`) com confirmação.
- [ ] **Evidência (c) — owner:** `npx playwright test e2e/tenants-owner.spec.ts` verde: criar owner (validação mín. 8, POST exato, senha some da tela), 409 de e-mail em uso e de owner existente, redefinir senha (validação mín. 8, PUT exato, sem texto plano), desativar/reativar owner com confirmação (PUT `{status:"inactive"}`/`{status:"active"}`).
- [ ] **Evidência (d) — i18n:** textos presentes nos três locales (`pt-BR`, `en`, `es`) via probes Node das Tasks 4, 5 e 6 (`PTBR_I18N_OK`, `EN_I18N_OK`, `ES_I18N_OK`).
- [ ] **Fechamento:** todas as tarefas 1–20 aprovadas e commitadas pelo controlador no branch `feat/issue-13-admin-ui-tenants`; relatório final com a saída dos comandos acima pronto para o `revisor-senior` (Task 13/Task 29 do orquestrador). Sem commit de código pelo implementador; sem alterações fora de `web/admin/**`.
