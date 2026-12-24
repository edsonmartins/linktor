# Spec — Edição do nome e e-mail do owner do tenant

**Base:** specs 05 (`spec-05-platform-owner-provisioning.md`) e 06 (`spec-06-admin-ui-tenants.md`) do ciclo `2026-12-19-224547-super-admin-tenants`.
**Branch:** `feat/tenant-owner-edit`.

## Contexto

- O owner do tenant é gerenciado exclusivamente pelo `super_admin` via rotas `/admin/tenants/:id/owner` (`PlatformOwnerHandler`): GET, POST (criar), PUT `/password`, PUT `/status`.
- Não existe endpoint para alterar nome e e-mail do owner após a criação. `UserRepository.UpdateProfile` cobre nome/role/avatar, mas não e-mail.
- E-mail é único **global na aplicação** (helper `ensureEmailAvailable`/`FindByEmail`; o banco só garante `UNIQUE(tenant_id, email)` — limitação já aceita na criação de usuário, spec 04).
- UI: `OwnerSection` (modal "Editar tenant") exibe nome/e-mail do owner com botões "Redefinir senha" e "Desativar/Reativar"; sem edição.
- Decisão aprovada com o usuário: edição via botão **"Editar"** que abre um **dialog** com Nome e E-mail, no padrão do dialog de senha.

## Objetivo

Permitir que o `super_admin` altere nome e e-mail do owner de um tenant já criado, mantendo as invariantes existentes (owner único por tenant, e-mail globalmente único, rotas restritas a `super_admin`).

## Backend

### Rota

| Método | Rota | Uso |
|---|---|---|
| PUT | `/admin/tenants/:id/owner` | Atualizar nome e e-mail do owner |

- Exatamente as mesmas guardas das demais rotas owner (montadas por `registerOwnerRoutes` em `cmd/server/main.go`): `super_admin` only; 401 sem autenticação; 403 para usuário de tenant.
- Request: `{ "name": "...", "email": "..." }` — ambos obrigatórios (`binding:"required"`); e-mail com `binding:"required,email"`. Sem senha no body.
- Validações (espelhando `CreateOwnerForTenant`): `name` trim não vazio; e-mail normalizado `lower(trim(...))`.
- Resposta `200` com `UserResponse` do owner atualizado (mesmo shape do GET owner, sem hash).

### Erros

- `400` — nome vazio, e-mail inválido, JSON malformado.
- `401` sem autenticação; `403` usuário de tenant.
- `404 TENANT_NOT_FOUND` — tenant inexistente/malformado; `404 USER_NOT_FOUND` ("Owner not found") — tenant sem owner.
- `409 CONFLICT` `"Email already in use"` — e-mail normalizado já usado por **outro** usuário (comparação por ID: o próprio owner pode "manter" o e-mail atual).

### Service (`internal/application/service/user.go`)

- Novo método `UpdateOwnerForTenant(ctx, id, name, email) (*entity.User, error)`:
  1. Carrega o owner via `GetOwnerForTenant` (reaproveita as guardas de tenant/owner existentes).
  2. Trim/valida nome; normaliza e-mail.
  3. Unicidade global via `FindByEmail`: se encontrar usuário com **ID diferente** do owner → `409`. (Corrida concorrente tem a mesma janela da criação atual — aceita, consistente com a spec 04; sem nova constraint de banco.)
  4. Persiste num único UPDATE via novo método de repo.
  5. Retorna o owner atualizado.
- Não altera role, status nem senha.

### Repositório (`internal/domain/repository/user.go` + `internal/infrastructure/database/user_repo.go`)

- Novo método `UpdateProfileNameEmail(ctx, id, tenantID, name, email string) error`:
  `UPDATE users SET name = $3, email = $4, updated_at = NOW() WHERE id = $1 AND tenant_id = $2` — escopado por tenant como os demais updates (`UpdateProfile`, `UpdatePassword`).
- Atualizar mock (`pkg/testutil` ou equivalente usado pelos testes de service).

### Swagger

- Anotações godoc na nova rota + DTO (`UpdatePlatformOwnerRequest` com `Name`, `Email`); regenerar artefatos (`docs/`).

## Frontend (`web/admin`)

### API client (`src/lib/api.ts` + types)

- Type `UpdateTenantOwnerInput { name: string; email: string }`.
- `tenantsApi.updateOwner(tenantId, input)` → `api.put<TenantOwner>('/admin/tenants/${tenantId}/owner', input)`.

### `owner-section.tsx`

- Novo botão **"Editar"** (ícone `Pencil`, `variant="outline"`, `size="sm"`) na barra do owner, antes de "Redefinir senha".
- Novo `Dialog` (padrão do dialog de senha do mesmo arquivo):
  - Campos **Nome** e **E-mail** pré-preenchidos com `owner.name`/`owner.email` (estado inicializado na abertura, como `newPassword`).
  - Validação client-side idêntica ao form de criação: nome trim não vazio (`errors.nameRequired`) e regex de e-mail já usada (`errors.emailInvalid`).
  - Botão salvar desabilitado durante `isPending`; Cancelar fecha sem salvar.
- Mutation `updateMutation`:
  - `mutationFn: (input) => tenantsApi.updateOwner(tenantId, input)`.
  - `onSuccess`: toast de sucesso (`t('updated')`), fecha dialog, `queryClient.setQueryData(ownerKey, updated)`.
  - `onError`: mensagem via `ownerErrorMessage` (já mapeia 400/403/404/409 incl. e-mail em uso) + toast de erro.
  - `meta: { skipGlobalError: true }` como as demais.

### i18n (`src/i18n/locales/pt-BR.json` e `es.json`, seção `tenants.owner`)

- Novas chaves: `editTitle` ("Editar owner" / "Editar owner") e `updated` ("Owner atualizado" / "Owner actualizado").
- Reutilizar as chaves já existentes: `name`, `email`, `errors.nameRequired`, `errors.emailInvalid`, `common.edit` (rótulo do botão), `common.save`, `common.cancel`.

## Testes

- **Service (unit):** update com e-mail livre → sucesso e campos alterados; e-mail de outro usuário → 409; e-mail igual ao do próprio owner → permitido; owner inexistente → 404; nome vazio → validação; e-mail normalizado (maiúsculas/espaços).
- **Handler (unit, estender `platform_owner_test.go`):** PUT válido → 200 com `UserResponse`; body sem name/email → 400; tenant inexistente → 404; sem owner → 404; e-mail em uso → 409; token de usuário de tenant → 403.
- **Repositório (integration):** `UpdateProfileNameEmail` altera name/email/updated_at; não afeta usuário de outro tenant (guard `tenant_id`).
- **Verificação manual (UI):** editar nome+e-mail no dialog reflete na seção; erro 409 exibido; cancelar não persiste. Login do owner passa a funcionar com o novo e-mail (login já busca por e-mail global).

## Critérios de aceite

- `super_admin` altera nome e e-mail do owner pelo dialog da seção Owner; demais dados (role, status, senha) intocados.
- E-mail novo respeita unicidade global (409 se em uso por outro usuário); owner pode salvar mantendo o e-mail atual.
- Usuário de tenant não consegue chamar a rota (403).
- `go vet ./...`, `go build ./...`, `make test` e build/lint do `web/admin` passam; Swagger regenerado.

## Fora do escopo (YAGNI)

- Owner editar a própria conta (perfil).
- Alteração de role/status/senha via este endpoint (já existem rotas próprias).
- Transferência ou remoção de owner.
- Nova constraint de unicidade global de e-mail no banco (limitação herdada da spec 04).