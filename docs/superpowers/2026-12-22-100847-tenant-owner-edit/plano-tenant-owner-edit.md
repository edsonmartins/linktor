# Edição de nome e e-mail do owner do tenant — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Permitir que o `super_admin` altere nome e e-mail do owner de um tenant via `PUT /admin/tenants/:id/owner` e dialog na seção Owner, mantendo unicidade global de e-mail e as guardas existentes.

**Architecture:** `UserService.UpdateOwnerForTenant` reutiliza `GetOwnerForTenant` e delega a `UpdateProfileNameEmail` a verificação de unicidade global e o UPDATE escopado por `tenant_id`, na mesma transação sob `lockEmail`. `PlatformOwnerHandler` ganha DTO, rota PUT e godoc; o front adiciona tipo, chamada de API, dialog em `owner-section.tsx` e chaves i18n nos três locales.

**Tech Stack:** Go, Gin, testify, pgx/v5, PostgreSQL 16, swag v1.16.4; Next.js, React Query, next-intl, TypeScript.

## Global Constraints

- Fonte da verdade: `docs/superpowers/2026-12-22-100847-tenant-owner-edit/spec-tenant-owner-edit.md`.
- Base `/api/v1`. A rota nova é montada em `PlatformOwnerHandler.Register` (`g.PUT("", h.Update)`), que já é chamado por `registerOwnerRoutes(groups.platform, ...)` em `cmd/server/main.go`; portanto herda `Authenticate` + `RequireRole("super_admin")` + `RequirePlatformScope` e o `main.go` não muda.
- Request `{ "name": "...", "email": "..." }`, ambos obrigatórios (`binding:"required"`), e-mail com `binding:"required,email"`; sem senha no body. Validações espelhando `CreateOwnerForTenant`: `name` trim não vazio; e-mail normalizado `lower(trim(...))`. Resposta `200` com `UserResponse` do owner atualizado (sem hash). Não altera role, status nem senha.
- Erros: `400` nome vazio, e-mail inválido, JSON malformado; `401` sem autenticação; `403` usuário de tenant; `404 TENANT_NOT_FOUND` (tenant inexistente/malformado) e `404 USER_NOT_FOUND` ("Owner not found") para tenant sem owner; `409 CONFLICT` `"Email already in use"` só quando o e-mail normalizado pertence a **outro** usuário (comparação por ID; o próprio owner pode manter o e-mail atual). Serializar com `Create` pelo mesmo lock transacional, sem nova constraint de banco.
- O UPDATE de `UpdateProfileNameEmail` é estritamente escopado por tenant: `WHERE id = $1 AND tenant_id = $2`, sem `NULLIF`/`IS NOT DISTINCT FROM` que aceite `tenant_id IS NULL`; usuários de plataforma (tenant nulo) nunca são alterados por ele.
- Unicidade global no update não pode depender de `FindByEmail` (que retorna apenas uma linha e pode devolver o próprio owner quando há duplicado legado): após adquirir `lockEmail`, consultar `EXISTS` com `LOWER(email) = $1 AND id <> $2` usando a chave normalizada do lock e o ID do owner, cobrindo todos os tenants, plataforma e duplicados legados.
- Fora do escopo: owner editar a própria conta; alteração de role/status/senha por este endpoint; transferência/remoção de owner; constraint global de unicidade de e-mail no banco.
- i18n: todo texto novo em `pt-BR.json`, `en.json` e `es.json` (spec 06 R5; `en.json` é o locale fixado pelos e2e). Reutilizar `common.edit`, `common.save`, `common.cancel`, `tenants.owner.errors.*`.
- TypeScript: sempre `npx tsc --noEmit --incremental false` (o `tsconfig.json` tem `incremental: true`; sem `--incremental false` o comando gera `.tsbuildinfo`).
- Lint do frontend: o usuário aprovou, via agente principal, substituir o critério de build/lint da spec (linha 95) por `npx tsc --noEmit --incremental false` + `npm run build`. `web/admin/package.json` não possui script nem dependência de lint; o `make lint` da raiz só executa `golangci-lint run`.
- Um arquivo por task; somente o controlador commita, serialmente, o arquivo de `Files:` após o relato do implementador e antes da revisão da task. Usar `gofmt -w` somente no Go escrito; nunca editar Swagger gerado manualmente.
- Frontend sem harness novo: verificação por `cd web/admin; npx tsc --noEmit --incremental false` e probes Node sem escrita; não criar testes de componente/e2e.
- Integração (`-tags=integration`) exige Postgres exclusivo local; `platformDB` cria/derruba um banco próprio via `postgres`. Preparar o ambiente no PowerShell antes da task de integração e não rodar a suíte integration inteira:

```powershell
$env:LINKTOR_DATABASE_HOST='127.0.0.1'
$env:LINKTOR_DATABASE_PORT='55473'
$env:LINKTOR_DATABASE_DATABASE='linktor_owner_edit_test'
$env:LINKTOR_DATABASE_USER='linktor'
$env:LINKTOR_DATABASE_PASSWORD=[guid]::NewGuid().ToString()
$cid=docker run -d --rm -p 127.0.0.1:55473:5432 -e POSTGRES_DB=linktor_owner_edit_test -e POSTGRES_USER=linktor -e "POSTGRES_PASSWORD=$env:LINKTOR_DATABASE_PASSWORD" pgvector/pgvector:pg16
if ($LASTEXITCODE -ne 0) { throw 'Não iniciar testes sem container exclusivo' }
docker exec $cid pg_isready -h 127.0.0.1 -U linktor -d linktor_owner_edit_test
```

Exigir `accepting connections`; ao final, `docker stop $cid` apenas para o ID desta execução.

### Mapa de arquivos

| Task | Arquivo | Responsabilidade |
|---|---|---|
| 1 | `internal/infrastructure/database/user_repo.go` | unicidade + UPDATE escopado por tenant sob `lockEmail` |
| 2 | `pkg/testutil/mock_user_repo.go` | mock de `UpdateProfileNameEmail` |
| 3 | `web/admin/src/types/index.ts` | `UpdateTenantOwnerInput` |
| 4–6 | `web/admin/src/i18n/locales/{pt-BR,en,es}.json` | chaves `editTitle` e `updated` |
| 7 | `internal/domain/repository/user.go` | contrato de `UpdateProfileNameEmail` |
| 8 | `web/admin/src/lib/api.ts` | `tenantsApi.updateOwner` |
| 9 | `internal/infrastructure/database/owner_repo_integration_test.go` | integração de unicidade, update e guarda de plataforma |
| 10 | `internal/application/service/user.go` | `UpdateOwnerForTenant` |
| 11 | `web/admin/src/app/(dashboard)/tenants/components/owner-section.tsx` | botão + dialog de edição |
| 12 | `internal/application/service/owner_test.go` | testes unitários do service |
| 13 | `internal/api/handlers/platform_owner.go` | DTO, rota PUT, handler, godoc |
| 14 | `internal/api/handlers/platform_owner_test.go` | contrato HTTP do PUT |
| 15–17 | `docs/{docs.go,swagger.json,swagger.yaml}` | Swagger regenerado |

---

## Phase 1: Persistência, mock, tipos e i18n

> **Execution:** non-blocking — level 1 of the dependency graph. 6 tasks, one subagent each, dispatched as they become available.

### Task 1: Repositório - UpdateProfileNameEmail transacional

**Depends on:** []

**Files:**
- Modify: `internal/infrastructure/database/user_repo.go`

**Verify:** `go vet ./internal/infrastructure/database` e `go doc ./internal/infrastructure/database UserRepository.UpdateProfileNameEmail` - esperado exit 0 e a assinatura. A prova de comportamento é a Task 9.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `internal/infrastructure/database/user_repo.go` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: `PostgresDB.Pool`, `pkg/errors` (já importado como `errors`), `lockEmail(ctx context.Context, tx pgx.Tx, email string) (string, error)` de `Create` e padrão de `UpdatePassword` para `RowsAffected() == 0` → `ErrCodeUserNotFound`.
- Produces:
  - `func (r *UserRepository) UpdateProfileNameEmail(ctx context.Context, id, tenantID, name, email string) error` — `UPDATE users SET name = $3, email = $4, updated_at = now() WHERE id = $1 AND tenant_id = $2`.

- [ ] **Step 1: Registrar o baseline (método ausente)**

Run: `go vet ./internal/infrastructure/database; go doc ./internal/infrastructure/database UserRepository.UpdateProfileNameEmail`
Expected: `go vet` exit 0; `go doc` falha (método inexistente).

- [ ] **Step 2: Adicionar `UpdateProfileNameEmail` após `UpdatePassword`**

Como em `Create`, consultar em instrução separada após adquirir o lock, usando a mesma transação até o commit. O `WHERE` estrito nunca casa com `tenant_id IS NULL`.

```go
// UpdateProfileNameEmail serializes email changes with creates and other updates.
func (r *UserRepository) UpdateProfileNameEmail(ctx context.Context, id, tenantID, name, email string) error {
	if tenantID == "" {
		return errors.New(errors.ErrCodeUserNotFound, "user not found")
	}
	tx, err := r.db.Pool.Begin(ctx)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update profile")
	}
	defer tx.Rollback(ctx)

	key, err := lockEmail(ctx, tx, email)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to lock email")
	}
	var taken bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM users WHERE LOWER(email) = $1 AND id <> $2
	)`, key, id).Scan(&taken); err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to check email")
	}
	if taken {
		return errors.New(errors.ErrCodeConflict, "Email already in use")
	}

	result, err := tx.Exec(ctx, `
		UPDATE users SET name = $3, email = $4, updated_at = now()
		WHERE id = $1 AND tenant_id = $2
	`, id, tenantID, name, key)

	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update profile")
	}

	if result.RowsAffected() == 0 {
		return errors.New(errors.ErrCodeUserNotFound, "user not found")
	}

	if err := tx.Commit(ctx); err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to commit profile update")
	}
	return nil
}
```

- [ ] **Step 3: Rodar a verificação**

Run: `go vet ./internal/infrastructure/database; go doc ./internal/infrastructure/database UserRepository.UpdateProfileNameEmail`
Expected: exit 0 e a assinatura exibida.

### Task 2: Mock do repositório - UpdateProfileNameEmail

**Depends on:** []

**Files:**
- Modify: `pkg/testutil/mock_user_repo.go`

**Verify:** `go test -count=1 ./pkg/testutil -run '^TestMockOwner$'` e `go doc ./pkg/testutil MockUserRepository.UpdateProfileNameEmail` - esperado PASS e a assinatura. O comportamento é exercitado pela Task 12.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `pkg/testutil/mock_user_repo.go` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: `MockUserRepository.Users`, `MockUserRepository.ReturnError`, `errors.New`, `strings` e `time` (já importados no arquivo).
- Produces:
  - `func (m *MockUserRepository) UpdateProfileNameEmail(ctx context.Context, id, tenantID, name, email string) error` - `ReturnError` se definido; `ErrCodeUserNotFound` para tenant vazio, divergente ou usuário ausente; `ErrCodeConflict` se outro ID usa o e-mail; senão altera `Name`, `Email` e `UpdatedAt`.

- [ ] **Step 1: Registrar o baseline (método ausente)**

Run: `go test -count=1 ./pkg/testutil -run '^TestMockOwner$'; go doc ./pkg/testutil MockUserRepository.UpdateProfileNameEmail`
Expected: teste PASS; `go doc` falha (método inexistente).

- [ ] **Step 2: Adicionar `UpdateProfileNameEmail` após `UpdatePassword`**

```go
func (m *MockUserRepository) UpdateProfileNameEmail(ctx context.Context, id, tenantID, name, email string) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	user, ok := m.Users[id]
	if tenantID == "" || !ok || user.TenantID != tenantID {
		return errors.New(errors.ErrCodeUserNotFound, "user not found")
	}
	email = strings.ToLower(strings.TrimSpace(email))
	for _, u := range m.Users {
		if u.ID != id && strings.EqualFold(u.Email, email) {
			return errors.New(errors.ErrCodeConflict, "Email already in use")
		}
	}
	user.Name = name
	user.Email = email
	user.UpdatedAt = time.Now()
	return nil
}
```

- [ ] **Step 3: Rodar a verificação**

Run: `go test -count=1 ./pkg/testutil -run '^TestMockOwner$'; go doc ./pkg/testutil MockUserRepository.UpdateProfileNameEmail`
Expected: PASS e a assinatura exibida.

### Task 3: Tipo UpdateTenantOwnerInput

**Depends on:** []

**Files:**
- Modify: `web/admin/src/types/index.ts`

**Verify:** `cd web/admin; npx tsc --noEmit --incremental false` e probe `node -e "const s=require('fs').readFileSync('src/types/index.ts','utf8');if(!s.includes('export interface UpdateTenantOwnerInput'))process.exit(1);console.log('TYPES_OK')"` — esperado exit 0, sem saída do tsc, e `TYPES_OK`.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/types/index.ts` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: tipos existentes `TenantOwner` e `CreateTenantOwnerInput` no mesmo arquivo.
- Produces: `export interface UpdateTenantOwnerInput { name: string; email: string }`.

- [ ] **Step 1: Registrar o baseline (tipo ausente)**

Run: `cd web/admin; npx tsc --noEmit --incremental false; node -e "const s=require('fs').readFileSync('src/types/index.ts','utf8');if(!s.includes('export interface UpdateTenantOwnerInput'))process.exit(1);console.log('TYPES_OK')"`
Expected: tsc exit 0; probe exit 1 (interface ainda ausente).

- [ ] **Step 2: Adicionar a interface logo após `CreateTenantOwnerInput`**

```ts
export interface UpdateTenantOwnerInput {
  name: string
  email: string
}
```

- [ ] **Step 3: Rodar a verificação**

Run: `cd web/admin; npx tsc --noEmit --incremental false; node -e "const s=require('fs').readFileSync('src/types/index.ts','utf8');if(!s.includes('export interface UpdateTenantOwnerInput'))process.exit(1);console.log('TYPES_OK')"`
Expected: tsc exit 0 sem saída; probe imprime `TYPES_OK`.

### Task 4: i18n pt-BR — chaves de edição do owner

**Depends on:** []

**Files:**
- Modify: `web/admin/src/i18n/locales/pt-BR.json`

**Verify:** probe `cd web/admin; node -e "const j=require('./src/i18n/locales/pt-BR.json');const o=j.tenants.owner;if(o.editTitle!=='Editar owner'||o.updated!=='Owner atualizado'||j.common.edit!=='Editar'||j.common.save!=='Salvar'||j.common.cancel!=='Cancelar'||typeof o.errors.nameRequired!=='string'||typeof o.errors.emailInvalid!=='string')process.exit(1);console.log('PTBR_I18N_OK')"` — esperado `PTBR_I18N_OK`.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/i18n/locales/pt-BR.json` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: `tenants.owner.reactivated` existente; `common.edit`, `common.save`, `common.cancel` e `tenants.owner.errors.*` já existentes.
- Produces: chaves `tenants.owner.editTitle` = `"Editar owner"` e `tenants.owner.updated` = `"Owner atualizado"`.

- [ ] **Step 1: Registrar o baseline (chaves ausentes)**

Run: `cd web/admin; node -e "const j=require('./src/i18n/locales/pt-BR.json');const o=j.tenants.owner;if(o.editTitle!=='Editar owner'||o.updated!=='Owner atualizado'||j.common.edit!=='Editar'||j.common.save!=='Salvar'||j.common.cancel!=='Cancelar'||typeof o.errors.nameRequired!=='string'||typeof o.errors.emailInvalid!=='string')process.exit(1);console.log('PTBR_I18N_OK')"`
Expected: exit 1 (chaves ausentes).

- [ ] **Step 2: Inserir as duas chaves logo após `"reactivated"` da seção `tenants.owner`**

Bloco resultante (a partir da linha `"reactivated"`):

```json
      "reactivated": "Owner reativado",
      "editTitle": "Editar owner",
      "updated": "Owner atualizado",
      "loadError": "Não foi possível carregar o owner.",
```

- [ ] **Step 3: Rodar a verificação**

Run: `cd web/admin; node -e "const j=require('./src/i18n/locales/pt-BR.json');const o=j.tenants.owner;if(o.editTitle!=='Editar owner'||o.updated!=='Owner atualizado'||j.common.edit!=='Editar'||j.common.save!=='Salvar'||j.common.cancel!=='Cancelar'||typeof o.errors.nameRequired!=='string'||typeof o.errors.emailInvalid!=='string')process.exit(1);console.log('PTBR_I18N_OK')"`
Expected: `PTBR_I18N_OK`.

### Task 5: i18n en — chaves de edição do owner

**Depends on:** []

**Files:**
- Modify: `web/admin/src/i18n/locales/en.json`

**Verify:** probe `cd web/admin; node -e "const j=require('./src/i18n/locales/en.json');const o=j.tenants.owner;if(o.editTitle!=='Edit owner'||o.updated!=='Owner updated'||j.common.edit!=='Edit'||j.common.save!=='Save'||j.common.cancel!=='Cancel'||typeof o.errors.nameRequired!=='string'||typeof o.errors.emailInvalid!=='string')process.exit(1);console.log('EN_I18N_OK')"` — esperado `EN_I18N_OK`.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/i18n/locales/en.json` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: `tenants.owner.reactivated` existente; `common.edit`, `common.save`, `common.cancel` e `tenants.owner.errors.*` já existentes.
- Produces: chaves `tenants.owner.editTitle` = `"Edit owner"` e `tenants.owner.updated` = `"Owner updated"`.

- [ ] **Step 1: Registrar o baseline (chaves ausentes)**

Run: `cd web/admin; node -e "const j=require('./src/i18n/locales/en.json');const o=j.tenants.owner;if(o.editTitle!=='Edit owner'||o.updated!=='Owner updated'||j.common.edit!=='Edit'||j.common.save!=='Save'||j.common.cancel!=='Cancel'||typeof o.errors.nameRequired!=='string'||typeof o.errors.emailInvalid!=='string')process.exit(1);console.log('EN_I18N_OK')"`
Expected: exit 1 (chaves ausentes).

- [ ] **Step 2: Inserir as duas chaves logo após `"reactivated"` da seção `tenants.owner`**

Bloco resultante (a partir da linha `"reactivated"`):

```json
      "reactivated": "Owner reactivated",
      "editTitle": "Edit owner",
      "updated": "Owner updated",
      "loadError": "Could not load owner.",
```

- [ ] **Step 3: Rodar a verificação**

Run: `cd web/admin; node -e "const j=require('./src/i18n/locales/en.json');const o=j.tenants.owner;if(o.editTitle!=='Edit owner'||o.updated!=='Owner updated'||j.common.edit!=='Edit'||j.common.save!=='Save'||j.common.cancel!=='Cancel'||typeof o.errors.nameRequired!=='string'||typeof o.errors.emailInvalid!=='string')process.exit(1);console.log('EN_I18N_OK')"`
Expected: `EN_I18N_OK`.

### Task 6: i18n es — chaves de edição do owner

**Depends on:** []

**Files:**
- Modify: `web/admin/src/i18n/locales/es.json`

**Verify:** probe `cd web/admin; node -e "const j=require('./src/i18n/locales/es.json');const o=j.tenants.owner;if(o.editTitle!=='Editar owner'||o.updated!=='Owner actualizado'||j.common.edit!=='Editar'||j.common.save!=='Guardar'||j.common.cancel!=='Cancelar'||typeof o.errors.nameRequired!=='string'||typeof o.errors.emailInvalid!=='string')process.exit(1);console.log('ES_I18N_OK')"` — esperado `ES_I18N_OK`.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/i18n/locales/es.json` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: `tenants.owner.reactivated` existente; `common.edit`, `common.save`, `common.cancel` e `tenants.owner.errors.*` já existentes.
- Produces: chaves `tenants.owner.editTitle` = `"Editar owner"` e `tenants.owner.updated` = `"Owner actualizado"`.

- [ ] **Step 1: Registrar o baseline (chaves ausentes)**

Run: `cd web/admin; node -e "const j=require('./src/i18n/locales/es.json');const o=j.tenants.owner;if(o.editTitle!=='Editar owner'||o.updated!=='Owner actualizado'||j.common.edit!=='Editar'||j.common.save!=='Guardar'||j.common.cancel!=='Cancelar'||typeof o.errors.nameRequired!=='string'||typeof o.errors.emailInvalid!=='string')process.exit(1);console.log('ES_I18N_OK')"`
Expected: exit 1 (chaves ausentes).

- [ ] **Step 2: Inserir as duas chaves logo após `"reactivated"` da seção `tenants.owner`**

Bloco resultante (a partir da linha `"reactivated"`):

```json
      "reactivated": "Owner reactivado",
      "editTitle": "Editar owner",
      "updated": "Owner actualizado",
      "loadError": "No se pudo cargar el owner.",
```

- [ ] **Step 3: Rodar a verificação**

Run: `cd web/admin; node -e "const j=require('./src/i18n/locales/es.json');const o=j.tenants.owner;if(o.editTitle!=='Editar owner'||o.updated!=='Owner actualizado'||j.common.edit!=='Editar'||j.common.save!=='Guardar'||j.common.cancel!=='Cancelar'||typeof o.errors.nameRequired!=='string'||typeof o.errors.emailInvalid!=='string')process.exit(1);console.log('ES_I18N_OK')"`
Expected: `ES_I18N_OK`.

## Phase 2: Contrato de repositório e API client

> **Execution:** non-blocking — level 2 of the dependency graph. 2 tasks, one subagent each, dispatched as they become available.

### Task 7: Contrato UserRepository - UpdateProfileNameEmail

**Depends on:** [1, 2]

**Files:**
- Modify: `internal/domain/repository/user.go`

**Verify:** `go build ./...` e `go vet ./...` e `go doc ./internal/domain/repository UserRepository.UpdateProfileNameEmail` - esperado exit 0 em todos e a assinatura exibida.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `internal/domain/repository/user.go` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: implementação concreta da Task 1 (`*database.UserRepository`) e mock da Task 2 (`*testutil.MockUserRepository`), para que ambos continuem satisfazendo a interface.
- Produces: método na interface `repository.UserRepository`:
  - `UpdateProfileNameEmail(ctx context.Context, id, tenantID, name, email string) error`

- [ ] **Step 1: Registrar o baseline (método ausente na interface)**

Run: `go build ./...; go vet ./...; go doc ./internal/domain/repository UserRepository.UpdateProfileNameEmail`
Expected: `go build` e `go vet` exit 0; `go doc` falha (método ausente na interface).

- [ ] **Step 2: Adicionar o método à interface, após `UpdatePassword`**

```go
	// UpdateProfileNameEmail checks global email uniqueness and updates the tenant user atomically.
	UpdateProfileNameEmail(ctx context.Context, id, tenantID, name, email string) error
```

- [ ] **Step 3: Rodar a verificação**

Run: `go build ./...; go vet ./...; go doc ./internal/domain/repository UserRepository.UpdateProfileNameEmail`
Expected: exit 0 em todos; `go doc` imprime a assinatura.

### Task 8: API client — tenantsApi.updateOwner

**Depends on:** [3]

**Files:**
- Modify: `web/admin/src/lib/api.ts`

**Verify:** `cd web/admin; npx tsc --noEmit --incremental false` e probe `node -e "const s=require('fs').readFileSync('src/lib/api.ts','utf8');for(const k of ['UpdateTenantOwnerInput','updateOwner: (tenantId: string, input: UpdateTenantOwnerInput)','api.put<TenantOwner>']){if(!s.includes(k))process.exit(1)}console.log('TENANTS_API_OK')"` — esperado exit 0 e `TENANTS_API_OK`.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/lib/api.ts` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: `UpdateTenantOwnerInput` (Task 3); `TenantOwner` e `api.put<T>` já existentes.
- Produces: `tenantsApi.updateOwner: (tenantId: string, input: UpdateTenantOwnerInput) => Promise<TenantOwner>` via `api.put<TenantOwner>('/admin/tenants/${tenantId}/owner', input)`.

- [ ] **Step 1: Registrar o baseline (método ausente)**

Run: `cd web/admin; npx tsc --noEmit --incremental false; node -e "const s=require('fs').readFileSync('src/lib/api.ts','utf8');for(const k of ['UpdateTenantOwnerInput','updateOwner: (tenantId: string, input: UpdateTenantOwnerInput)','api.put<TenantOwner>']){if(!s.includes(k))process.exit(1)}console.log('TENANTS_API_OK')"`
Expected: tsc exit 0; probe exit 1 (método/import ausentes).

- [ ] **Step 2: Importar o tipo e adicionar o método em `tenantsApi`**

No bloco `import type { ... } from '@/types'`, adicionar `UpdateTenantOwnerInput,` após `UpdateTenantInput,`. Em `tenantsApi`, logo após `createOwner`:

```ts
  updateOwner: (tenantId: string, input: UpdateTenantOwnerInput) =>
    api.put<TenantOwner>(`/admin/tenants/${tenantId}/owner`, input),
```

- [ ] **Step 3: Rodar a verificação**

Run: `cd web/admin; npx tsc --noEmit --incremental false; node -e "const s=require('fs').readFileSync('src/lib/api.ts','utf8');for(const k of ['UpdateTenantOwnerInput','updateOwner: (tenantId: string, input: UpdateTenantOwnerInput)','api.put<TenantOwner>']){if(!s.includes(k))process.exit(1)}console.log('TENANTS_API_OK')"`
Expected: tsc exit 0 sem saída; probe imprime `TENANTS_API_OK`.

## Phase 3: Integração, service e UI de edição

> **Execution:** non-blocking — level 3 of the dependency graph. 3 tasks, one subagent each, dispatched as they become available.

### Task 9: Teste de integração do repositório

**Depends on:** [7]

**Files:**
- Modify: `internal/infrastructure/database/owner_repo_integration_test.go`

**Verify:** `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestOwnerRepository_UpdateProfileNameEmail$'` (com `LINKTOR_DATABASE_*` do Postgres exclusivo descrito em Global Constraints) — esperado PASS.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `internal/infrastructure/database/owner_repo_integration_test.go` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: `UpdateProfileNameEmail(ctx context.Context, id, tenantID, name, email string) error` (Tasks 1 e 7); `lockEmail`, helpers `platformDB(t, 24)`, `seedBareTenant(t, ctx, db)`, `app "github.com/msgfy/linktor/pkg/errors"`, `entity`, `uuid`, `require` já usados no pacote.
- Produces: `func TestOwnerRepository_UpdateProfileNameEmail(t *testing.T)` — prova unicidade excluindo o próprio ID (inclusive duplicado legado que `FindByEmail` devolveria como o owner e usuário de plataforma), alteração de name/email/`updated_at` preservando os demais campos, isolamento do outro tenant, `ErrCodeUserNotFound` para `id`/`tenant_id` errados e que usuário de plataforma (`tenant_id IS NULL`) não é alterado.

- [ ] **Step 1: Importar `time` e adicionar a função ao final do arquivo**

Ordenar os UUIDs canônicos antes de atribuir os tenants. Para provar a serialização de dois updates, reter o lock até ambos esperarem pela mesma chave, como em `internal/infrastructure/database/platform_user_integration_test.go` (`TestPlatformUserRepository_CreateWaitsForEmailLock`). Exigir um sucesso, um 409 e uma única linha com o e-mail disputado.

```go
func TestOwnerRepository_UpdateProfileNameEmail(t *testing.T) {
	ctx, db := t.Context(), platformDB(t, 24)
	r := NewUserRepository(db)
	a, b := seedBareTenant(t, ctx, db), seedBareTenant(t, ctx, db)
	if a > b {
		a, b = b, a
	}
	owner := entity.NewUser(a, "owner@test.org", "hash", "Owner", entity.UserRoleOwner)
	owner.ID = uuid.NewString()
	require.NoError(t, r.Create(ctx, owner))
	other := entity.NewUser(b, "other@test.org", "hash", "Other", entity.UserRoleOwner)
	other.ID = uuid.NewString()
	require.NoError(t, r.Create(ctx, other))
	platform := entity.NewUser("", "root@test.org", "hash", "Root", entity.UserRoleSuperAdmin)
	platform.ID = uuid.NewString()
	require.NoError(t, r.Create(ctx, platform))

	conflict := func(err error) {
		t.Helper()
		var ae *app.AppError
		require.ErrorAs(t, err, &ae)
		require.Equal(t, app.ErrCodeConflict, ae.Code)
		require.Equal(t, 409, ae.StatusCode)
		require.Equal(t, "Email already in use", ae.Message)
	}
	require.NoError(t, r.UpdateProfileNameEmail(ctx, owner.ID, a, "Owner", owner.Email))
	for _, email := range []string{"OTHER@test.org", " ROOT@test.org "} {
		conflict(r.UpdateProfileNameEmail(ctx, owner.ID, a, "Rejected", email))
	}

	_, err := db.Pool.Exec(ctx, `UPDATE users SET updated_at = now() - interval '1 hour' WHERE id = $1`, owner.ID)
	require.NoError(t, err)
	before, err := r.FindByID(ctx, owner.ID)
	require.NoError(t, err)
	require.Equal(t, "Owner", before.Name)
	require.Equal(t, owner.Email, before.Email)

	require.NoError(t, r.UpdateProfileNameEmail(ctx, owner.ID, a, "Renamed", "new@test.org"))
	got, err := r.FindByID(ctx, owner.ID)
	require.NoError(t, err)
	require.Equal(t, "Renamed", got.Name)
	require.Equal(t, "new@test.org", got.Email)
	require.True(t, got.UpdatedAt.After(before.UpdatedAt))
	require.Equal(t, before.PasswordHash, got.PasswordHash)
	require.Equal(t, before.Role, got.Role)
	require.Equal(t, before.Status, got.Status)

	otherGot, err := r.FindByID(ctx, other.ID)
	require.NoError(t, err)
	require.Equal(t, "Other", otherGot.Name)
	require.Equal(t, "other@test.org", otherGot.Email)

	// FindByEmail escolhe o owner por a < b, mas o UPDATE deve detectar o outro ID.
	_, err = db.Pool.Exec(ctx, `INSERT INTO users(id, tenant_id, email, password_hash, name, role)
		VALUES ($1, $2, 'new@test.org', 'hash', 'Legacy', 'agent')`, uuid.NewString(), b)
	require.NoError(t, err)
	first, err := r.FindByEmail(ctx, "new@test.org")
	require.NoError(t, err)
	require.Equal(t, owner.ID, first.ID)
	conflict(r.UpdateProfileNameEmail(ctx, owner.ID, a, "Rejected", "NEW@test.org"))

	for _, tc := range []struct {
		name string
		err  error
	}{
		{"wrong tenant", r.UpdateProfileNameEmail(ctx, owner.ID, b, "Hijack", "hijack@test.org")},
		{"missing id", r.UpdateProfileNameEmail(ctx, uuid.NewString(), a, "Hijack", "hijack@test.org")},
		{"platform user", r.UpdateProfileNameEmail(ctx, platform.ID, a, "Hijack", "hijack@test.org")},
		{"empty tenant", r.UpdateProfileNameEmail(ctx, platform.ID, "", "Hijack", "hijack@test.org")},
	} {
		var appErr *app.AppError
		require.ErrorAs(t, tc.err, &appErr, tc.name)
		require.Equal(t, app.ErrCodeUserNotFound, appErr.Code, tc.name)
	}
	after, err := r.FindByID(ctx, owner.ID)
	require.NoError(t, err)
	require.Equal(t, "Renamed", after.Name)
	require.Equal(t, "new@test.org", after.Email)
	pgot, err := r.FindByID(ctx, platform.ID)
	require.NoError(t, err)
	require.Equal(t, "Root", pgot.Name)
	require.Equal(t, "root@test.org", pgot.Email)

	tx, err := db.Pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	key, err := lockEmail(ctx, tx, " RACE@test.org ")
	require.NoError(t, err)
	results := make(chan error, 2)
	go func() { results <- r.UpdateProfileNameEmail(ctx, owner.ID, a, "First", key) }()
	go func() { results <- r.UpdateProfileNameEmail(ctx, other.ID, b, "Second", "RACE@test.org") }()
	require.Eventually(t, func() bool {
		var waiting int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_locks held
			JOIN pg_locks waiter USING (locktype, database, classid, objid, objsubid)
			WHERE held.pid = pg_backend_pid() AND held.locktype = 'advisory'
			  AND held.granted AND NOT waiter.granted`).Scan(&waiting)
		return err == nil && waiting == 2
	}, 5*time.Second, 10*time.Millisecond, "both updates must wait for the same email lock")
	require.NoError(t, tx.Commit(ctx))
	one, two := <-results, <-results
	if one != nil {
		one, two = two, one
	}
	require.NoError(t, one)
	conflict(two)
	var count int
	require.NoError(t, db.Pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE LOWER(email) = $1`, key).Scan(&count))
	require.Equal(t, 1, count)
}
```

- [ ] **Step 2: Rodar a verificação com o Postgres exclusivo**

Run: `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestOwnerRepository_UpdateProfileNameEmail$'`
Expected: PASS.

### Task 10: UserService.UpdateOwnerForTenant

**Depends on:** [7]

**Files:**
- Modify: `internal/application/service/user.go`

**Verify:** `go test -count=1 ./internal/application/service -run '^TestOwnerService$'` e `go doc ./internal/application/service UserService.UpdateOwnerForTenant` — esperado PASS (teste existente continua verde) e assinatura exibida. O comportamento novo é fixado pela Task 12.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `internal/application/service/user.go` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: `UserRepository.UpdateProfileNameEmail(ctx context.Context, id, tenantID, name, email string) error` (Task 7); `GetOwnerForTenant`, `FindOwnerByTenant` (já usados no service); `strings`, `errors` de `pkg/errors`. Não altera `ensureEmailAvailable`/`FindByEmail` usados pela criação.
- Produces: `func (s *UserService) UpdateOwnerForTenant(ctx context.Context, id, name, email string) (*entity.User, error)` - carrega o owner via `GetOwnerForTenant`, valida nome trim não vazio, normaliza e-mail, propaga o 409 da operação atômica do repositório e retorna o owner recarregado em caso de sucesso.

- [ ] **Step 1: Registrar o baseline (método ausente)**

Run: `go test -count=1 ./internal/application/service -run '^TestOwnerService$'; go doc ./internal/application/service UserService.UpdateOwnerForTenant`
Expected: teste PASS; `go doc` falha (método inexistente).

- [ ] **Step 2: Adicionar `UpdateOwnerForTenant` após `SetOwnerStatus`**

```go
// UpdateOwnerForTenant updates only the tenant owner name and email.
func (s *UserService) UpdateOwnerForTenant(ctx context.Context, id, name, email string) (*entity.User, error) {
	u, err := s.GetOwnerForTenant(ctx, id)
	if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.Validation("Name is required")
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if err := s.userRepo.UpdateProfileNameEmail(ctx, u.ID, u.TenantID, name, email); err != nil {
		return nil, err
	}
	return s.userRepo.FindOwnerByTenant(ctx, u.TenantID)
}
```

- [ ] **Step 3: Rodar a verificação**

Run: `go test -count=1 ./internal/application/service -run '^TestOwnerService$'; go doc ./internal/application/service UserService.UpdateOwnerForTenant`
Expected: PASS e assinatura exibida.

### Task 11: OwnerSection — botão Editar e dialog

**Depends on:** [3, 4, 5, 6, 8]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/tenants/components/owner-section.tsx`

**Verify:** `cd web/admin; npx tsc --noEmit --incremental false` e probe `node -e "const fs=require('fs');const s=fs.readFileSync('src/app/(dashboard)/tenants/components/owner-section.tsx','utf8');for(const k of ['updateOwner(tenantId, input)','editTitle','updated','Pencil','owner-edit-name','owner-edit-email']){if(!s.includes(k))process.exit(1)}for(const f of ['pt-BR','en','es']){const o=JSON.parse(fs.readFileSync('src/i18n/locales/'+f+'.json','utf8')).tenants.owner;if(typeof o.editTitle!=='string'||typeof o.updated!=='string')process.exit(1)}console.log('OWNER_SECTION_OK')"` — esperado exit 0 e `OWNER_SECTION_OK`.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `web/admin/src/app/(dashboard)/tenants/components/owner-section.tsx` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: `UpdateTenantOwnerInput` (Task 3); `tenantsApi.updateOwner` (Task 8); chaves `tenants.owner.editTitle`/`tenants.owner.updated` (Tasks 4–6); `common.edit`, `common.save`, `common.cancel`, `ownerErrorMessage`, `ownerKey`, `queryClient.setQueryData`, `toastSuccess`, `toastError` já existentes no arquivo.
- Produces: botão "Editar" (ícone `Pencil`, `variant="outline"`, `size="sm"`) antes de "Redefinir senha"; `Dialog` `editOpen` com campos `#owner-edit-name` e `#owner-edit-email`; `updateMutation` que em sucesso fecha o dialog, chama `queryClient.setQueryData(ownerKey, updated)` e toast `t('updated')`, e em erro usa `ownerErrorMessage` + `toastError`.

- [ ] **Step 1: Registrar o baseline (UI ausente)**

Run: `cd web/admin; npx tsc --noEmit --incremental false; node -e "const fs=require('fs');const s=fs.readFileSync('src/app/(dashboard)/tenants/components/owner-section.tsx','utf8');for(const k of ['updateOwner(tenantId, input)','editTitle','updated','Pencil','owner-edit-name','owner-edit-email']){if(!s.includes(k))process.exit(1)}for(const f of ['pt-BR','en','es']){const o=JSON.parse(fs.readFileSync('src/i18n/locales/'+f+'.json','utf8')).tenants.owner;if(typeof o.editTitle!=='string'||typeof o.updated!=='string')process.exit(1)}console.log('OWNER_SECTION_OK')"`
Expected: tsc exit 0; probe exit 1 (botão/dialog/chaves ausentes).

- [ ] **Step 2: Adicionar imports, estado e mutation**

- No import de `lucide-react`, incluir `Pencil` (ex.: `import { KeyRound, Pencil, UserCheck, UserPlus, UserX } from 'lucide-react'`).
- No import de tipos, incluir `UpdateTenantOwnerInput`:
  `import type { CreateTenantOwnerInput, UpdateTenantOwnerInput } from '@/types'`.
- Junto aos estados do dialog de senha, adicionar:

```tsx
  const [editOpen, setEditOpen] = useState(false)
  const [editName, setEditName] = useState('')
  const [editEmail, setEditEmail] = useState('')
  const [editError, setEditError] = useState('')
```

- Após `resetMutation`, adicionar:

```tsx
  const updateMutation = useMutation({
    mutationFn: (input: UpdateTenantOwnerInput) => tenantsApi.updateOwner(tenantId, input),
    onSuccess: (updated) => {
      toastSuccess(tCommon('success'), t('updated'))
      setEditOpen(false)
      queryClient.setQueryData(ownerKey, updated)
    },
    onError: (err) => {
      const message = ownerErrorMessage(err, t)
      setEditError(message)
      toastError(tCommon('error'), message)
    },
    meta: { skipGlobalError: true },
  })
```

- [ ] **Step 3: Adicionar o botão "Editar" antes do botão de redefinir senha**

No bloco `<div className="flex flex-wrap items-center gap-2">`, antes do `<Button ... resetOpen ...>`:

```tsx
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              setEditName(owner.name)
              setEditEmail(owner.email)
              setEditError('')
              setEditOpen(true)
            }}
          >
            <Pencil className="mr-2 h-4 w-4" />
            {tCommon('edit')}
          </Button>
```

- [ ] **Step 4: Adicionar o Dialog de edição após o Dialog de senha**

Antes do `<AlertDialog open={confirmStatusOpen} ...>`:

```tsx
      <Dialog
        open={editOpen}
        onOpenChange={(open) => {
          setEditOpen(open)
          if (!open) {
            setEditError('')
          }
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('editTitle')}</DialogTitle>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault()
              const trimmedEmail = editEmail.trim()
              if (!editName.trim()) {
                setEditError(t('errors.nameRequired'))
                return
              }
              if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(trimmedEmail)) {
                setEditError(t('errors.emailInvalid'))
                return
              }
              setEditError('')
              updateMutation.mutate({ name: editName.trim(), email: trimmedEmail })
            }}
          >
            <div className="grid gap-2">
              <Label htmlFor="owner-edit-name">{t('name')}</Label>
              <Input
                id="owner-edit-name"
                value={editName}
                onChange={(e) => setEditName(e.target.value)}
                autoComplete="off"
                required
              />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="owner-edit-email">{t('email')}</Label>
              <Input
                id="owner-edit-email"
                type="email"
                value={editEmail}
                onChange={(e) => setEditEmail(e.target.value)}
                autoComplete="off"
                required
              />
            </div>
            {editError && (
              <p className="text-sm text-destructive" role="alert">
                {editError}
              </p>
            )}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setEditOpen(false)}>
                {tCommon('cancel')}
              </Button>
              <Button type="submit" disabled={updateMutation.isPending}>
                {tCommon('save')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
```

- [ ] **Step 5: Rodar a verificação**

Run: `cd web/admin; npx tsc --noEmit --incremental false; node -e "const fs=require('fs');const s=fs.readFileSync('src/app/(dashboard)/tenants/components/owner-section.tsx','utf8');for(const k of ['updateOwner(tenantId, input)','editTitle','updated','Pencil','owner-edit-name','owner-edit-email']){if(!s.includes(k))process.exit(1)}for(const f of ['pt-BR','en','es']){const o=JSON.parse(fs.readFileSync('src/i18n/locales/'+f+'.json','utf8')).tenants.owner;if(typeof o.editTitle!=='string'||typeof o.updated!=='string')process.exit(1)}console.log('OWNER_SECTION_OK')"`
Expected: tsc exit 0 sem saída; probe imprime `OWNER_SECTION_OK`.

## Phase 4: Testes de service e handler

> **Execution:** non-blocking — level 4 of the dependency graph. 2 tasks, one subagent each, dispatched as they become available.

### Task 12: Testes unitários de UpdateOwnerForTenant

**Depends on:** [10]

**Files:**
- Modify: `internal/application/service/owner_test.go`

**Verify:** `go test -count=1 -v ./internal/application/service -run '^TestOwnerService$'` — esperado PASS com as novas asserções.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `internal/application/service/owner_test.go` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: `UpdateOwnerForTenant` (Task 10), `MockUserRepository.UpdateProfileNameEmail` (Task 2, via Tasks 7/10), `auth.Login`, `users.FindByEmail`, helpers `code`/`create` e variáveis `a`, `b`, `u`, `auth` já definidos em `TestOwnerService`.
- Produces: asserções em `TestOwnerService` para sucesso (e-mail livre e e-mail próprio mantido), 409 e-mail de outro usuário, 409 duplicado legado que `FindByEmail` devolveria como o próprio owner, 404 tenant inexistente, 404 tenant sem owner, 400 nome vazio, normalização de e-mail (maiúsculas/espaços), campos preservados (role, status, senha) e login com o novo e-mail.

- [ ] **Step 1: Inserir o bloco após a verificação de `ErrCodeQuotaExceeded` e antes de `users.ReturnError = app.Internal("db")`**

```go
	root := &entity.User{ID: "root", TenantID: "", Name: "Root", Email: "root@test.org", Role: entity.UserRoleSuperAdmin}
	users.Users[root.ID] = root
	code(users.UpdateProfileNameEmail(ctx, root.ID, "", "Hijack", "hijack@test.org"), app.ErrCodeUserNotFound)
	require.Equal(t, "Root", users.Users[root.ID].Name)
	require.Equal(t, "root@test.org", users.Users[root.ID].Email)
	require.Zero(t, users.Users[root.ID].UpdatedAt)

	users.Users["taken"] = &entity.User{ID: "taken", TenantID: b, Email: "taken@test.org", Role: entity.UserRoleAgent}
	_, err = s.UpdateOwnerForTenant(ctx, uuid.NewString(), "Ana", "ana@test.org")
	code(err, app.ErrCodeTenantNotFound)
	_, err = s.UpdateOwnerForTenant(ctx, b, "Ana", "ana@test.org")
	code(err, app.ErrCodeUserNotFound)
	_, err = s.UpdateOwnerForTenant(ctx, a, "   ", "ana@test.org")
	code(err, app.ErrCodeValidation)
	_, err = s.UpdateOwnerForTenant(ctx, a, "Ana", " TAKEN@test.org ")
	code(err, app.ErrCodeConflict)
	beforeHash := users.Users[u.ID].PasswordHash
	updated, err := s.UpdateOwnerForTenant(ctx, a, " Maria Editada ", " MARIA@test.org ")
	require.NoError(t, err)
	require.Equal(t, "Maria Editada", updated.Name)
	require.Equal(t, "maria@test.org", updated.Email)
	require.Equal(t, entity.UserRoleOwner, updated.Role)
	require.Equal(t, entity.UserStatusActive, updated.Status)
	require.Equal(t, beforeHash, updated.PasswordHash)

	// Duplicado legado: FindByEmail devolve o próprio owner, mas outro usuário
	// também usa o e-mail e o update deve ser recusado.
	users.Users["legacy"] = &entity.User{ID: "legacy", TenantID: "zzz", Email: "maria@test.org", Role: entity.UserRoleAgent}
	found, err := users.FindByEmail(ctx, "maria@test.org")
	require.NoError(t, err)
	require.Equal(t, u.ID, found.ID)
	_, err = s.UpdateOwnerForTenant(ctx, a, "Maria Editada", " MARIA@test.org ")
	code(err, app.ErrCodeConflict)

	updated, err = s.UpdateOwnerForTenant(ctx, a, "Ana", " ANA@Test.Org ")
	require.NoError(t, err)
	require.Equal(t, "Ana", updated.Name)
	require.Equal(t, "ana@test.org", updated.Email)
	require.Equal(t, beforeHash, updated.PasswordHash)
	require.Equal(t, "ana@test.org", users.Users[u.ID].Email)
	result, err := auth.Login(ctx, "ANA@test.org", "abcdefgh")
	require.NoError(t, err)
	require.Equal(t, a, result.User.TenantID)
	_, err = auth.Login(ctx, "maria@test.org", "abcdefgh")
	code(err, app.ErrCodeInvalidCredentials)
```

- [ ] **Step 2: Rodar a verificação**

Run: `go test -count=1 -v ./internal/application/service -run '^TestOwnerService$'`
Expected: PASS.

### Task 13: Handler — DTO UpdatePlatformOwnerRequest, rota PUT e Update

**Depends on:** [10]

**Files:**
- Modify: `internal/api/handlers/platform_owner.go`

**Verify:** `go test -count=1 ./internal/api/handlers -run '^TestPlatformOwner$'` e `rg -c 'g\.PUT\("", h\.Update\)' internal/api/handlers/platform_owner.go` — esperado PASS e `1`. O contrato HTTP novo é fixado pela Task 14.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `internal/api/handlers/platform_owner.go` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: `UserService.UpdateOwnerForTenant(ctx, id, name, email) (*entity.User, error)` (Task 10); `RespondValidationError`, `RespondError`, `RespondSuccess`, `toUserResponse` já existentes; padrão de `Create` (`GetRawData` + `json.Unmarshal` + `TrimSpace` + `binding.Validator.ValidateStruct`).
- Produces: `type UpdatePlatformOwnerRequest struct { Name string ...; Email string ... }`; `func (h *PlatformOwnerHandler) Update(c *gin.Context)`; rota `PUT /admin/tenants/:id/owner` registrada em `Register` via `g.PUT("", h.Update)`; godoc Swagger com `200 {object} Response{data=UserResponse}` e `400/401/403/404/409/500`.

- [ ] **Step 1: Registrar o baseline (rota ausente)**

Run: `go test -count=1 ./internal/api/handlers -run '^TestPlatformOwner$'; rg -c 'g\.PUT\("", h\.Update\)' internal/api/handlers/platform_owner.go`
Expected: teste PASS; `rg -c` sem saída e exit 1 (rota ainda não registrada).

- [ ] **Step 2: Adicionar o DTO após `CreatePlatformOwnerRequest`**

```go
// UpdatePlatformOwnerRequest updates the owner display name and login email.
type UpdatePlatformOwnerRequest struct {
	Name  string `json:"name" binding:"required"`
	Email string `json:"email" binding:"required,email" format:"email"`
}
```

- [ ] **Step 3: Registrar a rota em `Register`, após `g.POST`**

```go
	g.PUT("", h.Update)
```

- [ ] **Step 4: Adicionar o handler `Update` após `Create`**

```go
// Update godoc
// @Summary      Update tenant owner
// @Description  Updates the owner name and email; role, status and password are unchanged
// @Tags         platform
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Tenant UUID"
// @Param        request body UpdatePlatformOwnerRequest true "Owner name and email"
// @Success      200 {object} Response{data=UserResponse}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      403 {object} Response
// @Failure      404 {object} Response
// @Failure      409 {object} Response
// @Failure      500 {object} Response
// @Router       /admin/tenants/{id}/owner [put]
func (h *PlatformOwnerHandler) Update(c *gin.Context) {
	var req UpdatePlatformOwnerRequest
	raw, err := c.GetRawData()
	if err != nil || json.Unmarshal(raw, &req) != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Email = strings.TrimSpace(req.Email)
	if binding.Validator.ValidateStruct(&req) != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}
	u, err := h.users.UpdateOwnerForTenant(c.Request.Context(), c.Param("id"), req.Name, req.Email)
	if err != nil {
		RespondError(c, err)
		return
	}
	RespondSuccess(c, toUserResponse(u))
}
```

- [ ] **Step 5: Rodar a verificação**

Run: `go test -count=1 ./internal/api/handlers -run '^TestPlatformOwner$'; rg -c 'g\.PUT\("", h\.Update\)' internal/api/handlers/platform_owner.go`
Expected: PASS e saída `1`.

## Phase 5: Contrato HTTP do PUT owner

> **Execution:** non-blocking — level 5 of the dependency graph. 1 task, one subagent each, dispatched as they become available.

### Task 14: Testes HTTP do PUT owner

**Depends on:** [13]

**Files:**
- Modify: `internal/api/handlers/platform_owner_test.go`

**Verify:** `go test -count=1 -v ./internal/api/handlers -run '^TestPlatformOwner$'` — esperado PASS.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `internal/api/handlers/platform_owner_test.go` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: rota `PUT ""` e `PlatformOwnerHandler.Update` (Task 13); `TestPlatformOwner`, `call`, `root`, `admin`, `a`, `b`, `body`, `auth` já existentes no arquivo; import novo `app "github.com/msgfy/linktor/pkg/errors"`.
- Produces: casos no `TestPlatformOwner` para 200 com `UserResponse`, 400 body faltando/inválido, 404 tenant inexistente/malformado, 404 tenant sem owner, 409 e-mail em uso (outro usuário, case-insensitive), 403 token de tenant (via loop), e-mail próprio permitido, reflexo no GET e login do owner com o novo e-mail.

- [ ] **Step 1: Adicionar o import de `pkg/errors`**

Na lista de imports, após `"github.com/msgfy/linktor/internal/infrastructure/config"`:

```go
	app "github.com/msgfy/linktor/pkg/errors"
```

- [ ] **Step 2: Incluir a operação `PUT ""` no loop de guardas existente**

No slice do `for _, op := range []struct{ method, suffix, body string }{...}`, adicionar entre o `POST` e o `PUT /password`:

```go
		{"PUT", "", body},
```

- [ ] **Step 3: Inserir os casos funcionais do PUT após o loop de status e antes do bloco de quota**

```go
	update := func(name, email string) string {
		return fmt.Sprintf(`{"name":%q,"email":%q}`, name, email)
	}
	for _, bad := range []string{
		`{"email":"new@test.org"}`,
		`{"name":"New Name"}`,
		`{"name":"   ","email":"new@test.org"}`,
		`{"name":"New Name","email":"bad"}`,
	} {
		call(root, "PUT", b, "", bad, 400)
	}
	for _, email := range []string{"ADMIN@test.org", "ROOT@test.org"} {
		require.Contains(t, call(root, "PUT", b, "", update("Maria", email), 409), "Email already in use")
	}
	out = call(root, "PUT", b, "", update(" Maria Editada ", " NOVA@Test.org "), 200)
	for _, v := range []string{`"name":"Maria Editada"`, `"email":"nova@test.org"`, `"role":"owner"`, `"status":"active"`} {
		require.Contains(t, out, v)
	}
	require.Contains(t, call(root, "PUT", b, "", update("Maria Editada", "nova@test.org"), 200), `"email":"nova@test.org"`)
	require.Contains(t, call(root, "GET", b, "", "", 200), `"email":"nova@test.org"`)
	_, err = auth.Login(ctx, "nova@test.org", "abcdefgh")
	require.NoError(t, err)
	_, err = auth.Login(ctx, "maria@test.org", "abcdefgh")
	require.Equal(t, app.ErrCodeInvalidCredentials, app.GetAppError(err).Code)
```

- [ ] **Step 4: Rodar a verificação**

Run: `go test -count=1 -v ./internal/api/handlers -run '^TestPlatformOwner$'`
Expected: PASS.

## Phase 6: Swagger — documento embutido

> **Execution:** non-blocking — level 6 of the dependency graph. 1 task, one subagent each, dispatched as they become available.

### Task 15: Swagger — docs/docs.go

**Depends on:** [9, 12, 13, 14]

**Files:**
- Modify: `docs/docs.go`

**Verify:** `go test -count=1 ./docs` (esperado `? ... [no test files]` e exit 0 — o pacote `docs` não tem testes) e probe `node -e "const s=require('fs').readFileSync('docs/docs.go','utf8');const q=String.fromCharCode(34);const a=s.indexOf(q+'/admin/tenants/{id}/owner'+q+': {');const b=s.indexOf(q+'/admin/tenants/{id}/owner/password'+q+': {');if(a<0||b<=a)process.exit(1);const blk=s.slice(a,b);for(const k of [q+'put'+q+': {','UpdatePlatformOwnerRequest',q+'409'+q+': {']){if(!blk.includes(k))process.exit(1)}console.log('DOCS_GO_OK')"` — esperado `DOCS_GO_OK`.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `docs/docs.go` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: anotações godoc e DTO `UpdatePlatformOwnerRequest` de `internal/api/handlers/platform_owner.go` (Task 13) e o entrypoint `cmd/server/main.go`. Depende de [9, 12, 14] para que nenhum arquivo Go esteja em edição durante a leitura das fontes pelo `swag`/`go test`.
- Produces: registro Go embutido do Swagger contendo a operação `put` em `/admin/tenants/{id}/owner`, as respostas 400/401/403/404/409/500 e a definição `handlers.UpdatePlatformOwnerRequest`.

- [ ] **Step 1: Confirmar o baseline sem a operação PUT**

Run: `node -e "const s=require('fs').readFileSync('docs/docs.go','utf8');const q=String.fromCharCode(34);const a=s.indexOf(q+'/admin/tenants/{id}/owner'+q+': {');const b=s.indexOf(q+'/admin/tenants/{id}/owner/password'+q+': {');if(a<0||b<=a)process.exit(1);const blk=s.slice(a,b);for(const k of [q+'put'+q+': {','UpdatePlatformOwnerRequest',q+'409'+q+': {']){if(!blk.includes(k))process.exit(1)}console.log('DOCS_GO_OK')"`
Expected: exit 1 (o PUT ainda não existe no artefato).

- [ ] **Step 2: Regenerar somente `docs.go`**

Run: `swag init -g cmd/server/main.go -o docs --parseInternal --templateDelims '[[,]]' --outputTypes go`
Expected: exit 0. Não editar o gerado manualmente.

- [ ] **Step 3: Rodar a verificação**

Run: `go test -count=1 ./docs; node -e "const s=require('fs').readFileSync('docs/docs.go','utf8');const q=String.fromCharCode(34);const a=s.indexOf(q+'/admin/tenants/{id}/owner'+q+': {');const b=s.indexOf(q+'/admin/tenants/{id}/owner/password'+q+': {');if(a<0||b<=a)process.exit(1);const blk=s.slice(a,b);for(const k of [q+'put'+q+': {','UpdatePlatformOwnerRequest',q+'409'+q+': {']){if(!blk.includes(k))process.exit(1)}console.log('DOCS_GO_OK')"`
Expected: `go test` imprime `?   github.com/msgfy/linktor/docs   [no test files]` com exit 0; probe imprime `DOCS_GO_OK`.

## Phase 7: Swagger — JSON e YAML

> **Execution:** non-blocking — level 7 of the dependency graph. 2 tasks, one subagent each, dispatched as they become available.

### Task 16: Swagger — docs/swagger.json

**Depends on:** [15]

**Files:**
- Modify: `docs/swagger.json`

**Verify:** probe `node -e "const d=require('./docs/swagger.json');const p=d.paths['/admin/tenants/{id}/owner'];if(!p.put||!p.put.security||!d.definitions['handlers.UpdatePlatformOwnerRequest']){process.exit(1)}for(const c of ['200','400','401','403','404','409','500']){if(!p.put.responses[c])process.exit(1)}if(!JSON.stringify(p.put.parameters).includes('handlers.UpdatePlatformOwnerRequest'))process.exit(1);if(!JSON.stringify(p.put.responses).includes('handlers.UserResponse'))process.exit(1);console.log('SWAGGER_JSON_OK')"` — esperado `SWAGGER_JSON_OK`.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `docs/swagger.json` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: anotações godoc e DTO `UpdatePlatformOwnerRequest` (Task 13), `cmd/server/main.go` e `docs/docs.go` estabilizado pela Task 15 (fonte importada por `main.go`).
- Produces: `paths['/admin/tenants/{id}/owner'].put` com body `UpdatePlatformOwnerRequest`, respostas 200 (`UserResponse`)/400/401/403/404/409/500 e `security` BearerAuth; definição `handlers.UpdatePlatformOwnerRequest` com `name` e `email` obrigatórios.

- [ ] **Step 1: Confirmar o baseline sem a operação PUT**

Run: `node -e "const d=require('./docs/swagger.json');const p=d.paths['/admin/tenants/{id}/owner'];if(!p.put||!p.put.security||!d.definitions['handlers.UpdatePlatformOwnerRequest']){process.exit(1)}for(const c of ['200','400','401','403','404','409','500']){if(!p.put.responses[c])process.exit(1)}if(!JSON.stringify(p.put.parameters).includes('handlers.UpdatePlatformOwnerRequest'))process.exit(1);if(!JSON.stringify(p.put.responses).includes('handlers.UserResponse'))process.exit(1);console.log('SWAGGER_JSON_OK')"`
Expected: exit 1.

- [ ] **Step 2: Regenerar somente `swagger.json`**

Run: `swag init -g cmd/server/main.go -o docs --parseInternal --templateDelims '[[,]]' --outputTypes json`
Expected: exit 0. Não editar o gerado manualmente.

- [ ] **Step 3: Rodar a verificação**

Run: `node -e "const d=require('./docs/swagger.json');const p=d.paths['/admin/tenants/{id}/owner'];if(!p.put||!p.put.security||!d.definitions['handlers.UpdatePlatformOwnerRequest']){process.exit(1)}for(const c of ['200','400','401','403','404','409','500']){if(!p.put.responses[c])process.exit(1)}if(!JSON.stringify(p.put.parameters).includes('handlers.UpdatePlatformOwnerRequest'))process.exit(1);if(!JSON.stringify(p.put.responses).includes('handlers.UserResponse'))process.exit(1);console.log('SWAGGER_JSON_OK')"`
Expected: `SWAGGER_JSON_OK`.

### Task 17: Swagger — docs/swagger.yaml

**Depends on:** [15]

**Files:**
- Modify: `docs/swagger.yaml`

**Verify:** probe `node -e "const s=require('fs').readFileSync('docs/swagger.yaml','utf8');const q=String.fromCharCode(34);const a=s.indexOf('/admin/tenants/{id}/owner:');const b=s.indexOf('/admin/tenants/{id}/owner/password:');if(a<0||b<=a)process.exit(1);const blk=s.slice(a,b);for(const k of ['    put:','UpdatePlatformOwnerRequest',q+'200'+q+':',q+'409'+q+':']){if(!blk.includes(k))process.exit(1)}console.log('SWAGGER_YAML_OK')"` — esperado `SWAGGER_YAML_OK`.

**Commit (controller only):** O implementador deixa as mudanças sem commit; o controlador commita somente `docs/swagger.yaml` após o relato, antes da revisão da task.

**Interfaces:**
- Consumes: anotações godoc e DTO `UpdatePlatformOwnerRequest` (Task 13), `cmd/server/main.go` e `docs/docs.go` estabilizado pela Task 15 (fonte importada por `main.go`).
- Produces: versão YAML com a operação `put` em `/admin/tenants/{id}/owner`, respostas 200/400/401/403/404/409/500, `UpdatePlatformOwnerRequest`, `UserResponse` e `BearerAuth`.

- [ ] **Step 1: Confirmar o baseline sem a operação PUT**

Run: `node -e "const s=require('fs').readFileSync('docs/swagger.yaml','utf8');const q=String.fromCharCode(34);const a=s.indexOf('/admin/tenants/{id}/owner:');const b=s.indexOf('/admin/tenants/{id}/owner/password:');if(a<0||b<=a)process.exit(1);const blk=s.slice(a,b);for(const k of ['    put:','UpdatePlatformOwnerRequest',q+'200'+q+':',q+'409'+q+':']){if(!blk.includes(k))process.exit(1)}console.log('SWAGGER_YAML_OK')"`
Expected: exit 1.

- [ ] **Step 2: Regenerar somente `swagger.yaml`**

Run: `swag init -g cmd/server/main.go -o docs --parseInternal --templateDelims '[[,]]' --outputTypes yaml`
Expected: exit 0. Não editar o gerado manualmente.

- [ ] **Step 3: Rodar a verificação**

Run: `node -e "const s=require('fs').readFileSync('docs/swagger.yaml','utf8');const q=String.fromCharCode(34);const a=s.indexOf('/admin/tenants/{id}/owner:');const b=s.indexOf('/admin/tenants/{id}/owner/password:');if(a<0||b<=a)process.exit(1);const blk=s.slice(a,b);for(const k of ['    put:','UpdatePlatformOwnerRequest',q+'200'+q+':',q+'409'+q+':']){if(!blk.includes(k))process.exit(1)}console.log('SWAGGER_YAML_OK')"`
Expected: `SWAGGER_YAML_OK`.

## Gate final (controller)

- [ ] Todas as tasks aprovadas e commitadas; rodar separadamente e exigir exit 0:
  - `go vet ./...`
  - `go build ./...`
  - `make test` (ou `go test -count=1 ./...`; a suíte integration não é incluída sem tag)
  - `go test -tags=integration -count=1 -v ./internal/infrastructure/database -run '^TestOwnerRepository_UpdateProfileNameEmail$'` com o Postgres exclusivo de Global Constraints
  - `cd web/admin; npx tsc --noEmit --incremental false`
  - `$env:NEXT_PUBLIC_API_URL='http://localhost:8081/api/v1'; $env:NEXT_PUBLIC_WS_URL='ws://localhost:8081/api/v1/ws'; cd web/admin; npm run build`
- [ ] Registrar os resultados de `npx tsc --noEmit --incremental false` + `npm run build` como substituição do critério build/lint do `web/admin` (spec:95), aprovada pelo usuário via agente principal. Não declarar lint executado.
- [ ] Swagger reproduzível sem alterar o worktree (saída temporária exclusiva + `git diff --no-index --ignore-cr-at-eol` para `docs.go`, `swagger.json`, `swagger.yaml`; remover a pasta temporária ao final) e `git status --short` limpo.
- [ ] Verificação manual da UI (spec): editar nome+e-mail no dialog reflete na seção; erro 409 exibido; cancelar não persiste; login do owner funciona com o novo e-mail (login busca por e-mail global).
