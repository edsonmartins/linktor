# Spec 04 — Regras de papéis e usuários do tenant

**Issue-mãe:** #13 — feat(admin): perfil de super administrador e gestão de tenants.
**Onda:** 2 (paralela a 02 e 03; sem dependência de rotas de plataforma).
**Branch sugerido:** `feat/issue-13-tenant-role-guards`.

## Contexto

- Rotas `/users` (`cmd/server/main.go`) exigem `RequireRole("admin", "owner")` e são escopadas pelo `tenant_id` da sessão.
- `CreateUserRequest` (`internal/api/handlers/user.go`) valida `role` com `oneof=agent supervisor admin` — já não cria `owner`, mas `UpdateUserRequest` não valida `role` e aceita qualquer string.
- `UserHandler.Update` usa `UpdateForTenant` (404 se de outro tenant); `Delete` usa `DeleteForTenant`.
- `UserService.Create` (`internal/application/service/user.go`) checa e-mail duplicado só no tenant (`FindByTenantAndEmail`) e limites do plano.
- `SystemRolePermissions`: `owner` = `{"*", "manage"}` (acesso total); `admin` = manage em todos os recursos do tenant.
- Login busca por e-mail globalmente, mas o banco só garante `UNIQUE(tenant_id, email)`. Decisão aprovada: e-mail único **global na aplicação** na criação de usuário.
- `super_admin` pode redefinir senha e desativar o owner (spec 05, rotas de plataforma).

## Objetivo

Garantir que `owner` seja dono do tenant com acesso total e que `admin` atue por delegação sem conseguir criar, editar, desativar ou mudar o papel do `owner`; impedir qualquer promoção a `owner`/`super_admin` pelas rotas de tenant; e impedir e-mails duplicados entre tenants.

## Requisitos

### R1 — Criação de usuário no tenant (`POST /users`)

- Papéis permitidos: `admin`, `supervisor`, `agent` — tanto para requisitante `owner` quanto `admin` (delegação). Qualquer outro valor (`owner`, `super_admin`, vazio, desconhecido) → **400** (validação de binding e também no service, defesa em profundidade).
- `owner` continua podendo criar os três papéis (acesso total via `*` de `SystemRolePermissions`, já existente — sem mudança no RBAC).
- E-mail: normalizar `strings.ToLower(strings.TrimSpace(email))` na criação; verificar **globalmente** com `UserRepository.FindByEmail` (não apenas `FindByTenantAndEmail`). Se existir em qualquer tenant (ou plataforma) → **409 `CONFLICT` "Email already in use"**. Manter checagem de limites do plano/tenant como hoje.
- Para o login funcionar com e-mail em qualquer caixa após a normalização, `FindByEmail` compara `LOWER(email) = LOWER($1)` (e `AuthService.Login` faz trim no e-mail recebido); a mesma consulta case-insensitive é usada na checagem de unicidade. Dados legados não são alterados.
- O usuário criado recebe o `tenant_id` da sessão; nunca aceitar `tenant_id` no body.

### R2 — Atualização/remoção no tenant (`PUT/DELETE /users/:id`)

- Se o usuário-alvo tem `role == owner`: qualquer `PUT` ou `DELETE` via `/users` → **403 `FORBIDDEN` `"Owner account is managed by platform"`** (para `admin` e também para `owner`; edições do próprio owner ficam em `/me` e `/me/password`; senha/status do owner são geridos pelo `super_admin` na spec 05).
- `PUT /users/:id`:
  - `role` presente deve ser `admin|supervisor|agent`; `owner`, `super_admin` ou qualquer outro → **400**. Não é possível atribuir `owner` nem `super_admin` pelas rotas de tenant.
  - `status` presente: `active|inactive|suspended` (enum existente); valores inválidos → 400 (validar, hoje não valida).
  - Demais campos (`name`, `avatar_url`) como hoje.
- `DELETE /users/:id`: não pode apagar `owner` (403 acima); auto-deleção continua bloqueada como hoje. Tenant de outro tenant → **404** (comportamento atual preservado).
- Nenhum usuário de tenant (`admin`/`owner`/outros) pode criar, promover, editar, desativar ou apagar `super_admin`; `super_admin` não tem tenant e não aparece em `/users` (consultas por tenant).
- Ator sem papel `admin`/`owner` continua recebendo 403 pelo middleware existente.

### R3 — E-mail único global (aplicação)

- `UserService.Create` usa a checagem global descrita em R1 (substitui a checagem por tenant). Um método/helper compartilhado (ex.: `ensureEmailAvailable`) deve ser reutilizado pela criação de owner da spec 05 para manter a mesma regra (case-insensitive após normalização).
- Sem migration/índice único global: dados legados eventualmente duplicados permanecem; a regra vale para novas criações. Não normalizar/alterar e-mails já existentes.
- `UpdateUserInput` não altera e-mail hoje; não adicionar edição de e-mail.

## Erros

- Criar/atualizar com papel proibido → 400 `VALIDATION_ERROR`.
- Criar com e-mail já existente (qualquer tenant) → 409 `CONFLICT`.
- `PUT/DELETE` em owner via `/users` → 403 `FORBIDDEN`.
- Usuário de outro tenant → 404 (mantido).
- Sem papel admin/owner → 403 (middleware mantido).

## Testes

- Handler (unit, mocks): `POST /users` com `role=owner`/`super_admin` → 400; com `admin|supervisor|agent` → 201; `PUT` com `role=owner`/`super_admin` → 400; `PUT` em alvo owner → 403 sem chamar update; `DELETE` em alvo owner → 403; status inválido → 400; `PUT` em usuário de outro tenant → 404.
- Service (unit): `Create` rejeita papel fora de `admin|supervisor|agent` (defesa); e-mail duplicado no mesmo tenant → 409; e-mail duplicado em **outro** tenant → 409; e-mail com caixa diferente/espaços → normalizado e conflitado; `Create` de owner via service de tenant rejeitado; `UpdateForTenant`/`DeleteForTenant` em owner retornam 403 (ou regra aplicada no handler + service; cobrir ambos se possível).
- Cross-tenant: admin do tenant A em `/users/:id` do tenant B → 404; listagem de `/users` continua só do tenant da sessão.
- Regressão: `owner` cria `admin`, `supervisor`, `agent` com sucesso.

## Critérios de aceite

- `owner` do tenant cria usuários `admin`, `supervisor` e `agent` do seu tenant.
- `admin` não cria, edita, desativa nem altera o papel do `owner`.
- Ninguém cria ou promove `owner`/`super_admin` pelas rotas de tenant.
- E-mail já usado em qualquer tenant retorna 409 na criação.
- Testes verdes; `go vet ./...`, `go build ./...`, `make test` passam.

## Fora do escopo

- Rotas de plataforma de criação/reset/desativação do owner (spec 05).
- Revogação de sessão/token ao desativar usuário.
- Unicidade global no banco/migração de duplicados legados.
- UI (spec 06).
