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

## Setup (controller, antes de dispatchar qualquer task de frontend)

- `npm ci` em `web/admin` é OPCIONAL (só para `tsc` local); o gate autoritativo de tipos/compilação do frontend é `docker compose build admin` (o `next build` do Compose roda o TypeScript). node_modules é pré-requisito gitignored; NÃO é passo de task.
- Toda verificação de tipos usa `npx tsc --noEmit --incremental false` (o tsconfig habilita incremental; `--noEmit` sozinho ainda escreveria `.tsbuildinfo` no worktree compartilhado).

## Status de implementação (atualizado em 2026-12-15)

- Commitado: Tasks 1, 2, 4, 6, 7, 8, 9 (commits 198f799, d430f27, d20f8a5, d9ee078, b7e4644, 94b128b).
- Commitado: Tasks 1-9 (commits 198f799, d430f27, 0ecef48, 177f9d6, d20f8a5, b7e4644, 94b128b, d9ee078, 42daf05). Todos os edits das Tasks 3 e 5 (leitura de `status`, invalidações de lista em activate/deactivate/updateConfig, StatCard do Dashboard, grid/skeleton 5 colunas) estão no checkout.
- Pendente: apenas a Verificação final (curl autenticado, agent-browser) e o commit deste documento.

---

## Phase 1: Base do contrato

> **Execution:** non-blocking — level 1 of the dependency graph. 3 tasks, one subagent each, dispatched immediately.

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

**Verify:** em `web/admin`: `npx tsc --noEmit --incremental false`: erros devem se limitar aos pontos de leitura de `is_active` (`bots/page.tsx:185,207` e `bots/[id]/page.tsx:299,332,333`); registrar a lista.

**Commit (controller only):** apenas `web/admin/src/types/index.ts`.

**Interfaces:**
- Consumes: nada.
- Produces: `BotStatus = 'active' | 'inactive' | 'training'` e `Bot.status: BotStatus` — usado pelos Tasks 4 e 5.

- [ ] **Step 1: Substituir no `Bot`** a linha `is_active: boolean` por:

```ts
export type BotStatus = 'active' | 'inactive' | 'training'
```

(foras da interface, junto aos outros tipos) e dentro da interface `Bot`:

```ts
  status: BotStatus
```

- [ ] **Step 2: `npx tsc --noEmit --incremental false`** e registrar que os únicos erros são os pontos listados em Verify.

### Task 3: Dashboard filtra por status e renderiza o contador

**Depends on:** []

**Files:**
- Modify: `web/admin/src/app/(dashboard)/dashboard/page.tsx:190-204` (query + `activeBots`), grade de stats em :215-270 (renderização) e grade de skeletons em :215-229

**Verify:** em `web/admin`: `npx tsc --noEmit --incremental false` sem erros neste arquivo; `grep -n "activeBots" "web/admin/src/app/(dashboard)/dashboard/page.tsx"` deve mostrar a computação (`botsData?.pagination?.total || botsData?.data?.length`), o label renderizado (`title={tBots('activeBots')}`) e o valor renderizado (`value={activeBots.toLocaleString()}`) — não apenas os parâmetros da query. Verificação é frontend-only; o contrato ao vivo (filtro aplicado no servidor) fica na verificação final.

**Commit (controller only):** apenas este arquivo.

**Interfaces:**
- Consumes: nada (não depende do Task 2; `queryKeys.bots.list` aceita `Record<string, unknown>`).
- Produces: query `GET /bots?status=active` e `StatCard` "Active Bots" renderizando `activeBots` no Dashboard.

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

- [ ] **Step 2:** `activeBots` (linha 203, `botsData?.pagination?.total || botsData?.data?.length || 0`) não é renderizado em lugar nenhum. No componente do Dashboard (`const t = useTranslations('dashboard')`), adicionar o alias `const tBots = useTranslations('bots')`, ajustar a grade de stats para 5 cards (`lg:grid-cols-4` → `lg:grid-cols-5`) e o skeleton map de `[1, 2, 3, 4]` para `[1, 2, 3, 4, 5]`, e inserir um `StatCard` após o card de `totalContacts`, reaproveitando a chave i18n existente `bots.activeBots` (não criar chave nova):

```tsx
                <StatCard
                  title={tBots('activeBots')}
                  value={activeBots.toLocaleString()}
                  icon={<Bot className="h-[17px] w-[17px]" />}
                  accent="teal"
                />
```

## Phase 2: Leituras e filtro

> **Execution:** non-blocking — level 2 of the dependency graph. 4 tasks, one subagent each, dispatched as soon as `Depends on:` are approved and committed.

### Task 4: Lista de bots derivada de status

**Depends on:** [2]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx:185,207`

**Verify:** `grep -n "is_active" "web/admin/src/app/(dashboard)/bots/page.tsx"` sem resultados; `npx tsc --noEmit --incremental false` sem erros neste arquivo.

**Commit (controller only):** apenas este arquivo.

**Interfaces:**
- Consumes: `Bot.status` (Task 2).
- Produces: nada (somente leitura).

- [ ] **Step 1:** linha 185 (`{bot.is_active ? (` do menu) e linha 207 (`<StatusBadge isActive={bot.is_active} tCommon={tCommon} />`): trocar cada `bot.is_active` por `bot.status === 'active'`.

### Task 5: Detalhe do bot derivado de status

**Depends on:** [2]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx:299,332,333` (leituras de status) e `:160-181` (callbacks `onSuccess` das mutations)

**Verify:** `grep -n "is_active" "web/admin/src/app/(dashboard)/bots/[id]/page.tsx"` sem resultados; `npx tsc --noEmit --incremental false` sem erros neste arquivo; `grep -n "queryKeys.bots.lists()" "web/admin/src/app/(dashboard)/bots/[id]/page.tsx"` com três resultados.

**Commit (controller only):** apenas este arquivo.

**Interfaces:**
- Consumes: `Bot.status` (Task 2); `queryKeys.bots.lists()` (`web/admin/src/lib/query.tsx`).
- Produces: invalidação das queries de lista de bots (lista `/bots` e Dashboard) nos `onSuccess` de update config/activate/deactivate.

- [ ] **Step 1:** nas três linhas, trocar cada `bot.is_active` por `bot.status === 'active'` (botão de ação linha 299; badge linhas 332-333).
- [ ] **Step 2:** invalidar também as queries de lista de bots nos `onSuccess` de `updateConfigMutation` (linhas 160-166), `activateMutation` (linhas 169-174) e `deactivateMutation` (linhas 176-181) — as queries de lista ficam até 60 s stale; sem isso, badge/contador da lista e do Dashboard ficam desatualizados após a mutação. `queryKeys.bots.lists()` = `['bots', 'list']` casa por prefixo com `queryKeys.bots.list({ search })` (página `/bots`) e `queryKeys.bots.list({ status: 'active' })` (Dashboard). Substituir os três callbacks por:

```tsx
  // Update config mutation
  const updateConfigMutation = useMutation({
    mutationFn: (data: Partial<BotConfig>) => api.put(`/bots/${botId}/config`, data),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.detail(botId) })
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.lists() })
      setHasChanges(false)
    },
  })

  // Activate/Deactivate mutations
  const activateMutation = useMutation({
    mutationFn: () => api.post(`/bots/${botId}/activate`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.detail(botId) })
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.lists() })
    },
  })

  const deactivateMutation = useMutation({
    mutationFn: () => api.post(`/bots/${botId}/deactivate`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.detail(botId) })
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.lists() })
    },
  })
```

- [ ] **Step 3:** verificar: `grep -n "is_active" "web/admin/src/app/(dashboard)/bots/[id]/page.tsx"` sem resultados; `npx tsc --noEmit --incremental false` sem erros neste arquivo; `grep -n "queryKeys.bots.lists()" "web/admin/src/app/(dashboard)/bots/[id]/page.tsx"` com três resultados (um em cada mutation).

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

> O teste commitado em `internal/infrastructure/database/bot_repo_integration_test.go` é autoritativo (asserts panic-safe: checam `len` antes de indexar); o snippet abaixo é referência das asserções.

**Depends on:** [6]

**Files:**
- Create: `internal/infrastructure/database/bot_repo_integration_test.go`

**Verify:** `go test -tags integration ./internal/infrastructure/database/ -run TestBotRepository_FindByTenant_StatusFilter -v` — PASS contra o Postgres local do compose (env default de `testDBConfig`); a task cria tenant próprio isolado.

**Commit (controller only):** apenas o novo arquivo.

**Interfaces:**
- Consumes: filtro do Task 6; helpers do package (`NewPostgresDB`, `testDBConfig`, `seedTenant`, `RunMigrations`) e `entity.NewBot`.
- Produces: nada.

- [ ] **Step 1:** escrever o teste no padrão de `channel_repo_integration_test.go`; nomes determinísticos (`a-active-<suffix>`, `b-active-<suffix>`, `c-inactive-<suffix>`, `d-training-<suffix>`) para ordenar por `name asc` com `sort_by`/`sort_dir`:

```go
//go:build integration

package database

import (
	"context"
	"fmt"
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

	newBot := func(name string, status entity.BotStatus) *entity.Bot {
		b := entity.NewBot(tenantID, name, entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		b.ID = uuid.New().String()
		b.Status = status
		if err := repo.Create(ctx, b); err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return b
	}
	suffix := uuid.New().String()[:8]
	activeA := newBot("a-active-"+suffix, entity.BotStatusActive)
	activeB := newBot("b-active-"+suffix, entity.BotStatusActive)
	inactive := newBot("c-inactive-"+suffix, entity.BotStatusInactive)
	newBot("d-training-"+suffix, entity.BotStatusTraining)

	// status=active: só ativos (inactive e training ficam de fora).
	bots, total, err := repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 1, PageSize: 20, SortBy: "created_at", SortDir: "desc", Status: "active",
	})
	if err != nil {
		t.Fatalf("list active: %v", err)
	}
	if total != 2 || len(bots) != 2 {
		t.Fatalf("active list = %d bots, total %d; want 2", len(bots), total)
	}
	for _, b := range bots {
		if b.Status != entity.BotStatusActive {
			t.Fatalf("active filter returned %q (%s), want active", b.Status, b.Name)
		}
	}

	// status=inactive: só o inativo.
	bots, total, err = repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 1, PageSize: 20, SortBy: "created_at", SortDir: "desc", Status: "inactive",
	})
	if err != nil {
		t.Fatalf("list inactive: %v", err)
	}
	if total != 1 || len(bots) != 1 || bots[0].ID != inactive.ID || bots[0].Status != entity.BotStatusInactive {
		t.Fatalf("inactive list = %+v, total %d; want only %s", bots, total, inactive.ID)
	}

	// Sem filtro: total conta todos (2 active + inactive + training).
	_, totalAll, err := repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 1, PageSize: 20, SortBy: "created_at", SortDir: "desc",
	})
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if totalAll != 4 {
		t.Fatalf("unfiltered total = %d, want 4", totalAll)
	}

	// Paginação do filtro: page_size=1, offset não-zero (Page=2), ordenação
	// determinística name asc e total filtrado inalterado entre as páginas.
	page1, total1, err := repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 1, PageSize: 1, SortBy: "name", SortDir: "asc", Status: "active",
	})
	if err != nil {
		t.Fatalf("active page 1: %v", err)
	}
	if total1 != 2 || len(page1) != 1 || page1[0].ID != activeA.ID {
		t.Fatalf("active page 1 = %+v, total %d; want %s, total 2", page1, total1, activeA.ID)
	}

	page2, total2, err := repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 2, PageSize: 1, SortBy: "name", SortDir: "asc", Status: "active",
	})
	if err != nil {
		t.Fatalf("active page 2: %v", err)
	}
	if total2 != total1 || len(page2) != 1 || page2[0].ID != activeB.ID || page2[0].ID == page1[0].ID {
		t.Fatalf("active page 2 = %+v, total %d; want %s, total unchanged %d", page2, total2, activeB.ID, total1)
	}
}
```

(assinatura confirmada: `NewBotRepository(db *PostgresDB) *BotRepository`; `entity.NewBot` preenche `CreatedAt`/`UpdatedAt`/`Config`/`Channels`.)

### Task 9: Handler valida e repassa status

**Depends on:** [1, 7]

**Files:**
- Modify: `internal/api/handlers/bot.go:93-117` (`BotHandler.List`, baseada na main neste worktree; inicializador `params` já implementado em :109-115 — commit d9ee078)

**Verify:** `go test ./internal/api/handlers/ -run 'TestBotHandler_List' -v` — todos PASS (red do Task 7 agora verde); `go test ./internal/api/handlers/` do package inteiro.

**Commit (controller only):** apenas `bot.go`.

**Interfaces:**
- Consumes: `ListParams.Status` (Task 1); testes do Task 7.
- Produces: `GET /bots?status=` validado (`400` para valor inválido) e repassado ao repositório.

- [x] **Step 1 (implementado, commit d9ee078):** em `List` (linhas 93-117), **substituir** o inicializador existente `params := &repository.ListParams{...}` (hoje em linhas 109-115) — não adicionar um segundo `params :=`. Inserir o parse/validação de `status` antes dele e adicionar `Status: status` no mesmo literal; o bloco das linhas 99-108 (pré-implementation) fica:

```go
	// Parse pagination
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))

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

e no package do handler (mesmo arquivo `bot.go`; `entity` já está importado):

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
2. `go test -tags integration ./internal/infrastructure/database/ -run TestBotRepository_FindByTenant_StatusFilter -v` — PASS.
3. Gate de tipos/compilação do frontend: `docker compose -p linktor -f docker-compose.yml -f docker-compose.override.yml build admin` limpo (o `next build` do Compose roda o TypeScript com os build args corretos e é o gate autoritativo). O `npx tsc --noEmit --incremental false` no host é opcional e exige o `npm ci` local.
4. **API live autenticada** (stack do compose; API em `http://localhost:8081`, login demo `admin@demo.com`/`admin123`; `/bots` fica sob `protected`, então sem token responde `401`):
   - Login primeiro e capturar o token do envelope `{success, data:{access_token}}`:

```bash
API=http://localhost:8081/api/v1
curl -s -o /dev/null -w '%{http_code}\n' "$API/bots"    # 401 sem token
TOKEN=$(curl -s -X POST "$API/auth/login" -H 'Content-Type: application/json' \
  -d '{"email":"admin@demo.com","password":"admin123"}' | jq -r '.data.access_token')
AUTH="Authorization: Bearer $TOKEN"
```

   - Status inválido: `curl -s -o /dev/null -w '%{http_code}' -H "$AUTH" "$API/bots?status=abc"` → `400`; corpo com `.success == false` e `.error.code == "VALIDATION_ERROR"`.
   - `GET "$API/bots?status=active&page=1&page_size=20"` com `-H "$AUTH"` → `200`; assert nas linhas E na paginação: `jq -e '.data | all(.status == "active")'`, `jq -e '.pagination | has("total") and has("page") and has("page_size") and has("pages")'`, `.pagination.page == 1`, `.pagination.page_size == 20`, `.pagination.total == (.data | length)` (quando total ≤ 20).
   - `GET "$API/bots?status=inactive&page=1&page_size=20"` → `jq -e '.data | all(.status == "inactive")'` e os quatro campos de `.pagination` presentes; total sem filtro (`GET "$API/bots"`) `>=` total filtrado de `active` e de `inactive`.
   - Paginação filtrada: `GET "$API/bots?status=active&sort_by=name&sort_dir=asc&page=1&page_size=1"` e `page=2` → mesmo `.pagination.total` (`pages == total` com `page_size=1`), cada página com `(.data | length) <= 1`; se `total > 1`, a página 2 traz id diferente da página 1. Fixtures: garantir no stack pelo menos 2 bots `active`, 1 `inactive` e 1 `training` (criar via UI/API; ajustar o training com `UPDATE bots SET status='training' WHERE id='<bot-id>' AND tenant_id='<tenant-id>'` no Postgres do compose, exigindo exatamente 1 linha afetada — 0 linha indica fixture errada); confirmar que `training`/`inactive` nunca aparecem em `?status=active` e contam no total sem filtro.
5. **agent-browser no stack real** — login em `http://localhost:3000` com `admin@demo.com`/`admin123`; critérios de aceite 1-4 da spec:
   - Lista `/bots`: bot `active` → badge "Active"/"Ativo" e menu "Deactivate"/"Desativar"; bot `inactive` e bot `training` → badge "Inactive"/"Inativo" (secundário) e menu "Activate"/"Ativar" — `training` conta como não-ativo em todos os pontos da UI.
   - Detalhe `/bots/<id>`: bot `active` → badge "Active" e botão "Deactivate"; bot `inactive` ou `training` → badge "Inactive" e botão "Activate".
   - Ativar no detalhe (bot `inactive`/`training`) com cache já primado: antes de mutar, abrir `/bots` e `/dashboard` na mesma sessão (carga fresca); no detalhe, ativar e aguardar o refetch (badge "Active"/botão "Deactivate"); voltar a `/bots` e `/dashboard` SEM reload manual (dentro da janela de frescor de 60 s) — badge do card e contagem do Dashboard devem refletir a mudança pela invalidação de `queryKeys.bots.lists()` do Task 5. Desativar no detalhe e repetir o trajeto: ambos revertem para "Inactive"/"Activate" sem reload.
   - Dashboard `/dashboard`: o `StatCard` "Active Bots"/"Bots Ativos" exibe a contagem do filtro `GET /bots?status=active`; bot `inactive` e bot `training` não entram na contagem; a contagem muda no trajeto de invalidação acima, nos dois sentidos.

**Plan complete and saved to `docs/superpowers/2026-12-15-163453-bot-status-contract/plano-bot-status-contract.md`. Execution will be Subagent-Driven: one fresh subagent per task, each dispatched the moment its `Depends on:` tasks are approved and committed and its files are free — no phase barriers, maximum parallelism, review after every task.**