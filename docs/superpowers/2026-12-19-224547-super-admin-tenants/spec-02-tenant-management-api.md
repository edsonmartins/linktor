# Spec 02 — API de gestão de tenants (`/admin/tenants`)

**Issue-mãe:** #13 — feat(admin): perfil de super administrador e gestão de tenants.
**Onda:** 2 (paralela a 03 e 04; depende da spec 01 para `super_admin` e grupo de plataforma).
**Branch sugerido:** `feat/issue-13-tenant-management-api`.

## Contexto

- `entity.Tenant` já tem `ID, Name, Slug, Plan, Status, Settings, Limits, CreatedAt, UpdatedAt`; `TenantStatusActive|Suspended|Cancelled`; `PlanFree`. `NewTenant(name, slug, plan)` cria `active`, settings vazio e limits do plano.
- `TenantRepository` (`internal/domain/repository/tenant.go`) só tem `Create`, `FindByID`, `FindBySlug`, `Update`, `Delete` (delete físico).
- `TenantService` tem `GetByID`, `Update` (nome/plano/settings) e `GetUsage`. `TenantHandler` expõe apenas `GET/PUT /tenant` (escopado ao tenant da sessão) e `GET /tenant/usage`.
- `Seed` cria o tenant demo com `PlanProfessional` (`internal/infrastructure/database/seed.go`).
- `tenants.slug` é `VARCHAR(100) UNIQUE NOT NULL`; `plan` default `'free'`; `status` default `'active'`.
- Decisão aprovada: "inativo" reusa `status = 'suspended'`; inativar/reativar = alternar `active` ↔ `suspended`. Dados nunca são apagados.

## Objetivo

Permitir que apenas `super_admin` crie, liste, consulte, edite e inative/reative tenants, com plano sempre `free`.

## Rotas (todas exigem `super_admin`, 403 para qualquer usuário de tenant)

Base: `/api/v1`.

| Método | Rota | Uso |
|---|---|---|
| POST | `/admin/tenants` | Criar tenant |
| GET | `/admin/tenants` | Listar com paginação/filtro/busca |
| GET | `/admin/tenants/:id` | Obter tenant |
| PUT | `/admin/tenants/:id` | Editar nome, status e configurações |

Sem rota `DELETE` (exclusão física fica fora; `TenantRepository.Delete` não é exposto).

### POST `/admin/tenants`

Request:
```json
{ "name": "Empresa X", "slug": "empresa-x", "settings": { "chave": "valor" } }
```
- `name` obrigatório (trim não vazio, ≤ 255).
- `slug` obrigatório: lowercase `[a-z0-9]` separado por hífen (`^[a-z0-9]+(?:-[a-z0-9]+)*$`), ≤ 100. Slugs são normalizados/validados como lowercase (maiúsculas → 400; sem normalização silenciosa).
- `settings` opcional (objeto `map[string]string`; ausente = `{}`).
- `plan` não é aceito: campo presente (inclusive `null`/`""`/`free`/outro) → 400. Sempre grava `plan = 'free'`, `limits = GetPlanLimits(PlanFree)`, `status = 'active'`.
- Resposta `201` com o tenant criado (`entity.Tenant`).
- Slug duplicado → `409 CONFLICT` (checar `FindBySlug` e mapear violação `unique` do Postgres para 409, cobrindo corrida).

### GET `/admin/tenants`

Query params:
- `page` (default 1, ≥1), `page_size` (default 20, 1..100; valores inválidos usam default, como nos demais handlers).
- `status`: opcional; `active|suspended|cancelled`; valor inválido → 400.
- `q`: opcional; busca case-insensitive em `name` ou `slug` (`ILIKE`), com `%`, `_` e `\` escapados no padrão; trim antes.
- Ordem determinística: `created_at DESC, id ASC`.
- Resposta `200` com `RespondWithMeta` (`data` = lista de `entity.Tenant`, `MetaResponse` padrão). Lista vazia → `[]`, não `null`.

### GET `/admin/tenants/:id`

- `id` inexistente ou malformado (não UUID) → `404 TENANT_NOT_FOUND`.
- `200` com `entity.Tenant`.

### PUT `/admin/tenants/:id`

Request:
```json
{ "name": "Novo nome", "status": "suspended", "settings": { "a": "b" } }
```
- Campos opcionais; omitido preserva o valor atual. `settings` presente substitui o mapa inteiro (não faz merge); `{}` limpa; omitido preserva.
- `name` presente: trim não vazio, ≤ 255.
- `status` presente: `active|suspended|cancelled`; outros → 400. Inativar = `suspended`; reativar = `active`.
- `slug` presente (qualquer valor, inclusive igual ao atual) → 400 (imutável após criação). `plan`/`limits` presentes → 400 (gestão de planos fora do escopo).
- Status do request não pode alterar `plan`, `limits` (exceto recalcular limits ao criar) nem `slug`; `updated_at` atualizado.
- `404 TENANT_NOT_FOUND` inexistente/malformado.
- `200` com tenant atualizado.

## Regras de negócio

- Toda criação via API grava `plan='free'`; tenant existente/seed também deve ser `free`: alterar `seed.go` para `entity.NewTenant("Demo Company", "demo", entity.PlanFree)` (substitui `PlanProfessional`). Nenhuma migração altera planos existentes.
- `GetPlanLimits` e campo `plan` permanecem; `PlanFree` continua retornando seus limites atuais.
- Nenhuma rota de tenant muda: `GET/PUT /tenant` continua escopado ao `tenant_id` da sessão, não aceita `status` no request (struct atual) e não altera `plan`.
- Isolamento: `super_admin` não acessa rotas de tenant; `tenant_id` enviado em body/query nas rotas `/admin/tenants` é ignorado (não existe override; `:id` é o único alvo).
- `PUT /admin/tenants/:id` com status `suspended` apenas grava o status; efeitos de bloqueio ficam na spec 03.

## Erros

- 400 validação (nome/slug/status/settings inválidos; campos proibidos presentes; JSON inválido).
- 403 para usuário de tenant; 401 sem autenticação.
- 404 tenant inexistente ou `:id` malformado.
- 409 slug duplicado (`CONFLICT`).
- `TenantRepository.List` adicionado à interface + `pkg/testutil/mock_repos.go` e mocks de teste; assinatura sugerida `List(ctx, params *repository.ListParams, status entity.TenantStatus, q string) ([]*entity.Tenant, int64, error)`.
- `TenantService` ganha `Create`, `List` e um update de plataforma (`UpdatePlatform`) sem alterar plano/slug e com status/settings; ou campos novos em `UpdateTenantInput` restritos ao handler de plataforma. O handler de tenant atual não pode expor status/plano.

## Swagger

- Anotações godoc nos quatro endpoints (tag `admin-tenants` ou `platform`), DTOs de request documentados; regenerar artefatos swagger do projeto (`docs/docs.go` e correlatos) conforme comando já usado no repositório.

## Testes

- Handler (unit, mock): criar com `plan` presente → 400; criar válido → 201 com `plan=free`, `status=active`, limits de free; slug duplicado → 409; list default/ paginação/ `status` inválido 400/ `q` encaminhado; get malformado/inexistente 404; update parcial preserva campos omitidos; update `settings` substitui; update com `slug`/`plan` → 400; status inválido → 400; não-admin/super_admin ausente → 403.
- Serviço (unit): `PlanFree` forçado na criação; `UpdatePlatform` não altera plano/slug; limites de free aplicados só na criação.
- Repositório (integration Postgres quando disponível): `List` com filtro de status, busca `ILIKE` em nome e slug, escape de `%`/`_`, paginação e ordem; conflito de slug; update.
- Rotas: registrar grupo `platform` (spec 01) e verificar 403 para `admin`/`owner`/`agent` em todas as rotas; 403 de `super_admin` em `/tenant` e `/users`.
- Cross-tenant: admin do tenant A continua recebendo 404 em recursos do tenant B (regressão); `PUT /admin/tenants/:id` de A não toca B (path define alvo).
- Seed: teste/ajuste garantindo tenant semeado com `plan=free`.

## Critérios de aceite

- `super_admin` cria, lista (paginação, status, busca por nome/slug), consulta e edita/inativa/reativa tenants.
- Todo tenant criado pela API ou pelo seed nasce com `plan = 'free'`.
- Inativação grava `status = suspended` e preserva todos os dados; reativação volta a `active`.
- Usuário de tenant recebe 403 nas rotas `/admin/tenants`.
- Swagger atualizado; `go vet ./...`, `go build ./...` e testes verdes.

## Fora do escopo

- Efeitos do tenant suspenso em login/webhooks/envios (spec 03).
- Criação/gestão do owner (spec 05).
- Gestão de planos, cobrança, exclusão física, edição de slug.
- UI (spec 06).
