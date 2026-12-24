# Spec 05 — Provisionamento e gestão do owner do tenant (`/admin/tenants/:id/owner`)

**Issue-mãe:** #13 — feat(admin): perfil de super administrador e gestão de tenants.
**Onda:** 3 (depende da spec 01 para `super_admin`/grupo de plataforma e da spec 04 para a regra de e-mail único e regras de proteção do owner nas rotas de tenant).
**Branch sugerido:** `feat/issue-13-owner-provisioning`.

## Contexto

- O tenant nasce sem owner (seed cria `admin@demo.com` como `admin`; não há owner).
- `entity.User` tem `Role`, `Status` (`active|inactive|suspended`) e `PasswordHash`; `UserRepository` tem `Create`, `FindByID`, `FindByEmail`, `FindByTenantAndEmail`, `FindByTenant`, `Update` (escopado por tenant), `Delete`, `CountByTenant`.
- `owner` tem permissão `*`/`manage` em `SystemRolePermissions`.
- Decisão aprovada: sem fluxo de convite; o `super_admin` define a senha inicial (mín. 8 caracteres, como `POST /users`/`ChangePassword` atuais).
- `UserHandler` atual de `/users` não pode criar owner (binding `oneof=agent supervisor admin` + spec 04).

## Objetivo

Permitir que apenas `super_admin` crie o `owner` de um tenant com senha inicial, consulte o owner, redefina a senha e desative/reative o owner — com um owner por tenant e e-mail global único.

## Rotas (todas exigem `super_admin`; 403 para usuário de tenant)

Base: `/api/v1`.

| Método | Rota | Uso |
|---|---|---|
| GET | `/admin/tenants/:id/owner` | Obter owner do tenant |
| POST | `/admin/tenants/:id/owner` | Criar owner com senha inicial |
| PUT | `/admin/tenants/:id/owner/password` | Redefinir senha do owner |
| PUT | `/admin/tenants/:id/owner/status` | Desativar/reativar owner |

### GET `/admin/tenants/:id/owner`

- Tenant inexistente/malformado → `404 TENANT_NOT_FOUND`.
- Tenant sem owner → `404 USER_NOT_FOUND` (`"Owner not found"`).
- `200` com `UserResponse` do owner (campos de `handlers.UserResponse`, incluindo `tenant_id`, `role: "owner"`, `status`).

### POST `/admin/tenants/:id/owner`

Request:
```json
{ "name": "Dona Maria", "email": "maria@empresa.com", "password": "senha-inicial" }
```
- Validações: `name` obrigatório (trim não vazio); `email` obrigatório válido (`binding:"required,email"`), normalizado `lower(trim(...))`; `password` obrigatório, mínimo 8.
- Tenant inexistente/malformado → `404 TENANT_NOT_FOUND`.
- Tenant já possui owner → `409 CONFLICT` `"Tenant already has an owner"`.
- E-mail já usado em qualquer tenant/plataforma (regra case-insensitive da spec 04, helper compartilhado) → `409 CONFLICT` `"Email already in use"`.
- Cria usuário com `tenant_id` do path, `role = owner`, `status = active`, hash bcrypt; respeita limites do plano como a criação normal de usuário (`MaxUsers` do `PlanFree`; excedido → mesmo erro atual de quota). `owner` conta como usuário do tenant.
- Resposta `201` com `UserResponse` (sem `password`/hash).

### PUT `/admin/tenants/:id/owner/password`

Request: `{ "password": "nova-senha" }` (obrigatório, mín. 8).
- Tenant inexistente → 404 `TENANT_NOT_FOUND`; sem owner → 404 `USER_NOT_FOUND`; senha inválida → 400.
- Gera novo hash bcrypt, atualiza `updated_at`; não exige senha atual.
- `200` com mensagem de sucesso (ex.: `{"message":"Owner password updated"}`) ou `UserResponse`; escolher um contrato e documentar no Swagger. Recomendado: `200` com `{"message": "..."}` no padrão de `ChangePassword`.

### PUT `/admin/tenants/:id/owner/status`

Request: `{ "status": "inactive" }` ou `{ "status": "active" }` (`binding` enum).
- Tenant inexistente → 404 `TENANT_NOT_FOUND`; sem owner → 404 `USER_NOT_FOUND`; status fora de `active|inactive` → 400.
- Atualiza status do owner (desativar = `inactive`; reativar = `active`). Login de owner inativo já é bloqueado pelo `AuthService.Login` existente (status do usuário); com tenant suspenso vale a spec 03.
- `200` com `UserResponse` atualizado.

## Persistência e invariantes

- Um owner por tenant: `UserRepository.FindOwnerByTenant(ctx, tenantID)` (novo método na interface + mock; consulta `WHERE tenant_id = $1 AND role = 'owner' LIMIT 1`).
- Migration `00024_users_one_owner_per_tenant.sql` (`-- +goose Up`/`Down`): índice único parcial `CREATE UNIQUE INDEX IF NOT EXISTS users_one_owner_per_tenant ON users(tenant_id) WHERE role = 'owner' AND tenant_id IS NOT NULL;` (Down: drop index). Violação `unique` no create → `409 CONFLICT` (corrida coberta). Nota: se a base tiver mais de um owner legado no mesmo tenant, a migration falha — limpeza manual necessária (documentar no arquivo).
- Criação/reset/status via `UserService` (métodos novos específicos, ex.: `CreateOwnerForTenant`, `ResetOwnerPassword`, `SetOwnerStatus`), reutilizando hash (`HashPassword`) e a checagem global de e-mail da spec 04. Não expor criação de owner pelo `UserService.Create` de tenant.
- `UserService.Update` existente com guarda de tenant funciona para owner (tenant não vazio); reset/status carregam owner via `FindOwnerByTenant` e atualizam com o `tenantID` do path.
- `super_admin` altera dados do tenant somente por estas rotas de gestão; não ganha acesso a rotas de tenant (spec 01).
- Swagger: anotações godoc nas quatro rotas e DTOs; regenerar artefatos.

## Erros

- 400 validação (nome/e-mail/senha/status inválidos; JSON inválido).
- 401 sem autenticação; 403 para usuário de tenant.
- 404 tenant inexistente/malformado; 404 owner não encontrado.
- 409 tenant já tem owner; 409 e-mail em uso em outro tenant/plataforma.
- Quota excedida conforme erro existente de `UserService.Create`.

## Testes

- Handler (unit, mocks): GET sem owner → 404; POST válido → 201 com role owner/status active/tenant do path; POST tenant inexistente → 404; POST com owner existente → 409; POST e-mail repetido em outro tenant (case-insensitive) → 409; POST senha curta/e-mail inválido → 400; PUT password válido → 200 e hash alterado (service test); PUT status inactive/active; status inválido → 400; tenant/admin token → 403.
- Service (unit): `CreateOwnerForTenant` valida tenant, owner único, e-mail global, limites e bcrypt; `ResetOwnerPassword`/`SetOwnerStatus` 404 sem owner; não permite alterar `role`.
- Repositório (integration): `FindOwnerByTenant`; índice parcial rejeita segundo owner no mesmo tenant (conflito mapeado a 409).
- Cross-tenant: `super_admin` cria owner no tenant B usando path B (tenant_id do body ignorado se enviado); owner de A não acessa rotas de plataforma (403); admin de A não altera owner de A via `/users` (403, spec 04) nem owner de B (404).
- Login do owner criado funciona com a senha inicial; após status `inactive`, login bloqueado; após reativar, funciona.

## Critérios de aceite

- `super_admin` cria o `owner` de um tenant com senha inicial; owner recebe acesso total ao tenant (wildcard já existente).
- Existe no máximo um owner por tenant; e-mail é único globalmente na aplicação.
- `super_admin` redefine senha e desativa/reativa o owner.
- Usuário de tenant recebe 403 nas rotas de owner de plataforma; admin do tenant não toca no owner via `/users`.
- Swagger atualizado; `go vet ./...`, `go build ./...`, `make test` passam.

## Fora do escopo

- Convite por e-mail/token; troca de senha obrigatória no primeiro login.
- Revogação de tokens do owner ao trocar senha/desativar.
- Criação de outros usuários pelo `super_admin`.
- UI (spec 06).
