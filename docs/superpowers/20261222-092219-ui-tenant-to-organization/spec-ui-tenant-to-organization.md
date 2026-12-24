# Spec — UI: substituir "Tenant" por "Organização"

**Data:** 2026-12-22 · **Branch:** `feat/ui-tenant-to-organization` · **Origem:** pedido direto do usuário + decisões confirmadas em Q&A.

## Contexto

No Linktor, um *tenant* é uma **Organização**. A UI do admin exibe "Tenant(s)" em
vários pontos (captura da tela: página plataforma `Tenants`). O usuário quer que a
UI mostre "Organização" (e o equivalente em cada idioma) em vez de "Tenant".

## Requisitos confirmados pelo usuário

1. **Superfície:** toda a UI do admin (`web/admin`) — nav, página de tenants da
   plataforma e menções esparsas em outras telas que mostram "tenant" ao usuário.
2. **URLs/rotas:** manter `/tenants` e `/admin/tenants` (rota, API e identificadores
   de código NÃO mudam; só texto exibido).
3. **Traduções por idioma:** pt-BR "Organização", en "Organization",
   es "Organización" (flexões inclusões/plural conforme a frase).
4. **Idiomas:** os três locales existentes (`pt-BR`, `en`, `es` em
   `web/admin/src/i18n/locales/`).

## Decisões de escopo (derivadas, registradas aqui para revisão)

- **Chaves i18n preservadas** (`nav.tenants`, `tenants.*`, etc.): apenas os valores
  mudam. Renomear chaves não muda o que o usuário vê e só adiciona risco.
- **Exceção Azure AD:** `channels.teams.teamsTenantId`, `teamsTenantIdPlaceholder`,
  `teamsTenantIdDesc` referem-se a tenant do Azure AD/Teams (conceito externo) e
  NÃO devem ser renomeados.
- **e2e junto:** `web/admin/e2e/tenants.spec.ts`, `tenants-owner.spec.ts` e
  `tenants-gating.spec.ts` assertam texto de UI em inglês ("Tenants", "New tenant",
  "Edit tenant", "Deactivate tenant", "Reactivate tenant", "No tenants found",
  "Could not load tenants.", "This tenant has no owner yet",
  "This tenant already has an owner", link "Tenants") e devem ser atualizados para
  as novas strings en. Nomes de fixture ("Tenant 01") e payloads `tenant_id` não
  são texto de UI e não mudam.
- **Fora de escopo:** `web/docs` (279 menções), `web/landing`, backend, API,
  identificadores/tipos TypeScript (`Tenant`, `tenantsApi`, query keys), rotas.

## Inventário afetado (pt-BR.json; en.json e es.json espelham as mesmas 30 linhas)

| Local | Chaves | Observação |
|---|---|---|
| `nav.tenants` | 1 | rótulo da sidebar |
| `tenants.*` | ~19 valores contêm o termo | title, subtitle, newTenant, editTenant, deactivate/reactivate Title+Confirm, empty, emptyHint, loadError, accessDeniedDescription, toast.*, form.errors.notFound, owner.noOwner, owner.errors.alreadyHasOwner |
| `settings.brandConfigDesc` (VRE) | 1 | "identidade visual do tenant" |
| `sandbox.*` | 4 | sandboxTooltip, formDefaultHint, subtitle, channelScopeAll |
| `messageFailure.reasonAllowlist` | 1 | "allowlist de sandbox deste tenant" |
| `channels.teams.teamsTenantId*` | 3 | **EXCLUIR** (Azure AD) |

## Critérios de aceite

- **CA-1:** em todos os três locales, nenhum texto visível do admin refere-se a um
  tenant Linktor como "tenant/Tenant" (sidebar, página plataforma, VRE, sandbox,
  falha de mensagem); "Tenant ID" do Teams permanece.
- **CA-2:** traduções por idioma conforme decisão 3, com concordância de gênero/número
  e frases naturais (não troca literal cega).
- **CA-3:** e2e atualizados e verdes; `tsc --noEmit` e lint limpos.
- **CA-4:** nenhuma mudança em rotas, endpoints, chaves i18n ou identificadores de código.