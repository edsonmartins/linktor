# Spec 01 — Fundação do `super_admin` de plataforma

**Issue-mãe:** #13 — feat(admin): perfil de super administrador e gestão de tenants.
**Onda:** 1 (pré-requisito das demais specs da issue).
**Branch sugerido:** `feat/issue-13-super-admin-foundation`.

## Contexto

- Papéis atuais de tenant: `entity.UserRoleAgent|Supervisor|Admin|Owner` (`internal/domain/entity/user.go`). `SystemRolePermissions` (`internal/domain/entity/role.go`) é o RBAC por tenant; `owner` já tem `*`/`manage`.
- `users.tenant_id` é `UUID NOT NULL REFERENCES tenants(id)` (`createUsersTable` em `internal/infrastructure/database/postgres.go`). Migrations versionadas ficam em `internal/infrastructure/database/migrations/` (última: `00022`).
- Login (`AuthService.Login`) busca usuário por e-mail globalmente (`UserRepository.FindByEmail`). O JWT (`TokenClaims`) carrega `tenant_id`, `user_id`, `email`, `role`.
- Rotas autenticadas de tenant ficam no grupo `protected` (`cmd/server/main.go`), sob `authMiddleware.Authenticate()`. `/observability` está nesse grupo com `RequireRole("admin","owner")`.
- `ObservabilityRepository` e `ObservabilityService` filtram logs/stats/cleanup por `tenant_id`; `tenantID` vazio hoje gera query inválida (UUID).
- `Seed` (`internal/infrastructure/database/seed.go`) só roda quando `users` está vazia.
- `web/admin/src/lib/rbac.ts` espelha o gating atual (`owner`/`admin`).

## Objetivo

Ter um perfil de plataforma `super_admin`, sem vínculo de tenant, autenticável, que acessa apenas rotas de plataforma e é rejeitado nas rotas de tenant — e o inverso.

## Requisitos

### R1 — Identidade e persistência

- `entity.UserRoleSuperAdmin UserRole = "super_admin"`.
- `super_admin` não é papel de tenant: **não** entra em `SystemRoleNames()` nem em `SystemRolePermissions()` (o RBAC de tenant ignora esse papel; `Role.Has` do owner continua `*`).
- Representação em `entity.User`: `TenantID == ""` significa usuário de plataforma (sem tenant). `entity.User` mantém `TenantID string`.
- Migration `00023_super_admin_platform_user.sql` (`-- +goose Up` / `-- +goose Down`):
  - Up: `ALTER TABLE users ALTER COLUMN tenant_id DROP NOT NULL;`
  - Down: remove usuários `role = 'super_admin' AND tenant_id IS NULL` e restaura `SET NOT NULL` (destrutivo por natureza; documentar no arquivo).
- `UserRepository` (`internal/infrastructure/database/user_repo.go`):
  - SELECTs que podem ler usuário de plataforma (`FindByID`, `FindByEmail`) leem `COALESCE(tenant_id::text, '')` para `TenantID`.
  - `Create`: grava `NULL` quando `TenantID == ""` (não passar `""` para coluna UUID).
  - `Update`/`Delete`: guarda de tenant passa a aceitar plataforma: `tenant_id IS NOT DISTINCT FROM NULLIF($n, '')::uuid` (para tenant continua exigindo igualdade — INV-001 preservado; para `""` só casa com `tenant_id IS NULL`).
  - `FindByTenantAndEmail`, `FindByTenant`, `CountByTenant`, `FindAvailableAgents` inalterados (consultas por tenant nunca retornam plataforma).
- `UserRepository` interface e mocks (`pkg/testutil/mock_repos.go`, mocks de handlers/serviços) compilam com a nova semântica.

### R2 — Autenticação e JWT

- `super_admin` faz login pelo fluxo existente (`POST /api/v1/auth/login`); `FindByEmail` o encontra; `Claims.TenantID` é `""`, `Role` é `"super_admin"`.
- Refresh token preserva o mesmo comportamento (sem tenant).
- `AuthMiddleware.Authenticate` continua aceitando o JWT; `TenantIDKey` fica `""`.
- Seed/bootstrap: quando `SEED_SUPER_ADMIN_EMAIL` e `SEED_SUPER_ADMIN_PASSWORD` estiverem definidos, `Seed` garante **um** `super_admin` ativo com esse e-mail/senha (hash bcrypt), mesmo que a base já tenha usuários (executar antes do early-return de `users > 0`). Se o e-mail já pertencer a outro usuário, não cria/sobrescreve e loga erro; se as variáveis não estiverem definidas, não cria nada e loga aviso. Sem credencial padrão embutida. Idempotente (rodar novamente sem mudanças não duplica).

### R3 — Separação de grupos de rotas

- `cmd/server/main.go`:
  - Grupo autenticado comum (`authenticated`, com `Authenticate()` e rate limit): expõe apenas `GET/PUT /me`, `PUT /me/password` (rotas que não dependem de tenant) e registra os grupos abaixo.
  - Grupo `platform` (rotas de plataforma): `RequireRole("super_admin")`. `/observability` passa a exigir `super_admin`; `/admin/tenants` e `/admin/tenants/:id/owner` (specs 02 e 05) serão registrados aqui.
  - Grupo `protected` (rotas de tenant): aplica middleware `RequireTenantUser()` que aborta com **403 `FORBIDDEN`** quando `UserRoleKey == "super_admin"` ou `TenantIDKey == ""`. Mantém todas as rotas de tenant atuais e suas regras de papel.
- Resultado: tenant (`admin`, `owner`, `supervisor`, `agent`, `api`) em rota de plataforma → **403**; `super_admin` em rota de tenant → **403**. Sem sessão → **401**.

### R4 — Observabilidade de plataforma

- `/observability/*` exige `super_admin` (substitui `RequireRole("admin","owner")`).
- Como `super_admin` não tem tenant, `tenant_id` vazio passa a significar **escopo de plataforma** (todos os tenants) em:
  - `GetLogs` (`message_logs`): predicado de tenant só é adicionado quando `filter.TenantID != ""`.
  - `GetSystemStats` (mensagens, erros, canais, conversas, response time): idem, agrega todos os tenants quando `TenantID == ""`.
  - `CleanupOldLogs`: idem, remove logs antigos de todos os tenants quando `tenantID == ""`.
  - `GetErrorStats`/`GetMessageStats` usados por stats seguem a mesma regra.
- Endpoints de fila (`/observability/queue*`) não dependem de tenant.
- Os demais campos/filtros de query permanecem iguais; nenhum parâmetro novo obrigatório.
- Ajustar queries sem interpolar `""` em comparação UUID (usar `$n = ''` ou montar o predicado condicionalmente) e cobrir com testes de repositório.

## Erros

- `super_admin` em rota de tenant → 403 `FORBIDDEN`.
- Usuário de tenant (qualquer papel) em rota de plataforma → 403 `FORBIDDEN`.
- Sem token/token inválido → 401.
- Seed com e-mail já existente → não cria e registra erro; seed sem envs → não cria e registra aviso.

## Testes

- Domínio: `super_admin` fora de `SystemRoleNames`/`SystemRolePermissions`; `UserRoleSuperAdmin` serializado.
- Repositório (unit/integration): criar/ler/atualizar usuário com `tenant_id NULL` (`TenantID == ""`); `Update` de tenant A não altera usuário de tenant B nem usuário de plataforma; guarda de tenant preservada.
- Auth: login de `super_admin` (JWT com tenant vazio), refresh; seed/bootstrap idempotente com e sem envs, conflito de e-mail não sobrescreve.
- Middleware/rotas: token `super_admin` em `/observability/*` → 200 (handler chamado) e em rota de tenant (`/conversations`, `/tenant`, `/users`) → 403; token `admin`/`owner`/`agent` em `/observability/*` → 403; `RequireTenantUser` com tenant vazio → 403; `/me` funciona para `super_admin`.
- Observabilidade: repositório/serviço com `TenantID == ""` retorna dados de múltiplos tenants e cleanup remove de todos; com tenant preenchido mantém o filtro atual.

## Critérios de aceite

- `super_admin` existe como papel de plataforma sem tenant; migration aplica e reverte conforme documentado.
- `/observability` exige `super_admin`; usuário de tenant recebe 403; `super_admin` consulta logs/stats/cleanup em escopo de plataforma sem erro.
- `super_admin` recebe 403 em qualquer rota de tenant; `/me` continua funcionando.
- Seed/bootstrap cria `super_admin` apenas com credenciais explícitas via env.
- `go vet ./...`, `go build ./...` e testes da área verdes.

## Fora do escopo

- Endpoints de gestão de tenants e owner (specs 02 e 05).
- Bloqueio de tenant suspenso em login/webhooks/envios (spec 03).
- Regras de usuários/owner do tenant (spec 04).
- Alterações de UI (spec 06).
- Revalidação de tenant a cada request autenticado / revogação de JWT emitido.
