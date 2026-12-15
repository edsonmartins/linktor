# Bot Status Contract Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Alinhar a UI de bots ao contrato real do backend (`status`) e adicionar filtro `?status=` paginado no `GET /bots`, fazendo badge, ação Ativar/Desativar e o widget do Dashboard refletirem o estado real.

**Architecture:** Verdade única = `Bot.status` (`active|inactive|training`). Backend ganha filtro opcional validado no handler e `AND status = $n` no repositório; frontend troca as leituras de `is_active` (campo inexistente) por derivação de `status`. Flows/`is_active` de banco ficam intactos.

**Tech Stack:** Go 1.25+ / Gin / PostgreSQL (pgx pool), Next.js 16 / React 19 / TypeScript.

## Global Constraints

- Sem dependências novas (Go e npm).
- Multi-tenant: todo SQL mantém `tenant_id` no `WHERE` (INV-001 do repositório).
- `training` conta como não-ativo na UI (badge "Inativo", ação "Ativar").
- `StatusBadge` e chaves i18n não mudam.
- Testes Go unitários rodam sem banco; testes de repositório ficam sob `//go:build integration` e rodam com `-tags integration` contra o Postgres local do compose (env default de `testDBConfig`).
- Um arquivo por task; só o controller commita o arquivo da task.
- Spec de referência: `docs/superpowers/2026-12-15-163453-bot-status-contract/spec-bot-status-contract.md`.

---

## Phase 1: Base do contrato

> **Execution:** non-blocking — level 1 of the dependency graph. 2 tasks, one subagent each, dispatched immediately.

### Task 1: Campo Status em ListParams

**Depends on:** []

**Files:**
- Modify: `internal/domain/repository/user.go:40-46` (struct `ListParams`)

**Verify:** `go build ./internal/domain/repository/` — compila, sem artefatos no tree.

**Commit (controller only):** o implementador deixa sem commit; o controller commita apenas `internal/domain/repository/user.go`.

**Interfaces:**
- Consumes: nada.
- Produces: `repository.ListParams.Status string` — usado pelos Tasks 6, 7 e 9.

- [ ] **Step 1: Adicionar o campo** na struct, após `SortDir`:

```go
// ListParams represents pagination and filtering parameters
type ListParams struct {
	Page     int
	PageSize int
	SortBy   string
	SortDir  string
	Status   string
	Filters  map[string]interface{}
}
```

- [ ] **Step 2: Compilar** — `go build ./internal/domain/repository/`

### Task 2: Tipo Bot com status

**Depends on:** []

**Files:**
- Modify: `web/admin/src/types/index.ts` (interface `Bot`)

**Verify:** `npm ci` em `web/admin` (artifact gitignored), depois `npx tsc --noEmit`: erros devem se limitar aos pontos de leitura de `is_active` (`bots/page.tsx:185,207` e `bots/[id]/page.tsx:299,332,333`); registrar a lista.

**Commit (controller only):** apenas `web/admin/src/types/index.ts`.

**Interfaces:**
- Consumes: nada.
- Produces: `BotStatus = 'active' | 'inactive' | 'training'` e `Bot.status: BotStatus` — usado pelos Tasks 3, 4 e 5.

- [ ] **Step 1: Substituir no `Bot`** a linha `is_active: boolean` por:

```ts
export type BotStatus = 'active' | 'inactive' | 'training'
```

(foras da interface, junto aos outros tipos) e dentro da interface `Bot`:

```ts
  status: BotStatus
```

- [ ] **Step 2: `npx tsc --noEmit`** e registrar que os únicos erros são os pontos listados em Verify.

## Phase 2: Leituras e filtro

> **Execution:** non-blocking — level 2 of the dependency graph. 5 tasks, one subagent each, dispatched as soon as `Depends on:` are approved and committed.

### Task 3: Lista de bots derivada de status

**Depends on:** [2]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx:185,207`

**Verify:** `grep -n "is_active" "web/admin/src/app/(dashboard)/bots/page.tsx"` sem resultados; `npx tsc --noEmit` sem erros neste arquivo.

**Commit (controller only):** apenas este arquivo.

**Interfaces:**
- Consumes: `Bot.status` (Task 2).
- Produces: nada (somente leitura).

- [ ] **Step 1:** linha 185 (`{bot.is_active ? (` do menu) e linha 207 (`<StatusBadge isActive={bot.is_active} tCommon={tCommon} />`): trocar cada `bot.is_active` por `bot.status === 'active'`.

### Task 4: Detalhe do bot derivado de status

**Depends on:** [2]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx:299,332,333`

**Verify:** `grep -n "is_active" "web/admin/src/app/(dashboard)/bots/[id]/page.tsx"` sem resultados; `npx tsc --noEmit` sem erros neste arquivo.

**Commit (controller only):** apenas este arquivo.

**Interfaces:**
- Consumes: `Bot.status` (Task 2).
- Produces: nada (somente leitura).

- [ ] **Step 1:** nas três linhas, trocar cada `bot.is_active` por `bot.status === 'active'` (botão de ação linha 299; badge linhas 332-333).

### Task 5: Dashboard filtra por status

**Depends on:** [2]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/dashboard/page.tsx:191-194`

**Verify:** `grep -n "status: 'active'" "web/admin/src/app/(dashboard)/dashboard/page.tsx"` com resultados; `npx tsc --noEmit` sem erros neste arquivo.

**Commit (controller only):** apenas este arquivo.

**Interfaces:**
- Consumes: nada além do contrato do backend (Task 9 entrega o filtro no servidor).
- Produces: query `GET /bots?status=active` no widget de bots ativos.

- [ ] **Step 1:** substituir o bloco:

```tsx
  // Fetch active bots
  const { data: botsData } = useQuery({
    queryKey: queryKeys.bots.list({ is_active: true }),
    queryFn: () => api.get<PaginatedResponse<BotType>>('/bots', { is_active: 'true' }),
  })
```

por:

```tsx
  // Fetch active bots
  const { data: botsData } = useQuery({
    queryKey: queryKeys.bots.list({ status: 'active' }),
    queryFn: () => api.get<PaginatedResponse<BotType>>('/bots', { status: 'active' }),
  })
```

### Task 6: Filtro status no repositório

**Depends on:** [1]

**Files:**
- Modify: `internal/infrastructure/database/bot_repo.go:82-116` (`FindByTenant`)

**Verify:** `go vet ./internal/infrastructure/database/` — compila.

**Commit (controller only):** apenas `bot_repo.go`.

**Interfaces:**
- Consumes: `repository.ListParams.Status` (Task 1).
- Produces: `FindByTenant` respeitando `params.Status` no count e no select (Task 8 testa).

- [ ] **Step 1:** reescrever `FindByTenant` com filtro condicional (placeholders renumerados):

```go
func (r *BotRepository) FindByTenant(ctx context.Context, tenantID string, params *repository.ListParams) ([]*entity.Bot, int64, error) {
	countQuery := `SELECT COUNT(*) FROM bots WHERE tenant_id = $1`
	countArgs := []interface{}{tenantID}
	if params.Status != "" {
		countQuery += " AND status = $2"
		countArgs = append(countArgs, params.Status)
	}
	var total int64
	if err := r.db.Pool.QueryRow(ctx, countQuery, countArgs...).Scan(&total); err != nil {
		return nil, 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to count bots")
	}

	statusClause := ""
	limitArg, offsetArg := 2, 3
	if params.Status != "" {
		statusClause = " AND status = $2"
		limitArg, offsetArg = 3, 4
	}
	query := fmt.Sprintf(`
		SELECT id, tenant_id, name, type, provider, model, config,
		       status, COALESCE(channels::text[], ARRAY[]::text[]), created_at, updated_at
		FROM bots
		WHERE tenant_id = $1%s
		ORDER BY %s %s
		LIMIT $%d OFFSET $%d
	`, statusClause, sanitizeBotColumn(params.SortBy), sanitizeDirection(params.SortDir), limitArg, offsetArg)

	queryArgs := []interface{}{tenantID}
	if params.Status != "" {
		queryArgs = append(queryArgs, params.Status)
	}
	queryArgs = append(queryArgs, params.Limit(), params.Offset())
	rows, err := r.db.Pool.Query(ctx, query, queryArgs...)
	if err != nil {
		return nil, 0, errors.Wrap(err, errors.ErrCodeInternal, "failed to query bots")
	}
	defer rows.Close()
```

(manter inalterado o restante do loop de scan e o return finais da função).

### Task 7: Testes do handler (red)

**Depends on:** [1]

**Files:**
- Modify: `internal/api/handlers/bot_test.go` (mock `mockBotRepository` + novos testes)

**Verify:** `go test ./internal/api/handlers/ -run 'TestBotHandler_List' -v` — os dois testes novos FAILAM (handler ainda ignora `status`); os existentes `TestBotHandler_List*` passam.

**Commit (controller only):** apenas `bot_test.go`.

**Interfaces:**
- Consumes: `repository.ListParams.Status` (Task 1).
- Produces: `TestBotHandler_List_StatusFilter` e `TestBotHandler_List_InvalidStatus` — o Task 9 deve fazê-los passar.

- [ ] **Step 1:** no mock, capturar os params recebidos:

```go
type mockBotRepository struct {
	Bots           map[string]*entity.Bot
	ReturnError    error
	LastListParams *repository.ListParams
}
```

e em `FindByTenant`, antes do loop: `m.LastListParams = params`.

- [ ] **Step 2:** adicionar os testes:

```go
func TestBotHandler_List_StatusFilter(t *testing.T) {
	handler, botRepo, _ := setupBotTest(t)

	w, c := newTestContext(http.MethodGet, "/bots", nil)
	c.Set("tenant_id", "tenant-1")
	c.Request.URL.RawQuery = "page=1&page_size=20&status=active"

	handler.List(c)

	assert.Equal(t, http.StatusOK, w.Code)
	require.NotNil(t, botRepo.LastListParams)
	assert.Equal(t, "active", botRepo.LastListParams.Status)
}

func TestBotHandler_List_InvalidStatus(t *testing.T) {
	handler, _, _ := setupBotTest(t)

	w, c := newTestContext(http.MethodGet, "/bots", nil)
	c.Set("tenant_id", "tenant-1")
	c.Request.URL.RawQuery = "page=1&page_size=20&status=bogus"

	handler.List(c)

	assert.Equal(t, http.StatusBadRequest, w.Code)
}
```

- [ ] **Step 3:** rodar e registrar o red esperado.

## Phase 3: Handler e teste de integração

> **Execution:** non-blocking — level 3 of the dependency graph. 2 tasks, one subagent each, dispatched as soon as `Depends on:` are approved and committed.

### Task 8: Teste de integração do repositório

**Depends on:** [6]

**Files:**
- Create: `internal/infrastructure/database/bot_repo_integration_test.go`

**Verify:** `go test -tags integration ./internal/infrastructure/database/ -run TestBotRepository_FindByTenant_StatusFilter -v` — PASS contra o Postgres local do compose (env default de `testDBConfig`); a task cria tenant próprio isolado.

**Commit (controller only):** apenas o novo arquivo.

**Interfaces:**
- Consumes: filtro do Task 6; helpers do package (`NewPostgresDB`, `testDBConfig`, `seedTenant`, `RunMigrations`).
- Produces: nada.

- [ ] **Step 1:** escrever o teste no padrão de `channel_repo_integration_test.go`:

```go
//go:build integration

package database

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
)

func TestBotRepository_FindByTenant_StatusFilter(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer db.Close()
	if err := db.RunMigrations(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	repo := NewBotRepository(db)
	tenantID := seedTenant(t, ctx, db)

	newBot := func(status entity.BotStatus) *entity.Bot {
		b := &entity.Bot{
			ID:       uuid.New().String(),
			TenantID: tenantID,
			Name:     "bot-" + uuid.New().String()[:8],
			Type:     entity.BotTypeAI,
			Provider: entity.AIProviderOpenAI,
			Model:    "gpt-4",
			Status:   status,
		}
		if err := repo.Create(ctx, b); err != nil {
			t.Fatalf("create: %v", err)
		}
		return b
	}
	newBot(entity.BotStatusActive)
	newBot(entity.BotStatusInactive)

	bots, total, err := repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 1, PageSize: 20, SortBy: "created_at", SortDir: "desc", Status: "active",
	})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 1 || len(bots) != 1 || bots[0].Status != entity.BotStatusActive {
		t.Fatalf("filtered list = %d bots, total %d; want 1 active bot", len(bots), total)
	}

	_, totalAll, err := repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 1, PageSize: 20, SortBy: "created_at", SortDir: "desc",
	})
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if totalAll != 2 {
		t.Fatalf("unfiltered total = %d, want 2", totalAll)
	}
}
```

(assinatura confirmada: `NewBotRepository(db *PostgresDB) *BotRepository`).

### Task 9: Handler valida e repassa status

**Depends on:** [1, 7]

**Files:**
- Modify: `internal/api/handlers/bot.go:132-156` (`BotHandler.List`)

**Verify:** `go test ./internal/api/handlers/ -run 'TestBotHandler_List' -v` — todos PASS (red do Task 7 agora verde); `go test ./internal/api/handlers/` do package inteiro.

**Commit (controller only):** apenas `bot.go`.

**Interfaces:**
- Consumes: `ListParams.Status` (Task 1); testes do Task 7.
- Produces: `GET /bots?status=` validado (`400` para valor inválido) e repassado ao repositório.

- [ ] **Step 1:** em `List`, após o parse da paginação:

```go
	status := c.Query("status")
	if status != "" && !validBotStatus(status) {
		RespondValidationError(c, "invalid status filter", nil)
		return
	}

	params := &repository.ListParams{
		Page:     page,
		PageSize: pageSize,
		SortBy:   c.DefaultQuery("sort_by", "created_at"),
		SortDir:  c.DefaultQuery("sort_dir", "desc"),
		Status:   status,
	}
```

e no package do handler:

```go
func validBotStatus(s string) bool {
	switch entity.BotStatus(s) {
	case entity.BotStatusActive, entity.BotStatusInactive, entity.BotStatusTraining:
		return true
	}
	return false
}
```

- [ ] **Step 2:** rodar os testes e registrar o green.

---

## Verificação final (controller, após todos os tasks commitados)

1. `go test ./internal/api/handlers/ ./internal/domain/repository/ ./internal/infrastructure/database/` — unit sem tag passam.
2. `go test -tags integration ./internal/infrastructure/database/ -run TestBotRepository_FindByTenant_StatusFilter` — PASS.
3. Em `web/admin`: `npx tsc --noEmit` limpo e `npm run build` limpo.
4. `curl` no stack real: `GET /api/v1/bots?status=abc` → 400; `?status=active` → apenas ativos.
5. agent-browser no stack: badge/ações de bots seguem o status; Ativar → "Ativo"/"Desativar"; Desativar reverte; widget do Dashboard lista só ativos (critérios de aceite 1-4 da spec).

**Plan complete and saved to `docs/superpowers/2026-12-15-163453-bot-status-contract/plano-bot-status-contract.md`. Execution will be Subagent-Driven: one fresh subagent per task, each dispatched the moment its `Depends on:` tasks are approved and committed and its files are free — no phase barriers, maximum parallelism, review after every task.**