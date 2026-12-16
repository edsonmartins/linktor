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

	repo := NewBotRepository(db, newBotSecretsIntegrationEncryptor(t))
	tenantID := seedTenant(t, ctx, db)
	otherTenantID := seedTenant(t, ctx, db)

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
	botA := newBot(entity.BotStatusActive)
	botB := newBot(entity.BotStatusActive)
	botI := newBot(entity.BotStatusInactive)
	botT := newBot(entity.BotStatusTraining)
	botA.Name = "bot-active-a"
	botB.Name = "bot-active-b"
	botI.Name = "bot-inactive"
	if err := repo.Update(ctx, botA); err != nil {
		t.Fatalf("rename a: %v", err)
	}
	if err := repo.Update(ctx, botB); err != nil {
		t.Fatalf("rename b: %v", err)
	}
	if err := repo.Update(ctx, botI); err != nil {
		t.Fatalf("rename i: %v", err)
	}
	otherBot := &entity.Bot{
		ID:       uuid.New().String(),
		TenantID: otherTenantID,
		Name:     "bot-other-tenant-active",
		Type:     entity.BotTypeAI,
		Provider: entity.AIProviderOpenAI,
		Model:    "gpt-4",
		Status:   entity.BotStatusActive,
	}
	if err := repo.Create(ctx, otherBot); err != nil {
		t.Fatalf("create other tenant bot: %v", err)
	}

	bots, total, err := repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 1, PageSize: 20, SortBy: "created_at", SortDir: "desc", Status: "active",
	})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 2 || len(bots) != 2 {
		t.Fatalf("active list = %d bots, total %d; want 2", len(bots), total)
	}
	for _, b := range bots {
		if b.Status != entity.BotStatusActive {
			t.Fatalf("active list returned status %q", b.Status)
		}
		if b.ID == botT.ID {
			t.Fatalf("active list included the training bot %s", botT.ID)
		}
		if b.ID == otherBot.ID {
			t.Fatalf("active list included another tenant's bot %s", otherBot.ID)
		}
	}

	inactives, totalInactive, err := repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 1, PageSize: 20, SortBy: "created_at", SortDir: "desc", Status: "inactive",
	})
	if err != nil {
		t.Fatalf("list inactive: %v", err)
	}
	if totalInactive != 1 || len(inactives) != 1 || inactives[0].ID != botI.ID {
		t.Fatalf("inactive list = %d bots (total %d); want only %s", len(inactives), totalInactive, botI.ID)
	}

	trainings, totalTraining, err := repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 1, PageSize: 20, SortBy: "created_at", SortDir: "desc", Status: "training",
	})
	if err != nil {
		t.Fatalf("list training: %v", err)
	}
	if totalTraining != 1 || len(trainings) != 1 || trainings[0].ID != botT.ID || trainings[0].Status != entity.BotStatusTraining {
		t.Fatalf("training list = %d bots (total %d); want only %s", len(trainings), totalTraining, botT.ID)
	}

	allBots, totalAll, err := repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 1, PageSize: 20, SortBy: "name", SortDir: "asc",
	})
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if totalAll != 4 || len(allBots) != 4 {
		t.Fatalf("unfiltered total = %d, want 4 (active x2, inactive, training)", totalAll)
	}
	for _, b := range allBots {
		if b.ID == otherBot.ID {
			t.Fatalf("unfiltered list included another tenant's bot %s", otherBot.ID)
		}
	}

	emptyStatus, totalEmpty, err := repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 1, PageSize: 20, SortBy: "name", SortDir: "asc", Status: "",
	})
	if err != nil {
		t.Fatalf("list empty status: %v", err)
	}
	if totalEmpty != totalAll || len(emptyStatus) != len(allBots) {
		t.Fatalf("empty status total = %d (%d bots), want same as unfiltered total %d (%d bots)", totalEmpty, len(emptyStatus), totalAll, len(allBots))
	}
	for i := range allBots {
		if emptyStatus[i].ID != allBots[i].ID {
			t.Fatalf("empty status id[%d] = %s, want %s", i, emptyStatus[i].ID, allBots[i].ID)
		}
	}

	// Sem resultados: slice vazio não-nil para serializar como [] no JSON.
	empty, totalZero, err := repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 1, PageSize: 20, SortBy: "name", SortDir: "asc", Status: "nonexistent",
	})
	if err != nil {
		t.Fatalf("list no results: %v", err)
	}
	if empty == nil {
		t.Fatalf("no results returned nil slice; want empty non-nil slice")
	}
	if totalZero != 0 || len(empty) != 0 {
		t.Fatalf("no results = %d bots, total %d; want 0", len(empty), totalZero)
	}

	// Paginação do filtro: page_size=1 recorta linhas distintas e mantém o total.
	first, totalP1, err := repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 1, PageSize: 1, SortBy: "name", SortDir: "asc", Status: "active",
	})
	if err != nil {
		t.Fatalf("list page 1: %v", err)
	}
	if len(first) != 1 || totalP1 != 2 {
		t.Fatalf("page 1 = %d bots, total %d; want 1 e 2", len(first), totalP1)
	}
	if len(first) > 0 && first[0].ID != botA.ID {
		t.Fatalf("page 1 id = %s, want %s", first[0].ID, botA.ID)
	}
	second, totalP2, err := repo.FindByTenant(ctx, tenantID, &repository.ListParams{
		Page: 2, PageSize: 1, SortBy: "name", SortDir: "asc", Status: "active",
	})
	if err != nil {
		t.Fatalf("list page 2: %v", err)
	}
	if len(second) != 1 || totalP2 != 2 {
		t.Fatalf("page 2 = %d bots, total %d; want 1 e 2", len(second), totalP2)
	}
	if len(second) > 0 && second[0].ID != botB.ID {
		t.Fatalf("page 2 id = %s, want %s", second[0].ID, botB.ID)
	}
}
