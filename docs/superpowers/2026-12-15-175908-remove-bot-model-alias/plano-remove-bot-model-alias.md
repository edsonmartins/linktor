# Remoção do Apelido do Modelo Custom — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Remover o campo de apelido do modelo customizado (`CustomModelAlias` / `custom_model_alias`) da entidade, do serviço, dos handlers, do admin e dos docs, sem migração de banco e sem lógica de compatibilidade.

**Architecture:** Remoção pura: o campo sai de `entity.BotConfig`, dos inputs do serviço e dos contratos dos handlers. O decoder JSON já ignora a chave em JSONB legado (`json.Unmarshal` sem `DisallowUnknownFields`) e ela deixa de ser gravada quando `bots.config` é reserializado por um update bem-sucedido (`json.Marshal` de `entity.BotConfig` no `BotRepository.Update`). A ordem do grafo é "referências primeiro, declaração depois": primeiro a validação exclusiva do apelido sai mantendo os campos, depois as fixtures/UI/handlers deixam de usar o apelido (verdes), só então os campos dos inputs e o campo da entidade são apagados. Contratos finais de JSON legado (entidade e JSONB) e de cliente antigo (handler) são cobertos por tasks de teste após a remoção, com o verified de integração sempre em PostgreSQL descartável.

**Tech Stack:** Go 1.26 + Gin + pgx + testify (backend); Next.js 16 + React 19 + TypeScript + next-intl (admin); Docker `pgvector/pgvector:pg16` para os testes de integração do JSONB legado.

## Global Constraints

- Sem migração e sem lógica de compatibilidade: JSONB legado com `custom_model_alias` é ignorado pelo decoder; a chave some quando `bots.config` é reserializado por uma atualização bem-sucedida. Registros não regravados podem mantê-la.
- A API não exige, não usa e não retorna `custom_model_alias`. Cliente antigo enviando a chave segue o tratamento existente de campos JSON desconhecidos — **não** adicionar lógica de compatibilidade.
- Preservar integralmente: validação de `custom_base_url` válida e `model` não vazio para `provider == "custom"`, a descoberta **Ver modelos** e as regras de token (preservação em vazio/`__redacted__`, limpeza via `tokenless`, criptografia em repouso e redação nas respostas).
- Sem resquícios: ao final, `git grep -iE "custom.?model.?alias|customalias|custom-alias|customModelAlias"` na raiz do worktree retorna apenas os docs da remoção (`docs/superpowers/2026-12-15-175908-remove-bot-model-alias/`) e os testes explícitos de ausência/compatibilidade (`internal/domain/entity/bot_test.go`, `internal/api/handlers/bot_custom_config_test.go`, `internal/infrastructure/database/bot_secrets_integration_test.go`). Nenhuma outra ocorrência.
- Onde um teste usava o apelido como marcador de "campo persistido alterado", substituir por campo persistido equivalente que mantenha a finalidade da asserção (aqui: `SystemPrompt`, campo não sensível e sem efeito colateral de destino/token).
- Alinhar a spec e o plano originais (`docs/superpowers/2026-12-15-093214-bot-custom-model/`) removendo as menções ao apelido, sem reescrever o resto.
- Cada task escreve **exatamente um arquivo**; só o controller commita (apenas o arquivo da task, após o implementador reportar).
- Go: após edições estruturais, rodar `gofmt -w <arquivo>` e confirmar `gofmt -l <arquivo>` sem saída.
- **Leituras reservadas (check vs. escrita concorrente):** quando o Verify de uma task lê arquivos de outra task sem `Depends on:` (pacote Go compilado inteiro em `go test`/`go vet`, `tsc` sobre `web/admin/`), a task declara `**Read reservation:** <escopo>` e o controller só executa esse Verify quando nenhuma outra task está com escrita em andamento nesse escopo; isso não vira dependência de entrega.
- Frontend sem testes automatizados: verificação por type-check `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` a partir de `web/admin`, e verificação manual no admin (criar/editar/converter sem apelido usando **Ver modelos**) na verificação global.
- Comandos Go rodam a partir da raiz do worktree; comandos de TypeScript rodam a partir de `web/admin`.

## Setup (controller — executar uma vez antes de despachar a Fase 1)

- [ ] Instalar dependências do admin a partir do lockfile, sem alterá-lo.

Run (a partir de `web/admin`): `npm ci --no-audit --no-fund`
Expected: PASS. Verificar que o lockfile continua intacto: `git status --short -- web/admin/package-lock.json` (a partir da raiz) não imprime nada. Nenhuma task roda `npm install`.

- [ ] Registrar a baseline verde do backend (todos os testes deste plano rodam contra esta base).

Run: `go build ./... && go test ./internal/domain/entity/ ./internal/application/service/ ./internal/api/handlers/ ./internal/infrastructure/database/`
Expected: PASS em todos. Se já houver falha, registrá-la antes de despachar a Fase 1.

- [ ] Definir no PowerShell o procedimento Docker descartável usado pelos Verifies de integração (Tasks 12, 21 e verificação global). Requer Docker local; nunca apontar para banco de dev, compartilhado ou pré-existente. A porta é escolhida pelo Docker, ligada só ao loopback; o container não usa volumes do host. A suíte `TestMigrations` não entra no filtro, pois apaga o schema `public`.

Run (definir na sessão PowerShell, a partir da raiz do worktree):

```powershell
function Test-DisposableBotIntegration {
    param([Parameter(Mandatory = $true)][string]$TestFilter)
    $name = "linktor-remove-alias-" + [guid]::NewGuid()
    docker run --rm -d --name $name -e POSTGRES_USER=linktor -e POSTGRES_PASSWORD=linktor -e POSTGRES_DB=linktor -p 127.0.0.1::5432 pgvector/pgvector:pg16 | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'PostgreSQL descartável indisponível' }
    $keys = 'HOST','PORT','USER','PASSWORD','DATABASE' | ForEach-Object { "LINKTOR_DATABASE_$_" }
    $saved = @{}
    foreach ($key in $keys) { $saved[$key] = [Environment]::GetEnvironmentVariable($key) }
    try {
        $ready = $false
        for ($i = 0; $i -lt 30; $i++) {
            docker exec $name pg_isready -h 127.0.0.1 -U linktor -d linktor | Out-Null
            if ($LASTEXITCODE -eq 0) { $ready = $true; break }
            Start-Sleep -Seconds 1
        }
        if (-not $ready) { throw 'PostgreSQL não ficou pronto' }
        $binding = docker port $name 5432/tcp
        if ($LASTEXITCODE -ne 0 -or $binding -notmatch '^127\.0\.0\.1:(\d+)$') { throw 'Porta isolada inválida' }
        $env:LINKTOR_DATABASE_PORT = $Matches[1]
        $env:LINKTOR_DATABASE_HOST = '127.0.0.1'
        $env:LINKTOR_DATABASE_USER = 'linktor'
        $env:LINKTOR_DATABASE_PASSWORD = 'linktor'
        $env:LINKTOR_DATABASE_DATABASE = 'linktor'
        go test -tags=integration -count=1 ./internal/infrastructure/database/ -run $TestFilter -v
        if ($LASTEXITCODE -ne 0) { throw "Integração falhou: $TestFilter" }
    } finally {
        foreach ($key in $keys) { [Environment]::SetEnvironmentVariable($key,$saved[$key]) }
        docker rm -f -v $name | Out-Null
    }
}
```

Expected: função definida sem saída. Cada chamada cria e remove seu próprio container efêmero; sem Docker a task correspondente não é verificada nem aprovada.

---

## Phase 1: Alinhar docs e retirar referências unitárias iniciais

> **Execution:** non-blocking — level 1 of the dependency graph. Cada task aqui começa assim que seu `Depends on:` estiver aprovado e commitado e seu arquivo estiver livre; não espera a fase anterior terminar nem as colegas de fase. 5 tasks, um subagente cada, despachadas conforme ficam disponíveis.

### Task 1: Docs — alinhar a spec original

**Depends on:** []

**Files:**
- Modify: `docs/superpowers/2026-12-15-093214-bot-custom-model/spec-bot-custom-model.md:5,24,48,49,60,70,79`

**Verify:** `git grep -n -iE "custom.?model.?alias|customalias|custom-alias|customModelAlias|apelido|non-empty alias|missing alias" -- docs/superpowers/2026-12-15-093214-bot-custom-model/spec-bot-custom-model.md`

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: nada.
- Produces: a spec original sem nenhuma menção ao apelido, coerente com a implementação removida.

- [ ] **Step 1: Aplicar as sete edições**

1. Linha 5 — substituir `endpoint próprio: apelido, URL, id do modelo e token` por `endpoint próprio: URL, id do modelo e token`.
2. Linha 24 — apagar a linha da tabela: `| `custom_model_alias` | string | Apelido dado pelo usuário |`.
3. Linha 48 — substituir `e os campos `custom_model_alias`, `custom_base_url`, `custom_api_key`` por `e os campos `custom_base_url`, `custom_api_key``.
4. Linha 49 — substituir `exige `custom_base_url` válida (http/https), `custom_model_alias` não vazio e `model` não vazio;` por `exige `custom_base_url` válida (http/https) e `model` não vazio;`.
5. Linha 60 — substituir `exibir campos Apelido, URL, Token` por `exibir campos URL, Token`.
6. Linha 70 — substituir `provider `custom`, apelido, URL, token opcional e modelo escolhido` por `provider `custom`, URL, token opcional e modelo escolhido`.
7. Linha 79 — substituir `(apelido, URL, token, Ver modelos, selecionar, salvar)` por `(URL, token, Ver modelos, selecionar, salvar)`.

- [ ] **Step 2: Verificar**

Run (a partir da raiz): `git grep -n -iE "custom.?model.?alias|customalias|custom-alias|customModelAlias|apelido|non-empty alias|missing alias" -- docs/superpowers/2026-12-15-093214-bot-custom-model/spec-bot-custom-model.md`
Expected: sem saída (exit code 1 do `git grep` = nenhuma ocorrência).

### Task 2: Docs — alinhar o plano original

**Depends on:** []

**Files:**
- Modify: `docs/superpowers/2026-12-15-093214-bot-custom-model/plano-bot-custom-model.md` (linhas 5, 7, 14, 19, 180, 208, 283, 293, 301, 311, 335, 342, 356, 391, 405, 440, 454, 823, 1268, 1358-1366, 1613, 1618-1620, 1774-1799, 2558, 2592, 2628, 2726-2728, 2962, 2967-2969, 3156-3163, 3169, 3177, 3185, 3193, 3213, 3222, 3270, 3373, 3377, 3398, 3725, 3735, 4011, 4047, 4060, 4097, 4130, 4184-4186, 4850, 5079, 5177, 5183, 5196, 5254, 5362, 5366, 5650, 5653, 5654)

**Verify:** `git grep -n -iE "custom.?model.?alias|customalias|custom-alias|customModelAlias|apelido|non-empty alias|missing alias" -- docs/superpowers/2026-12-15-093214-bot-custom-model/plano-bot-custom-model.md`

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: nada.
- Produces: o plano original sem nenhuma menção ao apelido (goal, restrições, passos de UI, trechos de código e verificação manual), incluindo os trechos das linhas 2558/2592/2628, o comentário `non-empty alias` da linha 2962, o caso `missing alias` das linhas 3156-3163 e o marcador de rotação com `SystemPrompt` nas linhas 5362/5366.

Aplicar por conteúdo (o texto é único salvo indicação de contagem); as linhas se deslocam a cada edição, então trabalhar de baixo para cima ou localizar pelo texto.

- [ ] **Step 1: Prosa e restrições globais**

1. Linha 5 (Goal) — substituir `próprio (apelido, URL, token opcional, descoberta de modelos via **Ver modelos**)` por `próprio (URL, token opcional, descoberta de modelos via **Ver modelos**)`.
2. Linha 7 (Architecture) — substituir ``três campos novos em `entity.BotConfig` `` por ``dois campos novos em `entity.BotConfig`: `custom_base_url` e `custom_api_key` ``.
3. Linha 14 — substituir ``: `custom_model_alias`, `custom_base_url`, `custom_api_key` (todos string).`` por ``: `custom_base_url`, `custom_api_key` (todos string).``.
4. Linha 19 — substituir ``(`http` ou `https`, não vazia), `custom_model_alias` não vazio e `model` não vazio;`` por ``(`http` ou `https`, não vazia) e `model` não vazio;``.
5. Linha 180 — substituir ``campos `BotConfig.CustomModelAlias`, `BotConfig.CustomBaseURL`, `BotConfig.CustomAPIKey` (json `custom_model_alias`/`custom_base_url`/`custom_api_key`, `omitempty`)`` por ``campos `BotConfig.CustomBaseURL`, `BotConfig.CustomAPIKey` (json `custom_base_url`/`custom_api_key`, `omitempty`)``.
6. Linha 335 — apagar `` `bots.customAlias`, `` e `` `bots.detail.customAlias`, `` da lista de chaves.

- [ ] **Step 2: Trechos de código Go**

Apagar/substituir estas linhas (o item indica a contagem de ocorrências idênticas):

1. ``	CustomModelAlias string `json:"custom_model_alias,omitempty"` `` (1×, linha 208).
2. ``	CustomModelAlias string `json:"custom_model_alias"` `` (1×, linha 4011).
3. ``	CustomModelAlias *string `json:"custom_model_alias"` `` (2×, linhas 4047 e 4060).
4. ``		CustomModelAlias: req.CustomModelAlias, `` (2×, linhas 4097 e 4130).
5. ``	bot.Config.CustomModelAlias = "meu endpoint" `` (2×, linhas 823 e 5254).
6. ``	bot.Config.CustomModelAlias = "meu" `` (3×, linhas 3270, 3398 e 5079).
7. ``	alias := "meu endpoint" `` (2×, linhas 3373 e 5177).
8. ``		CustomModelAlias: &alias, `` (2×, linhas 3377 e 5183).
9. ``		CustomModelAlias: "meu endpoint", `` (2×, linhas 3725 e 4850).
10. `		CustomModelAlias: "meu endpoint", CustomBaseURL: "https://api.exemplo.com/v1/",` (1×, linha 3213) → `		CustomBaseURL: "https://api.exemplo.com/v1/",`.
11. `				CustomModelAlias: "meu endpoint", CustomBaseURL: "ftp://invalid",` (1×, linha 3169) → `				CustomBaseURL: "ftp://invalid",`.
12. `				CustomModelAlias: "meu endpoint", CustomBaseURL: "https://api.exemplo.com/v1?x=1",` (1×, linha 3177) → `				CustomBaseURL: "https://api.exemplo.com/v1?x=1",`.
13. `				CustomModelAlias: "meu endpoint", CustomBaseURL: "https://api.exemplo.com/v1#frag",` (1×, linha 3185) → `				CustomBaseURL: "https://api.exemplo.com/v1#frag",`.
14. `				CustomModelAlias: "meu endpoint", CustomBaseURL: "https://user:pass@api.exemplo.com/v1",` (1×, linha 3193) → `				CustomBaseURL: "https://user:pass@api.exemplo.com/v1",`.
15. `	if bot.Config.CustomModelAlias != "meu endpoint" || bot.Config.CustomAPIKey != "sk-1" {` (1×, linha 3222) → `	if bot.Config.CustomAPIKey != "sk-1" {`.
16. ``	assert.Equal(t, "meu endpoint", saved.CustomModelAlias) `` (1×, linha 3735).
17. ``	assert.Equal(t, "meu endpoint", stored.Config.CustomModelAlias) `` (1×, linha 5196).
18. ``	got.Config.CustomModelAlias = "outro" `` (1×, linha 5362) → ``	got.Config.SystemPrompt = "prompt apos token redigido" ``.
19. ``	assert.Equal(t, "outro", got2.Config.CustomModelAlias) `` (1×, linha 5366) → ``	assert.Equal(t, "prompt apos token redigido", got2.Config.SystemPrompt) ``.
20. ``	CustomModelAlias string // user-given alias `` (1×, linha 2558).
21. ``	CustomModelAlias *string `` (1×, linha 2592).
22. ``	bot.Config.CustomModelAlias = input.CustomModelAlias `` (1×, linha 2628).
23. Linha 2962 (comentário) — substituir `// base URL, non-empty alias and non-empty model. The token stays optional.` por `// base URL and non-empty model. The token stays optional.`.

E apagar estes blocos inteiros:

```go
	if input.CustomModelAlias != nil {
		bot.Config.CustomModelAlias = *input.CustomModelAlias
	}
```

```go
	if bot.Config.CustomModelAlias == "" {
		return errors.New(errors.ErrCodeBadRequest, "custom_model_alias is required when provider is custom")
	}
```

```go
	if req.CustomModelAlias != nil {
		config.CustomModelAlias = *req.CustomModelAlias
	}
```

```go
		{
			name: "missing alias",
			input: &CreateBotInput{
				TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
				Provider: entity.AIProviderCustom, Model: "modelo-1",
				CustomBaseURL: "https://api.exemplo.com/v1",
			},
		},
```

- [ ] **Step 3: Trechos de código TypeScript**

1. Apagar as 4 ocorrências da linha `  custom_model_alias?: string` (linhas 283, 293, 301 e 311).
2. Linha 1268 — apagar `        custom_model_alias: '',`.
3. Linhas 1358-1366 — apagar o bloco do campo de apelido do formulário de criação:

```tsx
                <div className="grid gap-2">
                  <Label htmlFor="custom-alias">{t('customAlias')}</Label>
                  <Input
                    id="custom-alias"
                    value={formData.custom_model_alias ?? ''}
                    onChange={(e) => setFormData({ ...formData, custom_model_alias: e.target.value })}
                    required
                  />
                </div>
```

4. Linha 1613 — substituir `    const { custom_model_alias, custom_base_url, ...generalConfig } = config` por `    const { custom_base_url, ...generalConfig } = config`.
5. Linhas 1618-1620 — apagar:

```ts
      if (custom_model_alias !== undefined && custom_model_alias !== bot.config?.custom_model_alias) {
        botPayload.custom_model_alias = custom_model_alias
      }
```

6. Linhas 1774-1799 — substituir o grid de duas colunas com apelido + URL por apenas a URL (mesma forma do código real após a remoção):

```tsx
                    <div className="grid grid-cols-2 gap-4">
                      <div className="space-y-2">
                        <Label>{t('customAlias')}</Label>
                        <Input
                          value={config.custom_model_alias ?? bot.config?.custom_model_alias ?? ''}
                          onChange={(e) => {
                            setConfig({ ...config, custom_model_alias: e.target.value })
                            setHasChanges(true)
                          }}
                        />
                      </div>
                      <div className="space-y-2">
                        <Label>{t('customBaseUrl')}</Label>
                        <Input
                          type="url"
                          placeholder="https://api.exemplo.com/v1"
                          value={config.custom_base_url ?? bot.config?.custom_base_url ?? ''}
                          onChange={(e) => {
                            invalidateCustomModels()
                            setSelectedModel('')
                            setConfig({ ...config, custom_base_url: e.target.value })
                            setHasChanges(true)
                          }}
                        />
                      </div>
                    </div>
```

por:

```tsx
                    <div className="space-y-2">
                      <Label>{t('customBaseUrl')}</Label>
                      <Input
                        type="url"
                        placeholder="https://api.exemplo.com/v1"
                        value={config.custom_base_url ?? bot.config?.custom_base_url ?? ''}
                        onChange={(e) => {
                          invalidateCustomModels()
                          setSelectedModel('')
                          setConfig({ ...config, custom_base_url: e.target.value })
                          setHasChanges(true)
                        }}
                      />
                    </div>
```

- [ ] **Step 4: Chaves i18n nos trechos JSON**

Apagar as 6 linhas (cada par `bots`/`bots.detail` dos três catálogos):

- `    "customAlias": "Alias",` (2×, linhas 342 e 440)
- `      "customAlias": "Alias",` (2×, linhas 356 e 454)
- `    "customAlias": "Apelido",` (1×, linha 391)
- `      "customAlias": "Apelido",` (1×, linha 405)

- [ ] **Step 5: Verificação manual final**

1. Linha 5650 — substituir `preencher Apelido e URL` por `preencher URL`.
2. Linha 5653 — substituir `preencher Apelido/URL` por `preencher URL`.
3. Linha 5654 — substituir `salvar altera apelido/URL/modelo` por `salvar altera URL/modelo`.

- [ ] **Step 6: Verificar**

Run (a partir da raiz): `git grep -n -iE "custom.?model.?alias|customalias|custom-alias|customModelAlias|apelido|non-empty alias|missing alias" -- docs/superpowers/2026-12-15-093214-bot-custom-model/plano-bot-custom-model.md`
Expected: sem saída (exit code 1 do `git grep` = nenhuma ocorrência).

Além do `git grep`, conferir a seção **Architecture** (linha 7): deve conter ``dois campos novos em `entity.BotConfig`: `custom_base_url` e `custom_api_key` `` e ser a única linha do arquivo com `campos novos em` (ou seja, não restou `três campos novos`):

Run (a partir da raiz): `git grep -n -F "dois campos novos em" -- docs/superpowers/2026-12-15-093214-bot-custom-model/plano-bot-custom-model.md; git grep -c -F "campos novos em" -- docs/superpowers/2026-12-15-093214-bot-custom-model/plano-bot-custom-model.md`
Expected: a primeira busca retorna exatamente a linha 7 com ``dois campos novos em `entity.BotConfig`: `custom_base_url` e `custom_api_key` ``; a segunda retorna `docs/superpowers/2026-12-15-093214-bot-custom-model/plano-bot-custom-model.md:1` (só a linha 7 tem `campos novos em`, então não restou `três campos novos`).

### Task 3: Teste de serviço — remover o caso "missing alias"

**Depends on:** []

**Files:**
- Modify: `internal/application/service/bot_test.go:899-906`

**Verify:** `go test ./internal/application/service/ -run 'TestBotService_Create_CustomValidationAndNormalization' -v`

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: `service.CreateBotInput` (o campo `CustomModelAlias` continua existindo até a Task 18).
- Produces: `TestBotService_Create_CustomValidationAndNormalization` sem o caso `missing alias`; os demais casos continuam com apelido e verdes com a validação ainda ativa — habilita a Task 6 a remover a validação sem quebrar este teste.

- [ ] **Step 1: Apagar o caso "missing alias"**

Remover o bloco inteiro (o caso deixa de existir; a regra será removida na Task 6):

```go
		{
			name: "missing alias",
			input: &CreateBotInput{
				TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
				Provider: entity.AIProviderCustom, Model: "modelo-1",
				CustomBaseURL: "https://api.exemplo.com/v1",
			},
		},
```

- [ ] **Step 2: Formatar e verificar**

Run: `gofmt -w internal/application/service/bot_test.go; gofmt -l internal/application/service/bot_test.go; go test ./internal/application/service/ -run 'TestBotService_Create_CustomValidationAndNormalization' -v`
Expected: `gofmt -l` sem saída; teste PASS (os casos restantes ainda enviam apelido, então a validação atual continua satisfeita).

### Task 4: Teste da entidade — limpeza sem apelido

**Depends on:** []

**Files:**
- Modify: `internal/domain/entity/bot_test.go:11-46`

**Verify:** `go test ./internal/domain/entity/ -run 'TestBot_MarshalJSON' -v`

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: `entity.NewBot`, `entity.BotConfig`, `entity.RedactedSecret` (existentes; o campo `CustomModelAlias` ainda existe até a Task 19).
- Produces: `TestBot_MarshalJSON_RedactsCustomAPIKey` sem uso do apelido — habilita a Task 19 a remover o campo da entidade; o lock-in do JSON legado com apelido não vazio fica na Task 20, depois da remoção.

- [ ] **Step 1: Substituir o teste de redação**

Trocar a função `TestBot_MarshalJSON_RedactsCustomAPIKey` por esta versão (remove a atribuição do apelido e troca a asserção de presença pela de ausência):

```go
func TestBot_MarshalJSON_RedactsCustomAPIKey(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderCustom, "modelo-1")
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIKey = "sk-super-secret"

	// Both the value and the pointer must redact the token, keyed by the
	// exact JSON names, so a renamed key or a broken receiver cannot pass.
	tests := []struct {
		name  string
		input any
	}{
		{"Bot", *bot},
		{"*Bot", bot},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := json.Marshal(tt.input)
			require.NoError(t, err)

			var got struct {
				Config map[string]any `json:"config"`
			}
			require.NoError(t, json.Unmarshal(raw, &got))

			// The token never leaks; the removed alias key never comes back.
			assert.NotContains(t, string(raw), "sk-super-secret")
			assert.Equal(t, RedactedSecret, got.Config["custom_api_key"])
			assert.NotContains(t, string(raw), "custom_model_alias")
			assert.Equal(t, "https://api.exemplo.com/v1", got.Config["custom_base_url"])
		})
	}

	// The in-memory struct is untouched (redaction happens on a copy).
	assert.Equal(t, "sk-super-secret", bot.Config.CustomAPIKey)
}
```

- [ ] **Step 2: Formatar e verificar**

Run: `gofmt -w internal/domain/entity/bot_test.go; gofmt -l internal/domain/entity/bot_test.go; go test ./internal/domain/entity/ -run 'TestBot_MarshalJSON' -v`
Expected: `gofmt -l` sem saída; testes PASS. Esta task é a limpeza intermediária: com o campo ainda presente e vazio, `omitempty` o omite — o lock-in do JSON legado com apelido não vazio é adicionado na Task 20, após a Task 19 remover o campo.

### Task 5: Teste de secrets do bot — sem apelido

**Depends on:** []

**Files:**
- Modify: `internal/infrastructure/database/bot_secrets_test.go:22-35`

**Verify:** `go test ./internal/infrastructure/database/ -run 'TestBotSecrets_prepareForCreate_EncryptsPlaintext' -v`

**Read reservation:** `internal/infrastructure/database/` e `internal/application/service/bot.go` — o `go test` também compila o pacote de serviço, cujo `bot.go` a Task 6 pode estar editando. Só rodar os comandos Go do Step 2 depois que o controller obtiver ambas as reservas; mantê-las até o fim do check.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: `prepareBotSecretsForCreate`, `entity.BotConfig` (existentes).
- Produces: `TestBotSecrets_prepareForCreate_EncryptsPlaintext` sem apelido — habilita a Task 19 a remover o campo da entidade; a Task 12 (`go vet -tags=integration` do mesmo pacote) compila este arquivo.

- [ ] **Step 1: Remover as duas ocorrências**

Em `TestBotSecrets_prepareForCreate_EncryptsPlaintext`, apagar:

```go
		CustomModelAlias: "meu endpoint",
```

e

```go
		assert.Equal(t, "meu endpoint", saved.CustomModelAlias)
```

- [ ] **Step 2: Formatar e verificar**

Run: `gofmt -w internal/infrastructure/database/bot_secrets_test.go; gofmt -l internal/infrastructure/database/bot_secrets_test.go; go test ./internal/infrastructure/database/ -run 'TestBotSecrets_prepareForCreate_EncryptsPlaintext' -v`
Expected: `gofmt -l` sem saída; teste PASS.

---

## Phase 2: Retirar a validação exclusiva do apelido (mantendo campos)

> **Execution:** non-blocking — level 2 of the dependency graph. Cada task aqui começa assim que seu `Depends on:` estiver aprovado e commitado e seu arquivo estiver livre; não espera a fase anterior terminar nem as colegas de fase. 1 task, um subagente, despachada assim que ficar disponível.

### Task 6: Serviço — remover a validação exclusiva do apelido (mantendo campos)

**Depends on:** [3] — a Task 3 retirou o caso de teste que exigia erro por apelido ausente; esta task remove só a validação e mantém inputs e atribuições.

**Files:**
- Modify: `internal/application/service/bot.go:964-972`

**Verify:** `go test ./internal/application/service/ -run 'TestBotService_(Create_CustomValidationAndNormalization|Update_ReplacingUnavailableCredentialClearsFlag|Update_CustomTokenBinding|Update_ProviderSwitchToCustomValidated|UpdateConfig_CustomValidationAndModel|RejectsBlankCustomAPIKey)' -v`

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: teste da Task 3 sem o caso `missing alias`.
- Produces: `validateCustomBotConfig` exige apenas `custom_base_url` válida e `model` não vazio, mantendo `CreateBotInput.CustomModelAlias`, `UpdateBotInput.CustomModelAlias` e as atribuições intactas (removidas depois pela Task 18); habilita as Tasks 7–12 a criar/editar/converter/salvar sem apelido com commits verdes.

- [ ] **Step 1: Apagar a validação exclusiva e corrigir o comentário**

Em `validateCustomBotConfig`, remover o bloco:

```go
	if bot.Config.CustomModelAlias == "" {
		return errors.New(errors.ErrCodeBadRequest, "custom_model_alias is required when provider is custom")
	}
```

E substituir o comentário da função:

```go
// validateCustomBotConfig enforces the custom-provider requirements: valid
// base URL, non-empty alias and non-empty model. The token stays optional.
```

por:

```go
// validateCustomBotConfig enforces the custom-provider requirements: valid
// base URL and non-empty model. The token stays optional.
```

- [ ] **Step 2: Formatar e verificar**

Run: `gofmt -w internal/application/service/bot.go; gofmt -l internal/application/service/bot.go; go test ./internal/application/service/ -run 'TestBotService_(Create_CustomValidationAndNormalization|Update_ReplacingUnavailableCredentialClearsFlag|Update_CustomTokenBinding|Update_ProviderSwitchToCustomValidated|UpdateConfig_CustomValidationAndModel|RejectsBlankCustomAPIKey)' -v`
Expected: `gofmt -l` sem saída; testes PASS. As fixtures ainda usam o apelido e o campo continua existindo, então compilação e testes permanecem verdes.

---

## Phase 3: Limpar fixtures sem apelido e remover o campo das páginas admin

> **Execution:** non-blocking — level 3 of the dependency graph. Cada task aqui começa assim que seu `Depends on:` estiver aprovado e commitado e seu arquivo estiver livre; não espera a fase anterior terminar nem as colegas de fase. 6 tasks, um subagente cada, despachadas conforme ficam disponíveis.

### Task 7: Admin — remover o campo do formulário de criação

**Depends on:** [6] — a validação do backend deixou de exigir apelido; sem essa remoção o formulário sem apelido não salvaria.

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx:330,350,359,363,479-487`

**Verify:** `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` (a partir de `web/admin`)

**Read reservation:** `web/admin/` — o `tsc` lê o projeto inteiro; rodar o Verify quando nenhuma outra task estiver escrevendo em `web/admin/`.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: `validateCustomBotConfig` sem exigir apelido (Task 6); `CreateBotInput` (`web/admin/src/types/index.ts`, o campo continua existindo até a Task 16), `isCustomUrl`, `showValidationError`, `invalidateCustomModels` (existentes).
- Produces: o formulário de criação sem apelido e sem `t('customAlias')`; habilita as Tasks 13–15 (i18n) e a Task 16 (tipos) a removerem as chaves/campos.

- [ ] **Step 1: Remover o estado inicial do reset**

Em `createMutation.onSuccess`, apagar a linha:

```ts
        custom_model_alias: '',
```

- [ ] **Step 2: Remover do payload de criação**

Em `buildCreatePayload`, substituir:

```ts
    if (formData.provider !== 'custom') return payload
    return {
      ...payload,
      custom_model_alias: (formData.custom_model_alias ?? '').trim(),
      custom_base_url: (formData.custom_base_url ?? '').trim(),
      custom_api_key: formData.custom_api_key ?? '',
    }
```

por:

```ts
    if (formData.provider !== 'custom') return payload
    return {
      ...payload,
      custom_base_url: (formData.custom_base_url ?? '').trim(),
      custom_api_key: formData.custom_api_key ?? '',
    }
```

- [ ] **Step 3: Remover da validação do submit**

Em `handleSubmit`, substituir:

```ts
    if (formData.provider === 'custom') {
      const alias = (formData.custom_model_alias ?? '').trim()
      const model = formData.model
      // trim() only detects blank; the ID is compared and sent verbatim.
      if (
        !alias ||
        !isCustomUrl((formData.custom_base_url ?? '').trim()) ||
        !model.trim() ||
        !customModels.includes(model)
      ) {
```

por:

```ts
    if (formData.provider === 'custom') {
      const model = formData.model
      // trim() only detects blank; the ID is compared and sent verbatim.
      if (
        !isCustomUrl((formData.custom_base_url ?? '').trim()) ||
        !model.trim() ||
        !customModels.includes(model)
      ) {
```

- [ ] **Step 4: Remover o campo do JSX**

No bloco `{formData.provider === 'custom' && (...)}`, apagar o primeiro `<div className="grid gap-2">` (o do apelido), mantendo o de `custom-base-url` como primeiro campo:

```tsx
                <div className="grid gap-2">
                  <Label htmlFor="custom-alias">{t('customAlias')}</Label>
                  <Input
                    id="custom-alias"
                    value={formData.custom_model_alias ?? ''}
                    onChange={(e) => setFormData({ ...formData, custom_model_alias: e.target.value })}
                    required
                  />
                </div>
```

- [ ] **Step 5: Verificar**

Run (a partir de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0, sem diagnóstico.

### Task 8: Admin — remover o campo do detalhe do bot

**Depends on:** [6] — a validação do backend deixou de exigir apelido; sem essa remoção a edição/conversão sem apelido não salvaria.

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx:310,316,429,434,437-439,752-777`

**Verify:** `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` (a partir de `web/admin`)

**Read reservation:** `web/admin/` — o `tsc` lê o projeto inteiro; rodar o Verify quando nenhuma outra task estiver escrevendo em `web/admin/`.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: `validateCustomBotConfig` sem exigir apelido (Task 6); `Partial<BotConfig>`, `UpdateBotInput`, `normalizeBaseUrl`, `canSaveModel`, `activeCustomModel`, `savedCustomBaseUrl` (existentes).
- Produces: o detalhe sem apelido e sem `t('customAlias')`; habilita as Tasks 13–16 a removerem as chaves/campos.

- [ ] **Step 1: Remover o estado derivado e o termo de validação**

Apagar a linha:

```ts
  const effectiveCustomAlias = (config.custom_model_alias ?? bot?.config?.custom_model_alias ?? '').trim()
```

E substituir:

```ts
  const canSaveModel = activeProvider === 'custom'
    ? Boolean(activeCustomModel.trim()) && Boolean(effectiveCustomAlias) && customUrlValid
```

por:

```ts
  const canSaveModel = activeProvider === 'custom'
    ? Boolean(activeCustomModel.trim()) && customUrlValid
```

- [ ] **Step 2: Remover do `handleSave`**

Substituir:

```ts
    const { custom_model_alias, custom_base_url, ...generalConfig } = config
```

por:

```ts
    const { custom_base_url, ...generalConfig } = config
```

E apagar, dentro do ramo `if (activeProvider === 'custom') {`:

```ts
      const alias = (custom_model_alias ?? '').trim()
```

e:

```ts
      if (alias && alias !== bot.config?.custom_model_alias) {
        botPayload.custom_model_alias = alias
      }
```

- [ ] **Step 3: Remover o bloco do card de modelo custom**

O grid de duas colunas existia só para parear apelido e URL. Substituir o bloco que abre o grid, o campo do apelido e o campo da URL por apenas o campo da URL em bloco de largura total (mesmo padrão do campo de token abaixo):

```tsx
                    <div className="grid grid-cols-2 gap-4">
                      <div className="space-y-2">
                        <Label>{t('customAlias')}</Label>
                        <Input
                          value={config.custom_model_alias ?? bot.config?.custom_model_alias ?? ''}
                          onChange={(e) => {
                            setConfig({ ...config, custom_model_alias: e.target.value })
                            setHasChanges(true)
                          }}
                        />
                      </div>
                      <div className="space-y-2">
                        <Label>{t('customBaseUrl')}</Label>
                        <Input
                          type="url"
                          placeholder="https://api.exemplo.com/v1"
                          value={config.custom_base_url ?? bot.config?.custom_base_url ?? ''}
                          onChange={(e) => {
                            invalidateCustomModels()
                            setSelectedModel('')
                            setConfig({ ...config, custom_base_url: e.target.value })
                            setHasChanges(true)
                          }}
                        />
                      </div>
                    </div>
```

por:

```tsx
                    <div className="space-y-2">
                      <Label>{t('customBaseUrl')}</Label>
                      <Input
                        type="url"
                        placeholder="https://api.exemplo.com/v1"
                        value={config.custom_base_url ?? bot.config?.custom_base_url ?? ''}
                        onChange={(e) => {
                          invalidateCustomModels()
                          setSelectedModel('')
                          setConfig({ ...config, custom_base_url: e.target.value })
                          setHasChanges(true)
                        }}
                      />
                    </div>
```

- [ ] **Step 4: Verificar**

Run (a partir de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0, sem diagnóstico.

### Task 9: Teste de handler (config) — sem apelido

**Depends on:** [6] — a validação do serviço deixou de exigir apelido; a conversão para `custom` sem apelido passa a retornar 200.

**Files:**
- Modify: `internal/api/handlers/bot_custom_config_test.go:94,279,285,298`

**Verify:** `go test ./internal/api/handlers/ -run 'TestBotHandler_(UpdateConfig_CustomPreservesTokenOnAbsentEmptyAndRedacted|Update_ProviderValidationAndConversionToCustom)' -v`

**Read reservation:** `internal/api/handlers/` — o `go test` compila o pacote; rodar o Verify quando nenhuma outra task estiver escrevendo nesse diretório.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: `validateCustomBotConfig` sem exigir apelido (Task 6); `handlers.UpdateBotConfigRequest`, `handlers.UpdateBotRequest`, `seedCustomBotForHandler` (existentes; o campo continua nos requests até a Task 17).
- Produces: os mesmos testes de handler sem o campo de apelido — a Task 17 remove os campos dos requests e executa estes testes; a Task 22 estende este arquivo com o contrato de cliente antigo.

- [ ] **Step 1: Remover as quatro ocorrências do apelido**

1. Em `seedCustomBotForHandler`, apagar a linha `	bot.Config.CustomModelAlias = "meu"`.
2. Em `TestBotHandler_Update_ProviderValidationAndConversionToCustom`, apagar a linha `	alias := "meu endpoint"`.
3. No mesmo teste, apagar a linha `		CustomModelAlias: &alias,` do literal `UpdateBotRequest{...}`.
4. No mesmo teste, apagar a linha `	assert.Equal(t, "meu endpoint", stored.Config.CustomModelAlias)`.

- [ ] **Step 2: Formatar e verificar**

Run: `gofmt -w internal/api/handlers/bot_custom_config_test.go; gofmt -l internal/api/handlers/bot_custom_config_test.go; go test ./internal/api/handlers/ -run 'TestBotHandler_(UpdateConfig_CustomPreservesTokenOnAbsentEmptyAndRedacted|Update_ProviderValidationAndConversionToCustom)' -v`
Expected: `gofmt -l` sem saída; testes PASS.

### Task 10: Teste de handler (descoberta/criação) — sem apelido

**Depends on:** [6] — a validação do serviço deixou de exigir apelido; a criação custom sem apelido passa a retornar 201.

**Files:**
- Modify: `internal/api/handlers/bot_custom_models_test.go:394`

**Verify:** `go test ./internal/api/handlers/ -run 'TestBotHandler_Create_CustomRedactsToken' -v`

**Read reservation:** `internal/api/handlers/` — o `go test` compila o pacote; rodar o Verify quando nenhuma outra task estiver escrevendo nesse diretório.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: `validateCustomBotConfig` sem exigir apelido (Task 6); `handlers.CreateBotRequest` (o campo continua existindo até a Task 17).
- Produces: `TestBotHandler_Create_CustomRedactsToken` sem apelido — a Task 17 remove o campo do request e executa este teste.

- [ ] **Step 1: Remover o campo do corpo de criação**

Em `TestBotHandler_Create_CustomRedactsToken`, apagar a linha:

```go
		CustomModelAlias: "meu endpoint",
```

- [ ] **Step 2: Formatar e verificar**

Run: `gofmt -w internal/api/handlers/bot_custom_models_test.go; gofmt -l internal/api/handlers/bot_custom_models_test.go; go test ./internal/api/handlers/ -run 'TestBotHandler_Create_CustomRedactsToken' -v`
Expected: `gofmt -l` sem saída; teste PASS.

### Task 11: Teste de serviço — fixtures sem apelido

**Depends on:** [6] — a validação do serviço deixou de exigir apelido; os testes podem criar/editar sem ele. (A Task 3 já retirou o caso `missing alias` deste arquivo.)

**Files:**
- Modify: `internal/application/service/bot_test.go` (linhas ~904, 912, 920, 928, 936, 956, 965, 1012, 1073, 1179, 1183, 1204, 1276, 1293, 1324, 1343; a numeração desloca após a Task 3 — localizar por conteúdo)

**Verify:** `go test ./internal/application/service/ -run 'TestBotService_(Create_CustomValidationAndNormalization|Update_ReplacingUnavailableCredentialClearsFlag|Update_CustomTokenBinding|Update_ProviderSwitchToCustomValidated|UpdateConfig_CustomValidationAndModel|RejectsBlankCustomAPIKey)' -v`

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: `service.CreateBotInput`, `service.UpdateBotInput`, `service.BotServiceImpl` (existentes; os campos de apelido continuam existindo até a Task 18); validação sem exigir apelido (Task 6).
- Produces: os mesmos testes de serviço, agora válidos sem apelido — é a suíte que a Task 18 executa para provar que a remoção da declaração não quebrou nada.

- [ ] **Step 1: Trocar cada linha de fixture/asserção que carrega o apelido**

Cada item abaixo é "substituir TODA ocorrência desta linha exata por esta":

1. `				CustomModelAlias: "meu endpoint", CustomBaseURL: "ftp://invalid",` → `				CustomBaseURL: "ftp://invalid",`
2. `				CustomModelAlias: "meu endpoint", CustomBaseURL: "https://api.exemplo.com/v1?x=1",` → `				CustomBaseURL: "https://api.exemplo.com/v1?x=1",`
3. `				CustomModelAlias: "meu endpoint", CustomBaseURL: "https://api.exemplo.com/v1#frag",` → `				CustomBaseURL: "https://api.exemplo.com/v1#frag",`
4. `				CustomModelAlias: "meu endpoint", CustomBaseURL: "https://user:pass@api.exemplo.com/v1",` → `				CustomBaseURL: "https://user:pass@api.exemplo.com/v1",`
5. `				CustomModelAlias: "meu endpoint", CustomBaseURL: "https://api.exemplo.com/v1",` → `				CustomBaseURL: "https://api.exemplo.com/v1",` (2 ocorrências)
6. `		CustomModelAlias: "meu endpoint", CustomBaseURL: "https://api.exemplo.com/v1/",` → `		CustomBaseURL: "https://api.exemplo.com/v1/",`
7. `	if bot.Config.CustomModelAlias != "meu endpoint" || bot.Config.CustomAPIKey != "sk-1" {` → `	if bot.Config.CustomAPIKey != "sk-1" {`

- [ ] **Step 2: Apagar as linhas de atribuição do apelido**

Remover TODAS as ocorrências destas linhas (6 ocorrências da primeira):

- `	bot.Config.CustomModelAlias = "meu"`
- `	alias := "meu endpoint"`
- `		CustomModelAlias: &alias,`

- [ ] **Step 3: Formatar e verificar**

Run: `gofmt -w internal/application/service/bot_test.go; gofmt -l internal/application/service/bot_test.go; go test ./internal/application/service/ -run 'TestBotService_(Create_CustomValidationAndNormalization|Update_ReplacingUnavailableCredentialClearsFlag|Update_CustomTokenBinding|Update_ProviderSwitchToCustomValidated|UpdateConfig_CustomValidationAndModel|RejectsBlankCustomAPIKey)' -v`
Expected: `gofmt -l` sem saída; testes PASS (o campo ainda existe; os testes só deixaram de usá-lo).

### Task 12: Teste de integração de secrets — sem apelido e marcador `SystemPrompt`

**Depends on:** [6] — a validação do serviço deixou de exigir apelido; `TestBotService_UpdateConfig_PreservesTokenOnEmptyAndRedacted` passa a rodar sem apelido no helper.

**Files:**
- Modify: `internal/infrastructure/database/bot_secrets_integration_test.go:34,252-259,339-347`

**Verify:** `gofmt -l internal/infrastructure/database/bot_secrets_integration_test.go` (sem saída); `go vet -tags=integration ./internal/infrastructure/database/` (sem saída); `Test-DisposableBotIntegration -TestFilter '^(TestBotRepository_UpdatePreservesRotatedTokenAtomically|TestBotService_UpdateConfig_PreservesTokenOnEmptyAndRedacted)$'` → PASS nos dois testes (procedimento Docker completo definido no Setup; container efêmero, porta loopback isolada).

**Read reservation:** `internal/infrastructure/database/` e `internal/application/service/bot.go` — o `go vet -tags=integration` e o `go test` do helper Docker também compilam o pacote de serviço, cujo `bot.go` a Task 18 pode estar editando. Só rodar os comandos Go do Step 4 (inclusive via `Test-DisposableBotIntegration`) depois que o controller obtiver ambas as reservas; mantê-las até o fim dos checks.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: `validateCustomBotConfig` sem exigir apelido (Task 6); `BotRepository.Create/Update/FindByID`, `newBotSecretsIntegrationEncryptor`, `newCustomBotForIntegration`, `seedTenant`, `testDBConfig`, `Test-DisposableBotIntegration` do Setup (existentes).
- Produces: o arquivo de integração sem nenhuma referência ao apelido e com o marcador de alteração dos dois testes usando `SystemPrompt`, ambos provados contra PostgreSQL descartável — é o arquivo que a Task 21 estende com o teste do JSONB legado.

- [ ] **Step 1: Remover a atribuição do helper**

Em `newCustomBotForIntegration`, apagar a linha:

```go
	bot.Config.CustomModelAlias = "meu endpoint"
```

- [ ] **Step 2: Trocar o marcador de alteração no teste de preservação atômica**

Em `TestBotRepository_UpdatePreservesRotatedTokenAtomically`, substituir o bloco:

```go
	// Redacted edit also preserves.
	got.Config.CustomAPIKey = entity.RedactedSecret
	got.Config.CustomModelAlias = "outro"
	require.NoError(t, repo.Update(ctx, got))
	got2, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "outro", got2.Config.CustomModelAlias)
	assert.Equal(t, "sk-rotated", got2.Config.CustomAPIKey)
```

por:

```go
	// Redacted edit also preserves; a non-secret field change persists with it.
	got.Config.CustomAPIKey = entity.RedactedSecret
	got.Config.SystemPrompt = "prompt apos token redigido"
	require.NoError(t, repo.Update(ctx, got))
	got2, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "prompt apos token redigido", got2.Config.SystemPrompt)
	assert.Equal(t, "sk-rotated", got2.Config.CustomAPIKey)
```

- [ ] **Step 3: Trocar o marcador de alteração no teste de UpdateConfig**

Em `TestBotService_UpdateConfig_PreservesTokenOnEmptyAndRedacted`, substituir o bloco:

```go
	// Redacted token also preserves; a non-secret field change persists with it.
	cfg = loaded.Config
	cfg.CustomAPIKey = entity.RedactedSecret
	cfg.CustomModelAlias = "alias-redigido"
	require.NoError(t, svc.UpdateConfigForTenant(ctx, tenantID, bot.ID, cfg, nil))
	loaded, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-config-stored", loaded.Config.CustomAPIKey)
	assert.Equal(t, "alias-redigido", loaded.Config.CustomModelAlias)
```

por:

```go
	// Redacted token also preserves; a non-secret field change persists with it.
	cfg = loaded.Config
	cfg.CustomAPIKey = entity.RedactedSecret
	cfg.SystemPrompt = "prompt apos token redigido"
	require.NoError(t, svc.UpdateConfigForTenant(ctx, tenantID, bot.ID, cfg, nil))
	loaded, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-config-stored", loaded.Config.CustomAPIKey)
	assert.Equal(t, "prompt apos token redigido", loaded.Config.SystemPrompt)
```

- [ ] **Step 4: Formatar e verificar contra PostgreSQL descartável**

Run: `gofmt -w internal/infrastructure/database/bot_secrets_integration_test.go; gofmt -l internal/infrastructure/database/bot_secrets_integration_test.go; go vet -tags=integration ./internal/infrastructure/database/`
Expected: `gofmt -l` sem saída; `go vet` sem saída.

Run (na sessão PowerShell do Setup, a partir da raiz): `Test-DisposableBotIntegration -TestFilter '^(TestBotRepository_UpdatePreservesRotatedTokenAtomically|TestBotService_UpdateConfig_PreservesTokenOnEmptyAndRedacted)$'`
Expected: PASS nos dois testes. O procedimento cria container efêmero, liga a porta só em loopback, salva/restaura as variáveis `LINKTOR_DATABASE_*` e remove o container no `finally`. Só `go vet` não basta; sem Docker a task não é verificada nem aprovada.

---

## Phase 4: i18n, tipos TypeScript e handlers sem campos/merge

> **Execution:** non-blocking — level 4 of the dependency graph. Cada task aqui começa assim que seu `Depends on:` estiver aprovado e commitado e seu arquivo estiver livre; não espera a fase anterior terminar nem as colegas de fase. 5 tasks, um subagente cada, despachadas conforme ficam disponíveis.

### Task 13: i18n — remover `customAlias` de `en.json`

**Depends on:** [7, 8] — as duas páginas deixaram de chamar `t('customAlias')`; remover a chave antes quebraria a tradução em runtime.

**Files:**
- Modify: `web/admin/src/i18n/locales/en.json:1244,1285`

**Verify:** `node -e "const j=JSON.parse(require('fs').readFileSync('src/i18n/locales/en.json','utf8'));if('customAlias' in j.bots||'customAlias' in j.bots.detail){process.exit(1)}"` (a partir de `web/admin`)

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: páginas de criação (Task 7) e de detalhe (Task 8) sem `t('customAlias')`.
- Produces: catálogo `en` sem as chaves `bots.customAlias` e `bots.detail.customAlias`.

- [ ] **Step 1: Apagar as duas chaves**

Apagar a linha `    "customAlias": "Alias",` (bloco `bots`, indentação de 4 espaços) e a linha `      "customAlias": "Alias",` (bloco `bots.detail`, indentação de 6 espaços).

- [ ] **Step 2: Verificar**

Run (a partir de `web/admin`): `node -e "const j=JSON.parse(require('fs').readFileSync('src/i18n/locales/en.json','utf8'));if('customAlias' in j.bots||'customAlias' in j.bots.detail){process.exit(1)}"`
Expected: exit 0 (o JSON continua válido e sem as chaves).

### Task 14: i18n — remover `customAlias` de `pt-BR.json`

**Depends on:** [7, 8] — as duas páginas deixaram de chamar `t('customAlias')`.

**Files:**
- Modify: `web/admin/src/i18n/locales/pt-BR.json:1249,1290`

**Verify:** `node -e "const j=JSON.parse(require('fs').readFileSync('src/i18n/locales/pt-BR.json','utf8'));if('customAlias' in j.bots||'customAlias' in j.bots.detail){process.exit(1)}"` (a partir de `web/admin`)

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: páginas de criação (Task 7) e de detalhe (Task 8) sem `t('customAlias')`.
- Produces: catálogo `pt-BR` sem as chaves `bots.customAlias` e `bots.detail.customAlias`.

- [ ] **Step 1: Apagar as duas chaves**

Apagar a linha `    "customAlias": "Apelido",` (bloco `bots`, 4 espaços) e a linha `      "customAlias": "Apelido",` (bloco `bots.detail`, 6 espaços).

- [ ] **Step 2: Verificar**

Run (a partir de `web/admin`): `node -e "const j=JSON.parse(require('fs').readFileSync('src/i18n/locales/pt-BR.json','utf8'));if('customAlias' in j.bots||'customAlias' in j.bots.detail){process.exit(1)}"`
Expected: exit 0.

### Task 15: i18n — remover `customAlias` de `es.json`

**Depends on:** [7, 8] — as duas páginas deixaram de chamar `t('customAlias')`.

**Files:**
- Modify: `web/admin/src/i18n/locales/es.json:1244,1285`

**Verify:** `node -e "const j=JSON.parse(require('fs').readFileSync('src/i18n/locales/es.json','utf8'));if('customAlias' in j.bots||'customAlias' in j.bots.detail){process.exit(1)}"` (a partir de `web/admin`)

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: páginas de criação (Task 7) e de detalhe (Task 8) sem `t('customAlias')`.
- Produces: catálogo `es` sem as chaves `bots.customAlias` e `bots.detail.customAlias`.

- [ ] **Step 1: Apagar as duas chaves**

Apagar a linha `    "customAlias": "Alias",` (bloco `bots`, 4 espaços) e a linha `      "customAlias": "Alias",` (bloco `bots.detail`, 6 espaços).

- [ ] **Step 2: Verificar**

Run (a partir de `web/admin`): `node -e "const j=JSON.parse(require('fs').readFileSync('src/i18n/locales/es.json','utf8'));if('customAlias' in j.bots||'customAlias' in j.bots.detail){process.exit(1)}"`
Expected: exit 0.

### Task 16: Admin — apagar a chave dos tipos TypeScript

**Depends on:** [7, 8] — as Tasks 7 e 8 removeram as únicas referências do campo nas páginas; apagar a chave antes quebra o type-check do projeto.

**Files:**
- Modify: `web/admin/src/types/index.ts:683,724,735,752`

**Verify:** `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` (a partir de `web/admin`)

**Read reservation:** `web/admin/` — o `tsc` lê o projeto inteiro (inclusive catálogos JSON); rodar o Verify quando nenhuma outra task estiver escrevendo em `web/admin/`.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: páginas sem referência ao campo (Tasks 7 e 8).
- Produces: `BotConfig`, `CreateBotInput`, `UpdateBotInput` e `UpdateBotConfigInput` sem `custom_model_alias`.

- [ ] **Step 1: Apagar as quatro chaves**

Remover as 4 linhas `  custom_model_alias?: string` (uma em `BotConfig`, uma em `CreateBotInput`, uma em `UpdateBotInput` e uma em `UpdateBotConfigInput`).

- [ ] **Step 2: Verificar**

Run (a partir de `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0, sem diagnóstico.

### Task 17: Handlers — apagar os campos dos requests, os repasses e o merge

**Depends on:** [9, 10] — as Tasks 9 e 10 limparam os testes deste pacote que ainda constroem `UpdateBotRequest`/`CreateBotRequest` com o campo; o `go test` desta task os compila. A remoção da validação (Task 6) chega por transitividade e os testes sem apelido passam.

**Files:**
- Modify: `internal/api/handlers/bot.go:55,72,93,191,278,561-563`

**Verify:** `go test ./internal/api/handlers/ -run 'TestBotHandler_(Create_CustomRedactsToken|UpdateConfig_CustomPreservesTokenOnAbsentEmptyAndRedacted|Update_ProviderValidationAndConversionToCustom)' -v`

**Read reservation:** `internal/api/handlers/` — o `go test` compila o pacote; rodar o Verify quando nenhuma outra task estiver escrevendo nesse diretório.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: testes do pacote já sem o campo nos requests (Tasks 9 e 10); `entity.BotConfig` ainda com o campo (a Task 19 o remove depois) e `service.CreateBotInput`/`service.UpdateBotInput` ainda com o campo (a Task 18 os remove depois).
- Produces: `CreateBotRequest`, `UpdateBotRequest` e `UpdateBotConfigRequest` sem `custom_model_alias`, e `Create`/`Update`/`UpdateConfig` sem repasses/merge do apelido; um cliente antigo que envie a chave cai no tratamento de campo JSON desconhecido (lock-in na Task 22); habilita as Tasks 18 e 19.

- [ ] **Step 1: Apagar os campos dos três requests**

Remover a linha do `CreateBotRequest`:

```go
	CustomModelAlias string `json:"custom_model_alias"`
```

Remover a linha do `UpdateBotRequest`:

```go
	CustomModelAlias *string `json:"custom_model_alias"`
```

Remover a linha do `UpdateBotConfigRequest`:

```go
	CustomModelAlias    *string                 `json:"custom_model_alias"`
```

- [ ] **Step 2: Apagar os repasses e o merge**

Em `Create`, remover:

```go
		CustomModelAlias: req.CustomModelAlias,
```

Em `Update`, remover:

```go
		CustomModelAlias: req.CustomModelAlias,
```

Em `UpdateConfig`, remover o bloco:

```go
	if req.CustomModelAlias != nil {
		config.CustomModelAlias = *req.CustomModelAlias
	}
```

- [ ] **Step 3: Formatar e verificar**

Run: `gofmt -w internal/api/handlers/bot.go; gofmt -l internal/api/handlers/bot.go; go test ./internal/api/handlers/ -run 'TestBotHandler_(Create_CustomRedactsToken|UpdateConfig_CustomPreservesTokenOnAbsentEmptyAndRedacted|Update_ProviderValidationAndConversionToCustom)' -v`
Expected: `gofmt -l` sem saída (o `gofmt` realinha o bloco de campos do `UpdateBotConfigRequest`); testes PASS.

---

## Phase 5: Serviço sem inputs/atribuições do apelido

> **Execution:** non-blocking — level 5 of the dependency graph. Cada task aqui começa assim que seu `Depends on:` estiver aprovado e commitado e seu arquivo estiver livre; não espera a fase anterior terminar nem as colegas de fase. 1 task, um subagente, despachada assim que ficar disponível.

### Task 18: Serviço — apagar campos dos inputs e atribuições

**Depends on:** [11, 17] — a Task 17 tirou dos handlers os repasses que referenciavam os campos dos inputs do serviço; a Task 11 limpou os literais de `bot_test.go` que os preenchiam; a validação já saiu na Task 6.

**Files:**
- Modify: `internal/application/service/bot.go:26,41,112,184-186`

**Verify:** `go test ./internal/application/service/ -run 'TestBotService_(Create_CustomValidationAndNormalization|Update_ReplacingUnavailableCredentialClearsFlag|Update_CustomTokenBinding|Update_ProviderSwitchToCustomValidated|UpdateConfig_CustomValidationAndModel|RejectsBlankCustomAPIKey)' -v`

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: `service.CreateBotInput`/`service.UpdateBotInput` nos handlers sem referência ao campo (Task 17); testes do pacote sem uso do apelido (Task 11); validação já sem o bloco do apelido (Task 6).
- Produces: `CreateBotInput` e `UpdateBotInput` sem o campo de apelido; `Create`/`Update` sem atribuição a `entity.BotConfig.CustomModelAlias` — habilita a Task 19 a remover o campo da entidade.

- [ ] **Step 1: Apagar os campos dos inputs**

Remover a linha do `CreateBotInput`:

```go
	CustomModelAlias string // user-given alias
```

E a linha do `UpdateBotInput`:

```go
	CustomModelAlias *string
```

- [ ] **Step 2: Apagar as atribuições**

Em `Create`, remover:

```go
	bot.Config.CustomModelAlias = input.CustomModelAlias
```

Em `Update`, remover o bloco:

```go
	if input.CustomModelAlias != nil {
		bot.Config.CustomModelAlias = *input.CustomModelAlias
	}
```

- [ ] **Step 3: Formatar e verificar**

Run: `gofmt -w internal/application/service/bot.go; gofmt -l internal/application/service/bot.go; go test ./internal/application/service/ -run 'TestBotService_(Create_CustomValidationAndNormalization|Update_ReplacingUnavailableCredentialClearsFlag|Update_CustomTokenBinding|Update_ProviderSwitchToCustomValidated|UpdateConfig_CustomValidationAndModel|RejectsBlankCustomAPIKey)' -v`
Expected: `gofmt -l` sem saída; testes PASS.

---

## Phase 6: Entidade sem o campo CustomModelAlias

> **Execution:** non-blocking — level 6 of the dependency graph. Cada task aqui começa assim que seu `Depends on:` estiver aprovado e commitado e seu arquivo estiver livre; não espera a fase anterior terminar nem as colegas de fase. 1 task, um subagente, despachada assim que ficar disponível.

### Task 19: Entidade — apagar o campo `CustomModelAlias`

**Depends on:** [4, 5, 9, 11, 12, 18] — todos os usos do campo foram removidos: testes da entidade (Task 4), teste unitário de secrets (Task 5), teste de handler config (Task 9), teste de serviço (Task 11), teste de integração (Task 12) e serviço (Task 18, que depende da Task 17 e da Task 6).

**Files:**
- Modify: `internal/domain/entity/bot.go:101`

**Verify:** `go test ./internal/domain/entity/ -run 'TestBot_MarshalJSON' -v`

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: árvore sem nenhuma referência a `BotConfig.CustomModelAlias` (Tasks 4, 5, 9, 11, 12 e 18; cadeia inclui 6 e 17).
- Produces: `entity.BotConfig` sem `CustomModelAlias`; o JSONB legado com a chave passa a ser ignorado pelo decoder e ausente do `json.Marshal` — pré-requisito das Tasks 20, 21 e 22.

- [ ] **Step 1: Apagar o campo**

Remover a linha (e só ela; o comentário do bloco acima descreve `CustomAPIKey`, não o apelido):

```go
	CustomModelAlias string `json:"custom_model_alias,omitempty"`
```

- [ ] **Step 2: Formatar e verificar**

Run: `gofmt -w internal/domain/entity/bot.go; gofmt -l internal/domain/entity/bot.go; go test ./internal/domain/entity/ -run 'TestBot_MarshalJSON' -v`
Expected: `gofmt -l` sem saída (o `gofmt -w` realinha os campos restantes do bloco `Custom provider`); testes PASS.

---

## Phase 7: Contratos finais — JSON legado, JSONB legado e cliente antigo

> **Execution:** non-blocking — level 7 of the dependency graph. Cada task aqui começa assim que seu `Depends on:` estiver aprovado e commitado e seu arquivo estiver livre; não espera a fase anterior terminar nem as colegas de fase. 3 tasks, um subagente cada, despachadas conforme ficam disponíveis.

### Task 20: Teste da entidade — JSON legado com apelido ignorado e ausente na resposta

**Depends on:** [19] — o campo precisa ter sido removido para que a leitura ignore o apelido e a resposta não o contenha.

**Files:**
- Modify: `internal/domain/entity/bot_test.go` (acrescentar ao final do arquivo)

**Verify:** `go test ./internal/domain/entity/ -run 'TestBot_(MarshalJSON|UnmarshalJSON)' -v`

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: `entity.Bot`/`entity.BotConfig` sem `CustomModelAlias` (Task 19); teste da Task 4 já limpo.
- Produces: `TestBot_UnmarshalJSON_LegacyAliasKeyIgnoredAndAbsentFromResponse` — lock-in do contrato da entidade com JSON legado contendo apelido não vazio (leitura ignora a chave; resposta não a contém).

- [ ] **Step 1: Escrever o teste**

Acrescentar ao final de `internal/domain/entity/bot_test.go`:

```go
func TestBot_UnmarshalJSON_LegacyAliasKeyIgnoredAndAbsentFromResponse(t *testing.T) {
	legacy := `{"tenant_id":"tenant1","name":"Bot","type":"ai","provider":"custom","model":"modelo-1",` +
		`"config":{"system_prompt":"oi","custom_model_alias":"meu endpoint","custom_base_url":"https://api.exemplo.com/v1","custom_api_key":"sk-super-secret"}}`
	var bot Bot
	require.NoError(t, json.Unmarshal([]byte(legacy), &bot))

	// Reading legacy JSON ignores the unknown alias key and keeps the rest.
	assert.Equal(t, "oi", bot.Config.SystemPrompt)
	assert.Equal(t, "https://api.exemplo.com/v1", bot.Config.CustomBaseURL)
	assert.Equal(t, "sk-super-secret", bot.Config.CustomAPIKey)

	raw, err := json.Marshal(bot)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "custom_base_url")
	assert.NotContains(t, string(raw), "custom_model_alias")
	assert.NotContains(t, string(raw), "meu endpoint")
	assert.NotContains(t, string(raw), "sk-super-secret")
}
```

- [ ] **Step 2: Formatar e verificar**

Run: `gofmt -w internal/domain/entity/bot_test.go; gofmt -l internal/domain/entity/bot_test.go; go test ./internal/domain/entity/ -run 'TestBot_(MarshalJSON|UnmarshalJSON)' -v`
Expected: `gofmt -l` sem saída; testes PASS.

### Task 21: Teste de integração — JSONB legado ignorado e descartado na regravação

**Depends on:** [12, 19] — a Task 12 é a edição anterior deste mesmo arquivo (precisa vir antes para não sobrescrever); a Task 19 removeu o campo sem o qual a regravação não descartaria a chave.

**Files:**
- Modify: `internal/infrastructure/database/bot_secrets_integration_test.go` (acrescentar ao final do arquivo)

**Verify:** `gofmt -l internal/infrastructure/database/bot_secrets_integration_test.go` (sem saída); `go vet -tags=integration ./internal/infrastructure/database/` (sem saída); `Test-DisposableBotIntegration -TestFilter '^TestBotRepository_LegacyAliasKeyIgnoredAndDroppedOnRewrite$'` → PASS (procedimento Docker completo definido no Setup; container efêmero, porta loopback isolada).

**Read reservation:** `internal/infrastructure/database/` — o `go vet -tags=integration` e o `go test` compilam o pacote; rodar o Verify quando nenhuma outra task estiver escrevendo nesse diretório.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: `newCustomBotForIntegration` sem apelido (Task 12), `entity.BotConfig` sem `CustomModelAlias` (Task 19), `newBotSecretsIntegrationEncryptor`, `seedTenant`, `testDBConfig`, `BotRepository.Create/Update/FindByID`, `Test-DisposableBotIntegration` do Setup.
- Produces: `TestBotRepository_LegacyAliasKeyIgnoredAndDroppedOnRewrite` — semeia a chave `custom_model_alias` no JSONB, confirma que ela está presente antes da regravação, lê o bot ignorando-a, regrava e confirma que ela sumiu.

- [ ] **Step 1: Escrever o teste**

Acrescentar ao final de `internal/infrastructure/database/bot_secrets_integration_test.go`:

```go
func TestBotRepository_LegacyAliasKeyIgnoredAndDroppedOnRewrite(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newCustomBotForIntegration(tenantID, "sk-legacy")
	require.NoError(t, repo.Create(ctx, bot))

	// Linha legada: o build anterior à remoção gravou a chave no JSONB.
	_, err = db.Pool.Exec(ctx,
		`UPDATE bots SET config = jsonb_set(config, '{custom_model_alias}', to_jsonb('meu endpoint'::text), true) WHERE id = $1`,
		bot.ID)
	require.NoError(t, err)

	// Confirma que a chave está presente no JSONB antes de testar a remoção.
	var hasSeededAlias bool
	var seededAlias string
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config ? 'custom_model_alias', COALESCE(config->>'custom_model_alias', '') FROM bots WHERE id = $1`,
		bot.ID).Scan(&hasSeededAlias, &seededAlias))
	require.True(t, hasSeededAlias, "legacy key must exist in JSONB before rewrite")
	require.Equal(t, "meu endpoint", seededAlias)

	// O decoder ignora a chave desconhecida; o bot carrega com o token.
	loaded, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-legacy", loaded.Config.CustomAPIKey)
	assert.Equal(t, "https://api.exemplo.com/v1", loaded.Config.CustomBaseURL)

	// Update bem-sucedido reserializa o config: a chave deixa de existir.
	loaded.Config.SystemPrompt = "renomeado"
	require.NoError(t, repo.Update(ctx, loaded))
	reloaded, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "renomeado", reloaded.Config.SystemPrompt)
	var hasAlias bool
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config ? 'custom_model_alias' FROM bots WHERE id = $1`, bot.ID).Scan(&hasAlias))
	assert.False(t, hasAlias)
}
```

- [ ] **Step 2: Formatar e verificação estática**

Run: `gofmt -w internal/infrastructure/database/bot_secrets_integration_test.go; gofmt -l internal/infrastructure/database/bot_secrets_integration_test.go; go vet -tags=integration ./internal/infrastructure/database/`
Expected: `gofmt -l` sem saída; `go vet` sem saída.

- [ ] **Step 3: Executar contra PostgreSQL descartável**

Run (na sessão PowerShell do Setup, a partir da raiz): `Test-DisposableBotIntegration -TestFilter '^TestBotRepository_LegacyAliasKeyIgnoredAndDroppedOnRewrite$'`
Expected: PASS. O procedimento cria container efêmero, liga a porta só em loopback, salva/restaura as variáveis `LINKTOR_DATABASE_*` e remove o container no `finally`; nunca usa banco pré-existente. Sem Docker a task não é verificada nem aprovada.

### Task 22: Teste de handler — chave antiga tratada como campo desconhecido

**Depends on:** [17, 19] — a Task 17 removeu o campo dos requests (a chave antiga vira desconhecida no binding JSON) e a Task 19 removeu o campo da entidade (a resposta não pode contê-la).

**Files:**
- Modify: `internal/api/handlers/bot_custom_config_test.go` (acrescentar ao final do arquivo)

**Verify:** `go test ./internal/api/handlers/ -run 'TestBotHandler_Update_LegacyAliasKeyTreatedAsUnknownField' -v`

**Read reservation:** `internal/api/handlers/` — o `go test` compila o pacote; rodar o Verify quando nenhuma outra task estiver escrevendo nesse diretório.

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: `UpdateBotRequest` sem `CustomModelAlias` (Task 17); `entity.BotConfig` sem `CustomModelAlias` (Task 19); `setupPreservingBotHandler`, `seedCustomBotForHandler`, `newTestContext` (existentes).
- Produces: `TestBotHandler_Update_LegacyAliasKeyTreatedAsUnknownField` — tanto `custom_model_alias` quanto um campo desconhecido qualquer aceitam os mesmos valores JSON (string legada e objeto), retornam HTTP 200, persistem o mesmo prompt e não aparecem na resposta. O objeto reprova se `UpdateBotRequest` ainda reconhecer o apelido como `*string`, mesmo sem repassá-lo ao serviço.

- [ ] **Step 1: Escrever o teste**

Acrescentar ao final de `internal/api/handlers/bot_custom_config_test.go`:

```go
func TestBotHandler_Update_LegacyAliasKeyTreatedAsUnknownField(t *testing.T) {
	const prompt = "novo prompt"
	cases := []struct {
		name         string
		value        any
		absentMarker string
	}{
		{name: "string", value: "meu endpoint", absentMarker: "meu endpoint"},
		{name: "object", value: map[string]int{"x": 1}, absentMarker: `"x"`},
	}
	keys := []string{"custom_model_alias", "campo_desconhecido"}
	for _, tc := range cases {
		for _, key := range keys {
			t.Run(tc.name+"/"+key, func(t *testing.T) {
				handler, repo := setupPreservingBotHandler(t)
				seedCustomBotForHandler(repo)
				body := map[string]any{"system_prompt": prompt, key: tc.value}
				w, c := newTestContext(http.MethodPut, "/bots/bot-1", body)
				c.Set("tenant_id", "tenant-1")
				c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
				handler.Update(c)

				require.Equal(t, http.StatusOK, w.Code)
				assert.Equal(t, prompt, repo.Bots["bot-1"].Config.SystemPrompt)
				for _, absentKey := range keys {
					assert.NotContains(t, w.Body.String(), absentKey)
				}
				assert.NotContains(t, w.Body.String(), tc.absentMarker)
			})
		}
	}
}
```

- [ ] **Step 2: Formatar e verificar**

Run: `gofmt -w internal/api/handlers/bot_custom_config_test.go; gofmt -l internal/api/handlers/bot_custom_config_test.go; go test ./internal/api/handlers/ -run 'TestBotHandler_Update_LegacyAliasKeyTreatedAsUnknownField' -v`
Expected: `gofmt -l` sem saída; teste PASS.

---

## Verificação global (controller — somente após todas as tasks aprovadas)

1. Backend — vet, build e testes dos pacotes afetados:
   - `go vet ./...` → PASS (sem saída).
   - `go build ./...` → PASS (sem saída; não gera binário no repo).
   - `go test ./internal/domain/entity/ ./internal/application/service/ ./internal/api/handlers/ ./internal/infrastructure/database/ ./internal/application/usecase/ ./cmd/server/` → PASS em todos.
2. Integração contra PostgreSQL descartável (procedimento Docker completo do Setup):
   - `Test-DisposableBotIntegration -TestFilter '^(TestBotRepository_(CustomAPIKey.*|UpdatePreservesRotatedTokenAtomically|FindByTenantSurvivesUndecryptableToken|LegacyAliasKeyIgnoredAndDroppedOnRewrite)|TestBotService_(UpdateConfig_PreservesTokenOnEmptyAndRedacted|AddEscalationRule_DoesNotWriteStaleCredential))$'` → PASS em todos, incluindo os dois testes alterados (Task 12) e o novo (Task 21).
3. Frontend — type-check global sem cache incremental (a partir de `web/admin`):
   - `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` → exit 0.
4. Sem resquícios (a partir da raiz do worktree):
   - `git grep -n -iE "custom.?model.?alias|customalias|custom-alias|customModelAlias"` → as únicas ocorrências permitidas são `docs/superpowers/2026-12-15-175908-remove-bot-model-alias/` (spec e plano da remoção) e os testes explícitos de ausência/compatibilidade: `internal/domain/entity/bot_test.go`, `internal/api/handlers/bot_custom_config_test.go` e `internal/infrastructure/database/bot_secrets_integration_test.go`. Nenhuma outra ocorrência.
5. Diff acumulado contra a base do PR: nenhum campo, validação, payload, estado, chave i18n ou fixture obsoleta do apelido.
6. Verificação manual no admin (backend com `LINKTOR_AI_ALLOW_LOCAL_ENDPOINTS=true` e `npm run dev` em `web/admin`):
   - Criar bot com provider **Custom**: não existe campo de apelido; preencher URL e token, clicar **Ver modelos**, escolher o modelo e salvar.
    - Editar um bot já **Custom**, com token salvo e URL inalterada: confirmar que não existe campo de apelido. Usar um endpoint cujo `GET /models` devolva 401 sem o token correto. Deixar o campo de token em branco e não marcar `tokenless`; clicar **Ver modelos** e confirmar que a descoberta funciona com o token salvo. Escolher outro modelo e salvar com o token ainda em branco. Confirmar que a resposta do bot traz o novo modelo e `config.custom_api_key: "__redacted__"`, sem expor o token; reabrir a edição e repetir **Ver modelos** sem preencher o token para comprovar que a credencial foi preservada.
    - Converter outro bot, de **OpenAI** para **Custom**: confirmar que não existe campo de apelido; informar URL e token válidos, clicar **Ver modelos**, escolher um modelo e salvar. Reabrir e conferir provider **Custom**, URL e modelo escolhidos, token redigido na resposta e descoberta funcionando com o token salvo.
   - Bots `openai`/`anthropic`/`ollama` seguem com o comportamento anterior.
