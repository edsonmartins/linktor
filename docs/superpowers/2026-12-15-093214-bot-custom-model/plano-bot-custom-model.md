# Bot Custom Model Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Permitir configurar por bot um modelo em endpoint OpenAI-compatible próprio (apelido, URL, token opcional, descoberta de modelos via **Ver modelos**), com token criptografado em repouso e redigido nas respostas da API.

**Architecture:** `Bot.Provider = "custom"` + três campos novos em `entity.BotConfig` (persistidos no JSONB `bots.config` existente, sem migration). O `BotRepository` ganha encryptor opcional (mesmo padrão de `ChannelRepository`), criptografa plaintext recebido sem confiar no prefixo e preserva o token atomicamente no SQL quando o update vem vazio/redigido/ausente. O token fica vinculado ao destino: trocar a URL exige novo token ou `tokenless: true`, e a descoberta só usa o token salvo quando a URL pedida é o mesmo destino normalizado do bot. `AIProviderFactory.GetForBot` instancia o adapter OpenAI com `BaseURL`/token do bot via hook `SetCustomProviderBuilder` injetado em `cmd/server/main.go` (import cycle). Descoberta e inferência compartilham a política de saída `internal/egress` (validação de URL, bloqueio de IP na conexão, validação de redirecionamentos, limite de leitura e liberação de endpoints locais apenas por configuração da implantação). O endpoint `POST /api/v1/ai/custom-models` (handler em `handlers/bot.go`) exige escopo de bot quando usa `bot_id`, valida/normaliza a URL, filtra IDs que reflitam o token e usa erros públicos sanitizados. A UI admin ganha a opção "Custom" nos formulários de bot (inclusive conversão no detalhe), campos de endpoint, checkbox "sem autenticação", botão **Ver modelos** com descarte de respostas obsoletas e limpeza de token após salvar.

**Tech Stack:** Go 1.26 + Gin + pgx (backend); Next.js 16 + React 19 + TypeScript + next-intl + TanStack Query + shadcn/ui (frontend admin); `pkg/crypto` (AES-256-GCM, prefixo `enc:v1:`); `pkg/errors` (AppError → HTTP status).

## Global Constraints

- Protocolo **OpenAI-compatible**: `GET {base_url}/models` e `POST {base_url}/chat/completions`, com `Authorization: Bearer <token>` somente quando houver token.
- Campos JSON novos em `bots.config` (JSONB existente, **sem nova tabela nem migration**): `custom_model_alias`, `custom_base_url`, `custom_api_key` (todos string).
- `custom_base_url` é validada e normalizada via `egress.NormalizeBaseURL` (`http`/`https`, host obrigatório, sem userinfo, sem query, sem fragmento, sem segmento `..`, sem barra final). Caminhos são montados via `egress.BuildEndpoint`, nunca concatenação de texto.
- Token **opcional** (endpoints locais podem não exigir autenticação).
- `custom_api_key` **criptografado em repouso** via encryptor existente quando configurado; plaintext recebido é sempre cifrado com `EncryptPlaintext` (mesmo que comece com `enc:v1:`); **redigido** para `__redacted__` (`entity.RedactedSecret`) no `MarshalJSON` de `entity.Bot` quando preenchido; nunca exposto em erros da API.
- Em update, `custom_api_key` **vazio, ausente ou `__redacted__` preserva o token salvo** somente se a URL da linha ainda for a do snapshot; a comparação e a preservação são feitas no mesmo `UPDATE`. Qualquer outro valor substitui. Quando `custom_base_url` muda (comparação das URLs normalizadas), é obrigatório enviar novo token ou `tokenless: true`; `tokenless: true` remove o token salvo. `tokenless: true` junto com token novo → `400`.
- Validação custom (`provider == "custom"`): `custom_base_url` válida (`http` ou `https`, não vazia), `custom_model_alias` não vazio e `model` não vazio; token opcional. `provider` aceito: `openai`, `anthropic`, `ollama`, `custom`; qualquer outro valor (inclusive vazio) em create/update retorna `400` antes de persistir.
- Descoberta: URL normalizada, timeout de 10s, resposta normalizada `{ "models": [{ "id": "..." }] }`; erros de transporte/upstream retornam mensagem pública sanitizada (502 ou 400) sem token, status bruto ou corpo externo; IDs de modelo que contenham o token usado são omitidos. Quando `bot_id` é informado, o token salvo só é enviado se a `base_url` normalizada for igual ao `custom_base_url` normalizado do bot; para outro destino exige `api_key` novo ou `tokenless: true`. Chamadas por API key com `bot_id` exigem `bots:read` (write implica read); JWT/humano não usa scopes.
- Política de saída custom (`internal/egress`): bloqueio de IP na conexão; redirects somente na origem inicial (mesmos esquema e autoridade, sem downgrade); keep-alive desativado nos clientes descartáveis; corpo limitado. `Policy{AllowLocal: true}` libera loopback/privado (mantém link-local/multicast/unspecified bloqueados), somente com `LINKTOR_AI_ALLOW_LOCAL_ENDPOINTS=true` (`ai.allow_local_endpoints`, default `false`).
- Antes de resolver o provider ou ler histórico no usecase de resposta, validar tenant do bot, tenant do canal e vínculo da conversa com o tenant e o canal.
- Somente no fluxo custom: adapter omite `Authorization` sem token, não propaga erros externos e rejeita respostas 200 que reflitam a credencial; serviço e usecase não concatenam `err.Error()` em `EscalateReason`. `openai`, `anthropic` e `ollama` mantêm transporte, proxy e razões de escalonamento atuais.
- `internal/application/service` **não pode importar** `internal/adapters/ai/*` (ciclo: o adapter importa `service`). A construção do provider custom é injetada por `service.SetCustomProviderBuilder` em `cmd/server/main.go`.
- Cada task escreve **exatamente um arquivo**; só o controller commita (apenas o arquivo da task, após o implementador reportar).
- Frontend sem testes automatizados — verificação manual do fluxo no final; os type-checks locais só ignoram diagnósticos TypeScript de outros arquivos, nunca erro de execução nem diagnóstico global.
- Checks locais que compilam/leem dependências (incluindo `go build`, `go test`, `go vet` e TypeScript) rodam no snapshot privado abaixo. Isso inclui Tasks 16/17 lendo `service` enquanto a Task 19 o altera. Probes que leem apenas o arquivo da própria task podem rodar na árvore compartilhada. A verificação global usa o commit final.
- Estilo existente: erros via `pkg/errors` (`errors.New`/`errors.Wrap` + códigos), respostas via helpers `RespondSuccess`/`RespondError`/`RespondValidationError`, comentários no idioma/estilo dos arquivos vizinhos.

## Setup (controller — executar uma vez antes de despachar a Fase 1)

- [ ] Instalar dependências do admin a partir do lockfile, sem alterá-lo.

Run (a partir de `web/admin`): `npm ci --no-audit --no-fund`
Expected: PASS. Verificar que o lockfile continua intacto: `git status --short -- web/admin/package-lock.json` (a partir da raiz) não imprime nada. Nenhuma task roda `npm install`.

### Snapshot estável por verificação (PowerShell, a partir da raiz)

Para cada check multifile, selecione o caminho único de `Files:` (sem o intervalo de linhas) em `$file`. Rode este bloco após terminar de editar esse arquivo; para a baseline de arquivo novo, omita a cópia se o arquivo ainda não existir. `HEAD` é capturado uma vez e contém todos os pré-requisitos aprovados da task; nenhum outro arquivo em edição é copiado. No snapshot, rode o comando `Verify` da task; para checks TypeScript, rode `npm ci --prefix web/admin --no-audit --no-fund` no snapshot antes do comando e aborte se o exit code não for zero. Não edite nem commite no snapshot.

```powershell
$root = (Get-Location).Path
$base = git rev-parse HEAD
if ($LASTEXITCODE -ne 0) { throw 'Não foi possível capturar HEAD' }
$snapshot = Join-Path ([IO.Path]::GetTempPath()) ("linktor-verify-" + [guid]::NewGuid())
git worktree add --detach $snapshot $base
if ($LASTEXITCODE -ne 0) { throw 'Não foi possível criar o snapshot' }
try {
    if (Test-Path -LiteralPath (Join-Path $root $file) -PathType Leaf) {
        $target = Join-Path $snapshot $file
        [IO.Directory]::CreateDirectory((Split-Path $target)) | Out-Null
        Copy-Item -LiteralPath (Join-Path $root $file) -Destination $target -ErrorAction Stop
    }
    Set-Location -LiteralPath $snapshot
} catch {
    git worktree remove --force $snapshot
    throw
}
```

Depois do check, registre `$LASTEXITCODE` antes de limpar. Retorne com `Set-Location -LiteralPath $root` e remova apenas esse snapshot com `git worktree remove --force $snapshot`. Uma saída não zero do check é falha mesmo se a limpeza passar.

Para os três checks TypeScript locais, defina esta função na sessão do snapshot. O comando chama o compilador instalado diretamente, sem `npx`; um exit code diferente de 0 só é tolerado se for 1 ou 2 e **todos** os diagnósticos reconhecidos forem de outros arquivos. Erros de execução, sinais, saída inesperada e diagnósticos sem arquivo falham.

```powershell
function Test-TaskTypes([string]$file) {
@'
const {spawnSync}=require("node:child_process");
const file=process.argv[2];
const r=spawnSync(process.execPath,["node_modules/typescript/bin/tsc","--noEmit","--incremental","false","--pretty","false"],{cwd:"web/admin",encoding:"utf8"});
const out=(r.stdout||"").trim();
const diag=out.split(/\r?\n/).filter(l=>l.trim()&&!/^\s/.test(l));
const safe=diag.length>0&&diag.every(l=>{
  const m=/^(.+)\(\d+,\d+\): error TS\d+:/.exec(l);
  return m&&m[1].replace(/\\/g,"/")!==file;
});
if(r.error||r.signal||r.stderr||!(r.status===0&&!out||[1,2].includes(r.status)&&safe)){
  console.error(r.error||r.signal||r.stderr||out||"tsc failed without diagnostics");
  process.exit(1);
}
console.log("TSC "+file+" OK");
'@ | node - $file
}
```

### PostgreSQL descartável da feature

Defina a função abaixo no PowerShell e execute `Test-BotFeatureIntegration` tanto na Task 33 (dentro de seu snapshot) quanto na verificação global (no commit final). Requer Docker local; não apontar para banco de dev, compartilhado ou pré-existente. A porta é escolhida pelo Docker, ligada só ao loopback; o container não usa volumes do host. A suíte `TestMigrations` não entra no filtro, pois apaga o schema `public`.

```powershell
function Test-BotFeatureIntegration {
    $name = "linktor-bot-test-" + [guid]::NewGuid()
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
        go test -tags=integration -count=1 ./internal/infrastructure/database/ -run '^(TestBotRepository_(CustomAPIKey.*|UpdatePreservesRotatedTokenAtomically|FindByTenantSurvivesUndecryptableToken)|TestBotService_(UpdateConfig_PreservesTokenOnEmptyAndRedacted|AddEscalationRule_DoesNotWriteStaleCredential))$' -v
        if ($LASTEXITCODE -ne 0) { throw 'Integração da feature falhou' }
    } finally {
        foreach ($key in $keys) { [Environment]::SetEnvironmentVariable($key,$saved[$key]) }
        docker rm -f -v $name | Out-Null
    }
}
```

## File Structure

| Arquivo | Responsabilidade | Task |
|---|---|---|
| `internal/domain/entity/bot.go` | `AIProviderCustom`, campos `BotConfig` (+ `ClearCustomAPIKey` transitório), `Bot.MarshalJSON` (redação) | 1 |
| `web/admin/src/types/index.ts` | `AIProvider` + campos custom/tokenless nos tipos | 2 |
| `web/admin/src/i18n/locales/en.json` | chaves i18n (en) | 3 |
| `web/admin/src/i18n/locales/pt-BR.json` | chaves i18n (pt-BR) | 4 |
| `web/admin/src/i18n/locales/es.json` | chaves i18n (es) | 5 |
| `pkg/crypto/crypto.go` | `EncryptPlaintext` (cifra plaintext sem checar prefixo) | 6 |
| `internal/egress/policy.go` | política de saída compartilhada, normalização/join de URL, leitura limitada | 7 |
| `internal/infrastructure/config/config.go` | `ai.allow_local_endpoints` (default false) | 8 |
| `internal/domain/entity/bot_test.go` | teste de redação/campos | 9 |
| `pkg/crypto/crypto_test.go` | teste de plaintext prefixado | 10 |
| `internal/egress/policy_test.go` | testes da política (loopback, redirect, limite, URL) | 11 |
| `internal/application/service/ai_provider.go` | hook builder + `GetForBot` custom | 12 |
| `web/admin/src/app/(dashboard)/bots/page.tsx` | criação custom, descoberta vinculada, limpeza | 13 |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | edição: seletor habilitado, conversão via `PUT /bots/:id`, descoberta vinculada | 14 |
| `internal/infrastructure/database/bot_secrets.go` | cifrar plaintext / preservar / limpar / restaurar | 15 |
| `internal/adapters/ai/openai/client.go` | egress, limite e sanitização de respostas somente no modo custom | 16 |
| `internal/adapters/ai/openai/provider.go` | repassa `CustomEndpoint` e `AllowLocalEndpoints` | 17 |
| `internal/infrastructure/database/bot_repo.go` | encryptor opcional + preservação atômica no SQL | 18 |
| `internal/application/service/bot.go` | inputs, provider validation, URL/token binding, `GetForBot`, `UpdateConfig(+model)` | 19 |
| `internal/adapters/ai/openai/client_test.go` | regressão do transporte global e helper para decodificar modelo enviado | 20 |
| `internal/infrastructure/database/database_test.go` | atualiza construtor | 21 |
| `internal/application/service/bot_test.go` | testes de validação/URL/token/provider + mock com preservação | 22 |
| `internal/application/usecase/generate_ai_response.go` | valida vínculo tenant/canal/conversa/bot, executa `GetForBot` e sanitiza somente custom | 23 |
| `internal/application/usecase/generate_ai_response_scope_test.go` | regressão de isolamento no usecase de `/ai/generate-response` antes do uso de histórico/credencial | 24 |
| `internal/infrastructure/database/bot_secrets_test.go` | helpers de secrets (prefixo, corrupção, clear/preserve) | 25 |
| `internal/application/service/ai_provider_test.go` | `GetForBot` custom (builder/erros) | 26 |
| `internal/api/handlers/bot.go` | requests custom/tokenless, merge sem copiar token, `CustomModels` (escopo/egress/sanitização/binding) | 27 |
| `internal/adapters/ai/openai/custom_provider_test.go` | provider real HTTP com/sem token e vazamento de credencial | 28 |
| `internal/infrastructure/database/tenant_isolation_integration_test.go` | atualiza construtor | 29 |
| `internal/api/handlers/bot_custom_models_test.go` | testes da descoberta (sucesso, sem token, erros, IDs, binding, escopo) + Create redação | 30 |
| `cmd/server/main.go` | wiring: encryptor, policy, builder real, rota | 31 |
| `internal/api/handlers/bot_custom_config_test.go` | PUT /config/teste preservação vazio/redigido/tokenless; PUT /bots/:id provider/conversão | 32 |
| `internal/infrastructure/database/bot_secrets_integration_test.go` | JSONB cifrado/leitura, preservação atômica sob rotação, listagem resiliente, UpdateConfig vazio/redigido | 33 |
| `cmd/server/custom_provider_test.go` | factory + adapter real HTTP via wiring | 34 |

---

## Phase 1: Fundações (domain, tipos, i18n, crypto, egress, config)

> **Execution:** non-blocking — level 1 of the dependency graph. 8 tasks, one subagent each, dispatched immediately.

### Task 1: Entity Bot — provider custom, campos de config, flag transitória e redação do token

**Depends on:** []

**Files:**
- Modify: `internal/domain/entity/bot.go`

**Verify:** `go build ./internal/domain/entity/` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.RedactedSecret` (const existente em `internal/domain/entity/channel.go`, valor `"__redacted__"`).
- Produces: `entity.AIProviderCustom AIProviderType` (`"custom"`); campos `BotConfig.CustomModelAlias`, `BotConfig.CustomBaseURL`, `BotConfig.CustomAPIKey` (json `custom_model_alias`/`custom_base_url`/`custom_api_key`, `omitempty`) e `BotConfig.ClearCustomAPIKey bool` (`json:"-"`, instrução write-only para `BotRepository.Update`); `(*entity.Bot).MarshalJSON()` com redação. Tasks 9, 12, 15, 17, 18, 19, 22, 23, 26, 27, 30, 33 dependem destes nomes.

- [ ] **Step 1: Baseline**

Run: `go build ./internal/domain/entity/`
Expected: PASS (sem saída).

- [ ] **Step 2: Constante do provider custom**

Em `internal/domain/entity/bot.go`, substituir o bloco de constantes de provider:

```go
const (
	AIProviderOpenAI    AIProviderType = "openai"
	AIProviderAnthropic AIProviderType = "anthropic"
	AIProviderOllama    AIProviderType = "ollama"
	AIProviderCustom    AIProviderType = "custom" // OpenAI-compatible endpoint configured per bot
)
```

- [ ] **Step 3: Campos em `BotConfig`**

Adicionar ao final de `BotConfig` (após `ToolChoice`):

```go
	// Custom provider (AIProviderCustom): OpenAI-compatible endpoint configured
	// per bot. CustomAPIKey is encrypted at rest by BotRepository (when an
	// encryptor is configured) and redacted from API responses by Bot.MarshalJSON.
	CustomModelAlias string `json:"custom_model_alias,omitempty"`
	CustomBaseURL    string `json:"custom_base_url,omitempty"`
	CustomAPIKey     string `json:"custom_api_key,omitempty"`
	// ClearCustomAPIKey is a write-only instruction for BotRepository.Update:
	// when true the stored custom_api_key is removed instead of preserved.
	// It is never serialized.
	ClearCustomAPIKey bool `json:"-"`
```

Atualizar também o comentário do campo `Provider` na struct `Bot`:

```go
	Provider  AIProviderType `json:"provider"` // openai, anthropic, ollama, custom
```

- [ ] **Step 4: `MarshalJSON` com redação**

Adicionar após a struct `Bot` (antes de `NewBot`) e incluir `"encoding/json"` no import do arquivo:

```go
// MarshalJSON redacts Config.CustomAPIKey from any serialized Bot so the token
// never leaks through API responses. It operates on a copy: the in-memory
// struct keeps the real value, so inference (AIProviderFactory.GetForBot) and
// persistence (BotRepository marshals Config itself) are unaffected.
func (b *Bot) MarshalJSON() ([]byte, error) {
	type botAlias Bot
	clone := *b
	if clone.Config.CustomAPIKey != "" {
		clone.Config.CustomAPIKey = RedactedSecret
	}
	return json.Marshal((*botAlias)(&clone))
}
```

- [ ] **Step 5: Verificar**

Run: `go build ./internal/domain/entity/`
Expected: PASS.

### Task 2: Frontend types — `AIProvider` custom e campos custom/tokenless

**Depends on:** []

**Files:**
- Modify: `web/admin/src/types/index.ts`

**Verify:** `Test-TaskTypes 'src/types/index.ts'` no snapshot — exit 0, `TSC src/types/index.ts OK`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada (contrato fixado pela spec; dependências já instaladas no Setup).
- Produces: `AIProvider = 'openai' | 'anthropic' | 'ollama' | 'custom'`; `BotConfig`/`CreateBotInput`/`UpdateBotInput`/`UpdateBotConfigInput` com os campos custom opcionais e `tokenless?: boolean`. Tasks 13 e 14 dependem destes nomes.

- [ ] **Step 1: Union `AIProvider`**

Substituir:

```ts
export type AIProvider = 'openai' | 'anthropic' | 'ollama'
```

por:

```ts
export type AIProvider = 'openai' | 'anthropic' | 'ollama' | 'custom'
```

- [ ] **Step 2: Campos custom em `BotConfig`**

Adicionar ao final de `BotConfig` (após `escalation_rules`):

```ts
  // Provider custom (OpenAI-compatible). custom_api_key volta da API redigido
  // ("__redacted__") ou ausente; em edição, branco preserva o token salvo.
  custom_model_alias?: string
  custom_base_url?: string
  custom_api_key?: string
```

- [ ] **Step 3: Campos custom nos inputs**

Em `CreateBotInput`, adicionar após `model: string`:

```ts
  custom_model_alias?: string
  custom_base_url?: string
  custom_api_key?: string
```

Em `UpdateBotInput`, adicionar após `model?: string`:

```ts
  custom_model_alias?: string
  custom_base_url?: string
  custom_api_key?: string
  tokenless?: boolean
```

Em `UpdateBotConfigInput`, adicionar após `knowledge_base_ids?: string[]`:

```ts
  model?: string
  custom_model_alias?: string
  custom_base_url?: string
  custom_api_key?: string
  tokenless?: boolean
```

- [ ] **Step 4: Verificar**

Run: `Test-TaskTypes 'src/types/index.ts'`
Expected: `TSC src/types/index.ts OK`.

### Task 3: i18n — chaves custom em `en.json`

**Depends on:** []

**Files:**
- Modify: `web/admin/src/i18n/locales/en.json`

**Verify:** `node -e "JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/en.json','utf8'));console.log('JSON OK')"` (raiz do repo) — imprime `JSON OK`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada.
- Produces: chaves `bots.customAlias`, `bots.customBaseUrl`, `bots.customApiKey`, `bots.customViewModels`, `bots.customNoModels` e `bots.detail.customModelTitle`, `bots.detail.customModelDesc`, `bots.detail.customAlias`, `bots.detail.customBaseUrl`, `bots.detail.customApiKey`, `bots.detail.customApiKeyKeepPlaceholder`, `bots.detail.customViewModels`, `bots.detail.customNoModels`, `bots.detail.customTokenless`, `bots.detail.partialSave`. Tasks 13 e 14 usam estes nomes.

- [ ] **Step 1: Chaves no bloco `bots`**

Logo após a linha `"botNamePlaceholder": "e.g., Support Bot",`, inserir (4 espaços):

```json
    "customAlias": "Alias",
    "customBaseUrl": "Base URL",
    "customApiKey": "Token (optional)",
    "customViewModels": "View models",
    "customNoModels": "No models found",
```

- [ ] **Step 2: Chaves no bloco `bots.detail`**

Logo após a linha `"configureModel": "Configure the AI model parameters",`, inserir (6 espaços):

```json
      "customModelTitle": "Custom Model",
      "customModelDesc": "OpenAI-compatible endpoint configuration",
      "customAlias": "Alias",
      "customBaseUrl": "Base URL",
      "customApiKey": "Token",
      "customApiKeyKeepPlaceholder": "Leave blank to keep the current token",
      "customTokenless": "Endpoint without authentication",
      "partialSave": "Model settings saved. Retry saving the remaining settings.",
      "customViewModels": "View models",
      "customNoModels": "No models found",
```

- [ ] **Step 3: Verificar**

Run (raiz do repo): `node -e "JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/en.json','utf8'));console.log('JSON OK')"`
Expected: `JSON OK`.

### Task 4: i18n — chaves custom em `pt-BR.json`

**Depends on:** []

**Files:**
- Modify: `web/admin/src/i18n/locales/pt-BR.json`

**Verify:** `node -e "JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/pt-BR.json','utf8'));console.log('JSON OK')"` (raiz do repo) — imprime `JSON OK`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada.
- Produces: as mesmas chaves da Task 3 em pt-BR (nomes idênticos).

- [ ] **Step 1: Chaves no bloco `bots`**

Logo após a linha `"botNamePlaceholder": "ex: Bot de Suporte",`, inserir (4 espaços):

```json
    "customAlias": "Apelido",
    "customBaseUrl": "URL base",
    "customApiKey": "Token (opcional)",
    "customViewModels": "Ver modelos",
    "customNoModels": "Nenhum modelo encontrado",
```

- [ ] **Step 2: Chaves no bloco `bots.detail`**

Logo após a linha `"configureModel": "Configure os parâmetros do modelo de IA",`, inserir (6 espaços):

```json
      "customModelTitle": "Modelo Custom",
      "customModelDesc": "Configuração do endpoint OpenAI-compatible",
      "customAlias": "Apelido",
      "customBaseUrl": "URL base",
      "customApiKey": "Token",
      "customApiKeyKeepPlaceholder": "Deixe em branco para manter o token atual",
      "customTokenless": "Endpoint sem autenticação",
      "partialSave": "Configuração do modelo salva. Tente salvar as demais alterações novamente.",
      "customViewModels": "Ver modelos",
      "customNoModels": "Nenhum modelo encontrado",
```

- [ ] **Step 3: Verificar**

Run (raiz do repo): `node -e "JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/pt-BR.json','utf8'));console.log('JSON OK')"`
Expected: `JSON OK`.

### Task 5: i18n — chaves custom em `es.json`

**Depends on:** []

**Files:**
- Modify: `web/admin/src/i18n/locales/es.json`

**Verify:** `node -e "JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/es.json','utf8'));console.log('JSON OK')"` (raiz do repo) — imprime `JSON OK`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada.
- Produces: as mesmas chaves da Task 3 em es (nomes idênticos).

- [ ] **Step 1: Chaves no bloco `bots`**

Logo após a linha `"botNamePlaceholder": "ej: Bot de Soporte",`, inserir (4 espaços):

```json
    "customAlias": "Alias",
    "customBaseUrl": "URL base",
    "customApiKey": "Token (opcional)",
    "customViewModels": "Ver modelos",
    "customNoModels": "No se encontraron modelos",
```

- [ ] **Step 2: Chaves no bloco `bots.detail`**

Logo após a linha `"configureModel": "Configure los parámetros del modelo de IA",`, inserir (6 espaços):

```json
      "customModelTitle": "Modelo Personalizado",
      "customModelDesc": "Configuración del endpoint compatible con OpenAI",
      "customAlias": "Alias",
      "customBaseUrl": "URL base",
      "customApiKey": "Token",
      "customApiKeyKeepPlaceholder": "Deja en blanco para mantener el token actual",
      "customTokenless": "Endpoint sin autenticación",
      "partialSave": "Configuración del modelo guardada. Vuelve a guardar los demás cambios.",
      "customViewModels": "Ver modelos",
      "customNoModels": "No se encontraron modelos",
```

- [ ] **Step 3: Verificar**

Run (raiz do repo): `node -e "JSON.parse(require('fs').readFileSync('web/admin/src/i18n/locales/es.json','utf8'));console.log('JSON OK')"`
Expected: `JSON OK`.

### Task 6: Crypto — `EncryptPlaintext` para plaintext recebido

**Depends on:** []

**Files:**
- Modify: `pkg/crypto/crypto.go`

**Verify:** `go build ./pkg/crypto/` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Encryptor`, `encPrefix` (existentes).
- Produces: `(*Encryptor).EncryptPlaintext(plaintext string) (string, error)` — cifra o valor fornecido sem checar `IsEncrypted`; vazio passa vazio. `Encrypt` permanece idempotente para valores já persistidos. Tasks 10 e 15 dependem.

- [ ] **Step 1: Adicionar `EncryptPlaintext` e reutilizá-lo em `Encrypt`**

Substituir o corpo de `Encrypt`:

```go
// Encrypt returns an authenticated, prefixed ciphertext for plaintext. Empty
// strings are returned unchanged so that absent secrets stay absent (and remain
// queryable as "").
func (e *Encryptor) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	// Already encrypted: keep idempotent so callers can re-encrypt freely.
	if IsEncrypted(plaintext) {
		return plaintext, nil
	}

	nonce := make([]byte, e.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}

	sealed := e.gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return encPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}
```

por:

```go
// Encrypt returns an authenticated, prefixed ciphertext for plaintext. Empty
// strings are returned unchanged so that absent secrets stay absent (and remain
// queryable as ""). Values already carrying the enc prefix are returned as-is
// (idempotence for persisted ciphertext).
func (e *Encryptor) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	// Already encrypted: keep idempotent so callers can re-encrypt freely.
	if IsEncrypted(plaintext) {
		return plaintext, nil
	}
	return e.EncryptPlaintext(plaintext)
}

// EncryptPlaintext encrypts plaintext unconditionally, even when the plaintext
// happens to start with the enc prefix. Use this for values freshly received
// from a caller so a credential cannot be mistaken for stored ciphertext.
func (e *Encryptor) EncryptPlaintext(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	nonce := make([]byte, e.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := e.gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return encPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}
```

- [ ] **Step 2: Verificar**

Run: `go build ./pkg/crypto/`
Expected: PASS.

### Task 7: Egress — política compartilhada de saída, URL e limite de leitura

**Depends on:** []

**Files:**
- Create: `internal/egress/policy.go`

**Verify:** `go build ./internal/egress/` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: biblioteca padrão (`net`, `net/http`, `net/url`, `syscall`, `time`, `io`).
- Produces: `egress.Policy{AllowLocal bool}`, `egress.NewHTTPClient(policy Policy, timeout time.Duration) *http.Client`, `egress.ReadLimited(r io.Reader, limit int64) ([]byte, error)`, `egress.MaxResponseBytes`, `egress.NormalizeBaseURL(raw string) (string, error)`, `egress.BuildEndpoint(baseURL, endpoint string) (string, error)`. Tasks 11, 16, 17, 19, 27, 31 dependem destes nomes.

- [ ] **Step 1: Escrever o arquivo** (conteúdo completo)

```go
// Package egress centralizes the outbound HTTP policy for operator-configured
// endpoints (custom AI providers): URL validation, SSRF-safe dialing, redirect
// validation, bounded response reads and explicit deployment opt-in for local
// destinations.
package egress

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// MaxResponseBytes caps how much of an upstream response is read into memory.
const MaxResponseBytes = 4 << 20 // 4 MiB

// Policy controls outbound requests to configurable destinations.
type Policy struct {
	// AllowLocal permits loopback/private destinations. It is false by default
	// and must be enabled explicitly by the deployment.
	AllowLocal bool
}

// isBlockedIP reports whether ip must not be dialed. Link-local (cloud
// metadata), multicast and unspecified addresses are always blocked; loopback
// and private ranges are blocked unless the deployment authorized local
// endpoints.
func isBlockedIP(ip net.IP, allowLocal bool) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return true
	}
	if allowLocal {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate()
}

// NewHTTPClient validates each dialed IP and confines redirects to the
// original origin. Disposable clients do not pool idle connections.
func NewHTTPClient(policy Policy, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	dialer.Control = func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip := net.ParseIP(host)
		if isBlockedIP(ip, policy.AllowLocal) {
			return fmt.Errorf("blocked non-routable address: %s", host)
		}
		return nil
	}

	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext:           dialer.DialContext,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: timeout,
			DisableKeepAlives:     true,
		},
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("too many redirects")
		}
		if err := validateRequestURL(req.URL); err != nil {
			return err
		}
		// Block before sending anything, including a replayed POST body on 307/308.
		if len(via) > 0 && (req.URL.Scheme != via[0].URL.Scheme ||
			!strings.EqualFold(req.URL.Host, via[0].URL.Host)) {
			return fmt.Errorf("redirect outside the original origin")
		}
		return nil
	}
	return client
}

// ReadLimited reads at most limit bytes from r, returning an error when the
// body exceeds the limit instead of buffering an unbounded response.
func ReadLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response exceeds %d bytes", limit)
	}
	return data, nil
}

// NormalizeBaseURL validates an operator-configured OpenAI-compatible base URL
// and returns its canonical form: http/https scheme, host present, no
// userinfo, no query, no fragment, no ".." path segments and no trailing slash.
func NormalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid base URL")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("base URL must use http or https")
	}
	if u.Host == "" {
		return "", fmt.Errorf("base URL must include a host")
	}
	if u.User != nil {
		return "", fmt.Errorf("base URL must not include credentials")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("base URL must not include query or fragment")
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == ".." {
			return "", fmt.Errorf("base URL path must not contain '..'")
		}
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u.String(), nil
}

// BuildEndpoint appends an API path (e.g. "/models") to baseURL using URL path
// semantics instead of string concatenation.
func BuildEndpoint(baseURL, endpoint string) (string, error) {
	normalized, err := NormalizeBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return "", fmt.Errorf("invalid base URL")
	}
	if !strings.HasPrefix(endpoint, "/") {
		endpoint = "/" + endpoint
	}
	u.Path = strings.TrimRight(u.Path, "/") + endpoint
	return u.String(), nil
}

func validateRequestURL(u *url.URL) error {
	if u == nil {
		return fmt.Errorf("empty redirect URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("redirect URL must use http or https")
	}
	if u.Host == "" {
		return fmt.Errorf("redirect URL must include a host")
	}
	if u.User != nil {
		return fmt.Errorf("redirect URL must not include credentials")
	}
	return nil
}
```

- [ ] **Step 2: Verificar**

Run: `go build ./internal/egress/`
Expected: PASS.

### Task 8: Config — autorização de endpoints locais por implantação

**Depends on:** []

**Files:**
- Modify: `internal/infrastructure/config/config.go`

**Verify:** `go build ./internal/infrastructure/config/` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: viper (existente).
- Produces: `Config.AI AIConfig` com `AllowLocalEndpoints bool` (`mapstructure:"allow_local_endpoints"`), env `LINKTOR_AI_ALLOW_LOCAL_ENDPOINTS`, default `false`. Task 31 consome `cfg.AI.AllowLocalEndpoints`.

- [ ] **Step 1: Adicionar `AIConfig`**

Na struct `Config`, adicionar após `Crypto CryptoConfig`:

```go
	AI       AIConfig       `mapstructure:"ai"`
```

Adicionar após a struct `CryptoConfig`:

```go
// AIConfig controls optional AI behavior authorized by the deployment.
type AIConfig struct {
	// AllowLocalEndpoints authorizes custom OpenAI-compatible endpoints on
	// loopback/private addresses. Defaults to false (egress guard active).
	AllowLocalEndpoints bool `mapstructure:"allow_local_endpoints"`
}
```

- [ ] **Step 2: Default explícito**

Em `setDefaults()`, ao final (após `viper.SetDefault("crypto.encryption_key", "change-me-in-production")`), inserir:

```go
	// Custom AI endpoints must not reach local/private addresses unless the
	// deployment explicitly authorizes it.
	viper.SetDefault("ai.allow_local_endpoints", false)
```

- [ ] **Step 3: Verificar**

Run: `go build ./internal/infrastructure/config/`
Expected: PASS.

---

## Phase 2: Testes de fundação, service factory, UI e helpers

> **Execution:** non-blocking — level 2 of the dependency graph. 8 tasks, one subagent each, dispatched as soon as their `Depends on:` tasks are approved and committed.

### Task 9: Teste de redação e campos — `entity/bot_test.go`

**Depends on:** [1]

**Files:**
- Create: `internal/domain/entity/bot_test.go`

**Verify:** `go test ./internal/domain/entity/ -run TestBot_ -v` — PASS (3 testes).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.AIProviderCustom`, campos custom, `BotConfig.ClearCustomAPIKey`, `(*Bot).MarshalJSON` (Task 1), `RedactedSecret` (existente).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Escrever o teste** (arquivo completo)

```go
package entity

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBot_MarshalJSON_RedactsCustomAPIKey(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderCustom, "modelo-1")
	bot.Config.CustomModelAlias = "meu endpoint"
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIKey = "sk-super-secret"

	raw, err := json.Marshal(bot)
	require.NoError(t, err)
	s := string(raw)

	// The token never leaks; non-secret custom fields stay readable.
	assert.NotContains(t, s, "sk-super-secret")
	assert.Contains(t, s, RedactedSecret)
	assert.Contains(t, s, "https://api.exemplo.com/v1")
	assert.Contains(t, s, "meu endpoint")

	// The in-memory struct is untouched (redaction happens on a copy).
	assert.Equal(t, "sk-super-secret", bot.Config.CustomAPIKey)
}

func TestBot_MarshalJSON_EmptyTokenNotRedacted(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderOpenAI, "gpt-4")

	raw, err := json.Marshal(bot)
	require.NoError(t, err)
	s := string(raw)

	assert.NotContains(t, s, RedactedSecret)
	assert.NotContains(t, s, "custom_api_key")
}

func TestBot_MarshalJSON_ClearFlagNotSerialized(t *testing.T) {
	bot := NewBot("tenant1", "Bot", BotTypeAI, AIProviderCustom, "modelo-1")
	bot.Config.ClearCustomAPIKey = true

	raw, err := json.Marshal(bot)
	require.NoError(t, err)

	assert.NotContains(t, string(raw), "clear_custom_api_key")
}
```

- [ ] **Step 2: Rodar e verificar**

Run: `go test ./internal/domain/entity/ -run TestBot_ -v`
Expected: PASS — os 3 testes acima.

### Task 10: Teste de `EncryptPlaintext` — `crypto/crypto_test.go`

**Depends on:** [6]

**Files:**
- Modify: `pkg/crypto/crypto_test.go`

**Verify:** `go test ./pkg/crypto/ -run TestEncryptPlaintext -v` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `EncryptPlaintext`, `IsEncrypted`, `Decrypt` (Task 6).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Adicionar o teste** (após `TestEncryptIsIdempotent`)

```go
func TestEncryptPlaintextEncryptsValuesWithEncPrefix(t *testing.T) {
	e := newTestEncryptor(t)

	// A caller-supplied credential that happens to start with enc:v1: must be
	// treated as plaintext and encrypted for real.
	plaintext := "enc:v1:not-a-ciphertext"
	ciphertext, err := e.EncryptPlaintext(plaintext)
	if err != nil {
		t.Fatalf("EncryptPlaintext: %v", err)
	}
	if !IsEncrypted(ciphertext) {
		t.Fatalf("expected enc prefix, got %q", ciphertext)
	}
	if ciphertext == plaintext {
		t.Fatal("EncryptPlaintext must encrypt even when plaintext carries the enc prefix")
	}

	got, err := e.Decrypt(ciphertext)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if got != plaintext {
		t.Fatalf("round trip mismatch: got %q want %q", got, plaintext)
	}
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./pkg/crypto/ -run TestEncryptPlaintext -v`
Expected: PASS — `TestEncryptPlaintextEncryptsValuesWithEncPrefix`.

### Task 11: Testes da política de egress — `egress/policy_test.go`

**Depends on:** [7]

**Files:**
- Create: `internal/egress/policy_test.go`

**Verify:** `go test ./internal/egress/ -v` — PASS (6 testes).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Policy`, `NewHTTPClient`, `ReadLimited`, `NormalizeBaseURL`, `BuildEndpoint`, `MaxResponseBytes` (Task 7).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Escrever os testes** (arquivo completo)

```go
package egress

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeBaseURL(t *testing.T) {
	valid := map[string]string{
		"https://api.exemplo.com/v1":    "https://api.exemplo.com/v1",
		"https://api.exemplo.com/v1/":   "https://api.exemplo.com/v1",
		"https://api.exemplo.com/v1///": "https://api.exemplo.com/v1",
		"http://localhost:11434/api/":   "http://localhost:11434/api",
	}
	for in, want := range valid {
		got, err := NormalizeBaseURL(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got)
	}

	invalid := []string{
		"",
		"not-a-url",
		"ftp://api.exemplo.com/v1",
		"https://user:pass@api.exemplo.com/v1",
		"https://api.exemplo.com/v1?trace=1",
		"https://api.exemplo.com/v1#frag",
		"https://api.exemplo.com/v1/../v2",
	}
	for _, in := range invalid {
		_, err := NormalizeBaseURL(in)
		assert.Error(t, err, "base_url %q should be rejected", in)
	}
}

func TestBuildEndpointJoinsPath(t *testing.T) {
	got, err := BuildEndpoint("https://api.exemplo.com/v1/", "/models")
	require.NoError(t, err)
	assert.Equal(t, "https://api.exemplo.com/v1/models", got)

	got, err = BuildEndpoint("https://api.exemplo.com/", "chat/completions")
	require.NoError(t, err)
	assert.Equal(t, "https://api.exemplo.com/chat/completions", got)
}

func TestNewHTTPClient_BlocksLoopbackByDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	client := NewHTTPClient(Policy{}, 2*time.Second)
	_, err := client.Get(srv.URL)
	require.Error(t, err)
}

func TestNewHTTPClient_AllowsLocalWhenAuthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	client := NewHTTPClient(Policy{AllowLocal: true}, 2*time.Second)
	resp, err := client.Get(srv.URL)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.True(t, resp.Close, "disposable clients must not leave idle connections")
}

func TestNewHTTPClient_ValidatesRedirects(t *testing.T) {
	t.Run("rejects non-http redirect", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
		}))
		defer srv.Close()

		client := NewHTTPClient(Policy{AllowLocal: true}, 2*time.Second)
		_, err := client.Get(srv.URL)
		require.Error(t, err)
	})

	t.Run("blocks link-local redirect", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		}))
		defer srv.Close()

		client := NewHTTPClient(Policy{AllowLocal: true}, 2*time.Second)
		_, err := client.Get(srv.URL)
		require.Error(t, err)
	})

	t.Run("blocks POST replay outside the origin", func(t *testing.T) {
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Error("cross-origin target received the replayed request")
			w.WriteHeader(http.StatusOK)
		}))
		defer target.Close()
		for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer secret", r.Header.Get("Authorization"))
				http.Redirect(w, r, target.URL, status)
			}))
			client := NewHTTPClient(Policy{AllowLocal: true}, 2*time.Second)
			req, err := http.NewRequest(http.MethodPost, source.URL, strings.NewReader(`{"prompt":"private"}`))
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer secret")
			_, err = client.Do(req)
			source.Close()
			require.ErrorContains(t, err, "redirect outside the original origin")
		}
	})

	t.Run("blocks HTTPS downgrade on the same authority", func(t *testing.T) {
		source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://"+r.Host+"/downgrade", http.StatusTemporaryRedirect)
		}))
		defer source.Close()
		client := NewHTTPClient(Policy{AllowLocal: true}, 2*time.Second)
		client.Transport.(*http.Transport).TLSClientConfig = source.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		_, err := client.Post(source.URL, "application/json", strings.NewReader(`{"prompt":"private"}`))
		require.ErrorContains(t, err, "redirect outside the original origin")
	})

	t.Run("allows same-origin relative redirect", func(t *testing.T) {
		source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" {
				http.Redirect(w, r, "/models", http.StatusFound)
				return
			}
			assert.Equal(t, "/models", r.URL.Path)
			w.WriteHeader(http.StatusOK)
		}))
		defer source.Close()
		client := NewHTTPClient(Policy{AllowLocal: true}, 2*time.Second)
		resp, err := client.Get(source.URL)
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})
}

func TestReadLimited(t *testing.T) {
	data, err := ReadLimited(strings.NewReader("12345"), 5)
	require.NoError(t, err)
	assert.Equal(t, "12345", string(data))

	_, err = ReadLimited(strings.NewReader("123456"), 5)
	assert.Error(t, err)
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/egress/ -v`
Expected: PASS — `TestNormalizeBaseURL`, `TestBuildEndpointJoinsPath`, `TestNewHTTPClient_BlocksLoopbackByDefault`, `TestNewHTTPClient_AllowsLocalWhenAuthorized`, `TestNewHTTPClient_ValidatesRedirects` (5 subtests), `TestReadLimited`.

### Task 12: `GetForBot` custom + hook de construção — `service/ai_provider.go`

**Depends on:** [1]

**Files:**
- Modify: `internal/application/service/ai_provider.go`

**Verify:** `go test ./internal/application/service/ -run TestAIProviderFactory_GetForBot -v` — PASS: o teste existente `TestAIProviderFactory_GetForBot` (provider openai registrado, bot openai) continua verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.AIProviderCustom`, `entity.Bot.Config.CustomBaseURL`/`CustomAPIKey` (Task 1).
- Produces: `service.SetCustomProviderBuilder(builder func(bot *entity.Bot) AIProvider)` (hook global chamado em `cmd/server/main.go` — Task 31); `(*AIProviderFactory).GetForBot(bot *entity.Bot) (AIProvider, error)` com ramo custom: sem builder → erro `custom AI provider builder not configured`; sem `CustomBaseURL` → erro `custom AI provider requires a base URL`; senão `customProviderBuilder(bot)`. Tasks 19, 23, 26, 31, 34 dependem destes nomes.

- [ ] **Step 1: Baseline**

Run: `go test ./internal/application/service/ -run TestAIProviderFactory_GetForBot -v`
Expected: PASS (comportamento atual: `GetForBot` delega para `Get`).

- [ ] **Step 2: Hook de construção do provider custom**

Substituir o método existente `GetForBot`:

```go
// GetForBot returns the appropriate AI provider for a bot
func (f *AIProviderFactory) GetForBot(bot *entity.Bot) (AIProvider, error) {
	return f.Get(bot.Provider)
}
```

por:

```go
// customProviderBuilder builds the AIProvider for bots with Provider
// "custom". Injected at startup (cmd/server/main.go) because the OpenAI
// adapter imports this package — importing it back would be an import cycle.
var customProviderBuilder func(bot *entity.Bot) AIProvider

// SetCustomProviderBuilder registers the builder used by GetForBot for custom
// bots. Must be called before the first GetForBot on a custom bot.
func SetCustomProviderBuilder(builder func(bot *entity.Bot) AIProvider) {
	customProviderBuilder = builder
}

// GetForBot returns the appropriate AI provider for a bot. Custom bots run on
// their own OpenAI-compatible endpoint (base URL + optional token from the bot
// config); every other provider keeps the type lookup.
func (f *AIProviderFactory) GetForBot(bot *entity.Bot) (AIProvider, error) {
	if bot.Provider == entity.AIProviderCustom {
		if customProviderBuilder == nil {
			return nil, fmt.Errorf("custom AI provider builder not configured")
		}
		if bot.Config.CustomBaseURL == "" {
			return nil, fmt.Errorf("custom AI provider requires a base URL")
		}
		return customProviderBuilder(bot), nil
	}
	return f.Get(bot.Provider)
}
```

(`fmt` já está importado no arquivo.)

- [ ] **Step 3: Verificar**

Run: `go test ./internal/application/service/ -run TestAIProviderFactory_GetForBot -v`
Expected: PASS — `TestAIProviderFactory_GetForBot` (openai, comportamento inalterado).

### Task 13: UI admin — form de criação com provider Custom, descoberta vinculada e Ver modelos

**Depends on:** [2, 3, 4, 5]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx`

**Verify:** `Test-TaskTypes 'src/app/(dashboard)/bots/page.tsx'` no snapshot — exit 0, `TSC src/app/(dashboard)/bots/page.tsx OK`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `AIProvider` incluindo `'custom'` e campos custom em `CreateBotInput` (Task 2); chaves i18n das Tasks 3-5; `POST /ai/custom-models` (contrato da spec, implementado na Task 27; payload `{ base_url, api_key }`).
- Produces: formulário de criação funcional para provider custom com descoberta invalidada ao trocar URL/token, descarte de respostas atrasadas e limpeza do token ao salvar (nenhum consumidor posterior).

- [ ] **Step 1: Import `useRef` e configuração do provider**

Substituir:

```ts
import { useState } from 'react'
```

por:

```ts
import { useState, useRef } from 'react'
```

Adicionar ao final do objeto `providerConfigs` (após `ollama`):

```ts
  custom: {
    label: 'Custom',
    models: [],
  },
```

- [ ] **Step 2: Estado + handlers de descoberta no `CreateBotDialog`**

Logo após `const queryClient = useQueryClient()`, adicionar:

```ts
  const { toast } = useToast()
  const [customModels, setCustomModels] = useState<string[]>([])
  const [modelsLoading, setModelsLoading] = useState(false)
  const modelsRequestRef = useRef(0)

  // Any change to the inputs used by discovery invalidates the listed models
  // and any in-flight response bound to the previous destination/credential.
  const invalidateCustomModels = () => {
    modelsRequestRef.current += 1
    setCustomModels([])
    setModelsLoading(false)
  }

  // Ver modelos: lista os modelos do endpoint digitado com o token digitado.
  // A resposta atrasada de uma consulta anterior é descartada pelo request id.
  const handleViewModels = async () => {
    const baseUrl = (formData.custom_base_url ?? '').trim()
    const apiKey = formData.custom_api_key ?? ''
    if (!baseUrl) return
    const requestId = ++modelsRequestRef.current
    setModelsLoading(true)
    try {
      const data = await api.post<{ models: { id: string }[] }>('/ai/custom-models', {
        base_url: baseUrl,
        api_key: apiKey,
      })
      if (requestId !== modelsRequestRef.current) return
      const ids = (data.models ?? []).map((m) => m.id)
      setCustomModels(ids)
      if (ids.length > 0) {
        setFormData((prev) => (ids.includes(prev.model) ? prev : { ...prev, model: ids[0] }))
      }
    } catch (err) {
      if (requestId !== modelsRequestRef.current) return
      toast({
        title: tCommon('error'),
        description: err instanceof Error ? err.message : String(err),
        variant: 'error',
      })
    } finally {
      if (requestId === modelsRequestRef.current) setModelsLoading(false)
    }
  }
```

No `onSuccess` do `createMutation`, substituir o `setFormData({...})` existente por:

```ts
      modelsRequestRef.current += 1
      setCustomModels([])
      setModelsLoading(false)
      setFormData({
        name: '',
        type: 'customer_service',
        provider: 'openai',
        model: 'gpt-4',
        custom_model_alias: '',
        custom_base_url: '',
        custom_api_key: '',
      })
```

- [ ] **Step 3: Provider select invalida descoberta ao trocar**

Substituir o `onValueChange` do select de provider:

```tsx
                  onValueChange={(value: AIProvider) => {
                    const newModels = providerConfigs[value]?.models || []
                    setFormData({
                      ...formData,
                      provider: value,
                      model: newModels[0] || '',
                    })
                  }}
```

por:

```tsx
                  onValueChange={(value: AIProvider) => {
                    const newModels = providerConfigs[value]?.models || []
                    invalidateCustomModels()
                    setFormData({
                      ...formData,
                      provider: value,
                      model: newModels[0] || '',
                    })
                  }}
```

- [ ] **Step 4: Model select condicional + bloco custom**

Substituir a célula do model select dentro do grid `grid grid-cols-2 gap-4` deste arquivo:

```tsx
              <div className="grid gap-2">
                <Label htmlFor="model">{t('model')}</Label>
                <Select
                  value={formData.model}
                  onValueChange={(value) => setFormData({ ...formData, model: value })}
                >
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {availableModels.map((model) => (
                      <SelectItem key={model} value={model}>
                        {model}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
```

por:

```tsx
              {formData.provider !== 'custom' && (
                <div className="grid gap-2">
                  <Label htmlFor="model">{t('model')}</Label>
                  <Select
                    value={formData.model}
                    onValueChange={(value) => setFormData({ ...formData, model: value })}
                  >
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {availableModels.map((model) => (
                        <SelectItem key={model} value={model}>
                          {model}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              )}
```

E, logo após o `</div>` de fechamento desse grid (antes do fechamento do `<div className="grid gap-4 py-4">`), inserir o bloco custom:

```tsx
            {formData.provider === 'custom' && (
              <div className="grid gap-4 rounded-lg border p-4">
                <div className="grid gap-2">
                  <Label htmlFor="custom-alias">{t('customAlias')}</Label>
                  <Input
                    id="custom-alias"
                    value={formData.custom_model_alias ?? ''}
                    onChange={(e) => setFormData({ ...formData, custom_model_alias: e.target.value })}
                    required
                  />
                </div>
                <div className="grid gap-2">
                  <Label htmlFor="custom-base-url">{t('customBaseUrl')}</Label>
                  <Input
                    id="custom-base-url"
                    type="url"
                    placeholder="https://api.exemplo.com/v1"
                    value={formData.custom_base_url ?? ''}
                    onChange={(e) => {
                      invalidateCustomModels()
                      setFormData((prev) => ({ ...prev, custom_base_url: e.target.value, model: '' }))
                    }}
                    required
                  />
                </div>
                <div className="grid gap-2">
                  <Label htmlFor="custom-api-key">{t('customApiKey')}</Label>
                  <Input
                    id="custom-api-key"
                    type="password"
                    value={formData.custom_api_key ?? ''}
                    onChange={(e) => {
                      invalidateCustomModels()
                      setFormData((prev) => ({ ...prev, custom_api_key: e.target.value, model: '' }))
                    }}
                  />
                </div>
                <div className="grid gap-2">
                  <Label htmlFor="custom-model">{t('model')}</Label>
                  <div className="flex gap-2">
                    <Select
                      value={formData.model}
                      onValueChange={(value) => setFormData({ ...formData, model: value })}
                    >
                      <SelectTrigger className="flex-1">
                        <SelectValue placeholder={t('customNoModels')} />
                      </SelectTrigger>
                      <SelectContent>
                        {customModels.map((model) => (
                          <SelectItem key={model} value={model}>
                            {model}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    <Button
                      type="button"
                      variant="outline"
                      onClick={handleViewModels}
                      disabled={modelsLoading || !formData.custom_base_url}
                    >
                      {t('customViewModels')}
                    </Button>
                  </div>
                </div>
              </div>
            )}
```

Observação: ao trocar o provider para `custom`, o `onValueChange` existente já define `model: ''` (pois `providerConfigs.custom.models` é vazio).

- [ ] **Step 5: Verificar**

Run: `Test-TaskTypes 'src/app/(dashboard)/bots/page.tsx'`
Expected: exit 0, `TSC src/app/(dashboard)/bots/page.tsx OK`.

### Task 14: UI admin — edição no detalhe: provider habilitado, conversão via `PUT /bots/:id`, descoberta vinculada

**Depends on:** [2, 3, 4, 5]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx`

**Verify:** `Test-TaskTypes 'src/app/(dashboard)/bots/[id]/page.tsx'` no snapshot — exit 0, `TSC src/app/(dashboard)/bots/[id]/page.tsx OK`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: tipos `AIProvider`, campos custom e `tokenless` em `UpdateBotConfigInput`/`UpdateBotInput` (Task 2); chaves i18n das Tasks 3-5; `POST /ai/custom-models` (`{ base_url, api_key, bot_id, tokenless }`); `PUT /bots/:id` (provider + model + custom fields + tokenless) e `PUT /bots/:id/config` (demais campos) das Tasks 19/27.
- Produces: formulário de edição com seletor de provider habilitado, conversão para Custom salva via `PUT /bots/:id`, descoberta vinculada aos dados da consulta e token limpo após salvar.

- [ ] **Step 1: Imports e `providerConfigs`**

Substituir:

```ts
import { useState, type ReactNode } from 'react'
```

por:

```ts
import { useState, useRef, type ReactNode } from 'react'
```

Adicionar imports (ao lado dos demais imports de `@/`):

```ts
import { Switch } from '@/components/ui/switch'
import { useToast } from '@/hooks/use-toast'
```

No bloco `import type { ... } from '@/types'`, adicionar `UpdateBotInput` à lista de tipos.

Adicionar ao final do objeto `providerConfigs`:

```ts
  custom: {
    label: 'Custom',
    models: [],
  },
```

- [ ] **Step 2: Estado de edição, provider selecionado e descoberta**

Logo após `const [hasChanges, setHasChanges] = useState(false)`, adicionar:

```ts
  const { toast } = useToast()
  const [selectedProvider, setSelectedProvider] = useState<AIProvider | null>(null)
  const [customToken, setCustomToken] = useState('')
  const [customTokenless, setCustomTokenless] = useState(false)
  const [customModels, setCustomModels] = useState<string[]>([])
  const [modelsLoading, setModelsLoading] = useState(false)
  const [selectedModel, setSelectedModel] = useState<string | null>(null)
  const modelsRequestRef = useRef(0)

  // Invalidate listed models and discard in-flight responses tied to previous
  // endpoint/token inputs.
  const invalidateCustomModels = () => {
    modelsRequestRef.current += 1
    setCustomModels([])
    setModelsLoading(false)
  }
```

Logo após a definição de `channels`/`knowledgeBases` (antes da mutation), adicionar:

```ts
  const activeProvider: AIProvider = selectedProvider ?? bot?.provider ?? 'openai'
  const activeModel = selectedModel ?? (bot && activeProvider === bot.provider ? bot.model : '')
  const activeCustomModel = activeProvider === 'custom' ? activeModel : ''
  const customModelOptions =
    activeCustomModel && !customModels.includes(activeCustomModel)
      ? [activeCustomModel, ...customModels]
      : customModels
  const canSaveModel = activeProvider === 'custom'
    ? Boolean(activeCustomModel)
    : activeProvider === bot?.provider || providerConfigs[activeProvider].models.includes(activeModel)
```

Trocar a linha de estado de regras por estas duas e, no inicializador existente, remover apenas `setConfig(bot.config || {})` e `setEscalationRules(bot.config?.escalation_rules || [])`. Os campos já usam `config.campo ?? bot.config?.campo`; `config` passa a guardar somente o rascunho.

```ts
  const [draftRules, setEscalationRules] = useState<EscalationRule[] | null>(null)
  const escalationRules = draftRules ?? bot?.config?.escalation_rules ?? []
```

- [ ] **Step 3: Mutation de save combinada e handlers**

Substituir a mutation:

```ts
  // Update config mutation
  const updateConfigMutation = useMutation({
    mutationFn: (data: Partial<BotConfig>) => api.put(`/bots/${botId}/config`, data),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.bots.detail(botId) })
      setHasChanges(false)
    },
  })
```

por:

```ts
  const resetModelDraft = () => {
    setSelectedProvider(null)
    setSelectedModel(null)
    setCustomToken('')
    setCustomTokenless(false)
    invalidateCustomModels()
  }

  const updateConfigMutation = useMutation({
    mutationFn: async (data: { config: Partial<BotConfig>; bot: UpdateBotInput }) => {
      const savedBot = Object.keys(data.bot).length
        ? await api.put<Bot>(`/bots/${botId}`, data.bot)
        : null
      if (Object.keys(data.config).length) {
        try {
          await api.put(`/bots/${botId}/config`, data.config)
        } catch (err) {
          if (!savedBot) throw err
          return { savedBot, remaining: data.config, error: err }
        }
      }
      return null
    },
    onSuccess: async (partial) => {
      const key = queryKeys.bots.detail(botId)
      resetModelDraft()
      if (partial) {
        // Rebase on the first PUT: a retry must not resend the applied credentials.
        queryClient.setQueryData(key, partial.savedBot)
        const { escalation_rules, ...remaining } = partial.remaining
        setConfig(remaining)
        setEscalationRules(escalation_rules ?? null)
        toast({
          title: t('partialSave'),
          description: partial.error instanceof Error ? partial.error.message : String(partial.error),
          variant: 'error',
        })
      } else {
        await queryClient.invalidateQueries({ queryKey: key })
        setConfig({})
        setEscalationRules(null)
        setHasChanges(false)
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.bots.all })
    },
    onError: (err) => {
      toast({
        title: tCommon('error'),
        description: err instanceof Error ? err.message : String(err),
        variant: 'error',
      })
    },
  })
```

Substituir `handleSave`:

```ts
  const handleSave = () => {
    updateConfigMutation.mutate({
      ...config,
      escalation_rules: escalationRules,
    })
  }
```

por:

```ts
  const handleSave = () => {
    if (!bot || !canSaveModel) return
    const { custom_model_alias, custom_base_url, ...generalConfig } = config
    const botPayload: UpdateBotInput = {}
    if (activeProvider !== bot.provider) botPayload.provider = activeProvider
    if (activeModel !== bot.model) botPayload.model = activeModel
    if (activeProvider === 'custom') {
      if (custom_model_alias !== undefined && custom_model_alias !== bot.config?.custom_model_alias) {
        botPayload.custom_model_alias = custom_model_alias
      }
      if (custom_base_url !== undefined && custom_base_url.trim() !== bot.config?.custom_base_url) {
        botPayload.custom_base_url = custom_base_url.trim()
      }
      if (customTokenless) {
        botPayload.tokenless = true
      } else if (customToken.trim()) {
        botPayload.custom_api_key = customToken.trim()
      }
    }
    const draft = { ...generalConfig, escalation_rules: draftRules ?? undefined }
    const configPayload: Partial<BotConfig> = Object.fromEntries(
      Object.entries(draft).filter(([key, value]) => value !== undefined &&
        JSON.stringify(value) !== JSON.stringify(
          bot.config?.[key as keyof BotConfig] ?? (key === 'escalation_rules' ? [] : undefined),
        )),
    )
    updateConfigMutation.mutate({ config: configPayload, bot: botPayload })
  }

  // Ver modelos: em edição, o token em branco usa o token salvo do bot
  // (bot_id) apenas quando a URL não mudou; URL nova exige token novo ou o
  // modo explícito sem autenticação.
  const handleViewModels = async () => {
    if (!bot) return
    const baseUrl = (config.custom_base_url ?? bot.config?.custom_base_url ?? '').trim()
    if (!baseUrl) return
    const requestId = ++modelsRequestRef.current
    setModelsLoading(true)
    try {
      const body: Record<string, string | boolean> = { base_url: baseUrl }
      if (customTokenless) {
        body.tokenless = true
      } else if (customToken.trim()) {
        body.api_key = customToken.trim()
      } else {
        body.bot_id = botId
      }
      const data = await api.post<{ models: { id: string }[] }>('/ai/custom-models', body)
      if (requestId !== modelsRequestRef.current) return
      setCustomModels((data.models ?? []).map((m) => m.id))
    } catch (err) {
      if (requestId !== modelsRequestRef.current) return
      toast({
        title: tCommon('error'),
        description: err instanceof Error ? err.message : String(err),
        variant: 'error',
      })
    } finally {
      if (requestId === modelsRequestRef.current) setModelsLoading(false)
    }
  }
```

- [ ] **Step 4: Seletor de provider habilitado e model select estático**

Substituir no Card "modelSettings":

```tsx
                  <div className="space-y-2">
                    <Label>{t('aiProvider')}</Label>
                    <Select value={bot.provider} disabled>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {Object.entries(providerConfigs).map(([key, cfg]) => (
                          <SelectItem key={key} value={key}>{cfg.label}</SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
```

por:

```tsx
                  <div className="space-y-2">
                    <Label>{t('aiProvider')}</Label>
                    <Select
                      value={activeProvider}
                      onValueChange={(value: AIProvider) => {
                        setSelectedProvider(value)
                         setSelectedModel(null)
                        invalidateCustomModels()
                        setHasChanges(true)
                      }}
                    >
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {Object.entries(providerConfigs).map(([key, cfg]) => (
                          <SelectItem key={key} value={key}>{cfg.label}</SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
```

Substituir a célula do model select:

```tsx
                  <div className="space-y-2">
                    <Label>{t('model')}</Label>
                    <Select value={bot.model} disabled>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {providerConfigs[bot.provider]?.models.map((m) => (
                          <SelectItem key={m} value={m}>{m}</SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
```

por:

```tsx
                  {activeProvider !== 'custom' && (
                    <div className="space-y-2">
                      <Label>{t('model')}</Label>
                      <Select
                        value={activeModel}
                        disabled={activeProvider === bot.provider}
                        onValueChange={(value) => { setSelectedModel(value); setHasChanges(true) }}
                      >
                        <SelectTrigger>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {providerConfigs[activeProvider]?.models.map((m) => (
                            <SelectItem key={m} value={m}>{m}</SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    </div>
                  )}
```

- [ ] **Step 5: Card de modelo custom na aba General**

Logo após o `</Card>` de fechamento do Card "modelSettings" (antes do `</TabScrollContent>` correspondente), inserir:

```tsx
              {activeProvider === 'custom' && (
                <Card>
                  <CardHeader>
                    <CardTitle>{t('customModelTitle')}</CardTitle>
                    <CardDescription>{t('customModelDesc')}</CardDescription>
                  </CardHeader>
                  <CardContent className="space-y-4">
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
                    <div className="space-y-2">
                      <Label>{t('customApiKey')}</Label>
                      <Input
                        type="password"
                        placeholder={t('customApiKeyKeepPlaceholder')}
                        value={customToken}
                        disabled={customTokenless}
                        onChange={(e) => {
                          invalidateCustomModels()
                          setSelectedModel('')
                          setCustomToken(e.target.value)
                          setHasChanges(true)
                        }}
                      />
                    </div>
                    <div className="flex items-center justify-between rounded-lg border p-3">
                      <Label>{t('customTokenless')}</Label>
                      <Switch
                        checked={customTokenless}
                        onCheckedChange={(checked) => {
                          setCustomTokenless(checked)
                          if (checked) setCustomToken('')
                          invalidateCustomModels()
                          setSelectedModel('')
                          setHasChanges(true)
                        }}
                      />
                    </div>
                    <div className="space-y-2">
                      <Label>{t('model')}</Label>
                      <div className="flex gap-2">
                        <Select
                          value={activeCustomModel}
                          onValueChange={(value) => {
                            setSelectedModel(value)
                            setHasChanges(true)
                          }}
                        >
                          <SelectTrigger className="flex-1">
                            <SelectValue placeholder={t('customNoModels')} />
                          </SelectTrigger>
                          <SelectContent>
                            {customModelOptions.map((m) => (
                              <SelectItem key={m} value={m}>
                                {m}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                        <Button
                          type="button"
                          variant="outline"
                          onClick={handleViewModels}
                          disabled={modelsLoading}
                        >
                          {t('customViewModels')}
                        </Button>
                      </div>
                    </div>
                  </CardContent>
                </Card>
              )}
```

- [ ] **Step 6: Bloquear saves inválidos e novas edições durante a mutation**

Substituir o botão de salvar (a linha de abertura) por:

```tsx
            <Button onClick={handleSave} disabled={!hasChanges || !canSaveModel || updateConfigMutation.isPending}>
```

Envolver o bloco que vai de `<Tabs value={activeTab} onValueChange={setActiveTab}>` a `</Tabs>` em `<div inert={updateConfigMutation.isPending}>` e `</div>`. Não mover o botão de salvar para dentro desse bloco.

- [ ] **Step 7: Verificar**

Run: `Test-TaskTypes 'src/app/(dashboard)/bots/[id]/page.tsx'`
Expected: exit 0, `TSC src/app/(dashboard)/bots/[id]/page.tsx OK`.

### Task 15: Secrets do bot — cifrar plaintext, preservar/limpar, restaurar resiliente

**Depends on:** [1, 6]

**Files:**
- Create: `internal/infrastructure/database/bot_secrets.go`

**Verify:** `go build ./internal/infrastructure/database/` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `crypto.Encryptor.EncryptPlaintext`, `crypto.IsEncrypted`, `crypto.Encryptor.Decrypt` (Task 6); `entity.BotConfig`, `entity.RedactedSecret` (Task 1/existente); `pkg/logger.Warn`.
- Produces: `prepareBotSecretsForCreate(enc, cfg) (entity.BotConfig, error)`; `prepareBotSecretsForUpdate(enc, cfg) (out entity.BotConfig, preserve, clear bool, err error)`; `restoreBotSecrets(enc, cfg *entity.BotConfig) error`. Task 18 consome; Tasks 25 e 33 testam.

- [ ] **Step 1: Escrever o arquivo** (conteúdo completo)

```go
package database

import (
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/crypto"
	"github.com/msgfy/linktor/pkg/logger"
)

// prepareBotSecretsForCreate returns a copy of cfg with a freshly encrypted
// CustomAPIKey. Caller plaintext is encrypted unconditionally (EncryptPlaintext)
// so a credential starting with "enc:v1:" is not mistaken for stored
// ciphertext. A nil enc returns cfg unchanged (no-encryption deployments). The
// input is never mutated: the caller keeps serving the in-memory bot with the
// real token, and API responses redact it in entity.Bot.MarshalJSON.
func prepareBotSecretsForCreate(enc *crypto.Encryptor, cfg entity.BotConfig) (entity.BotConfig, error) {
	out := cfg
	out.ClearCustomAPIKey = false
	if enc == nil || out.CustomAPIKey == "" {
		return out, nil
	}
	encrypted, err := enc.EncryptPlaintext(out.CustomAPIKey)
	if err != nil {
		return cfg, err
	}
	out.CustomAPIKey = encrypted
	return out, nil
}

// prepareBotSecretsForUpdate returns the config to marshal plus the SQL write
// mode for custom_api_key:
//   - clear: remove the stored key (explicit tokenless configuration);
//   - preserve: leave the stored key untouched atomically in SQL (incoming key
//     absent, empty or redacted);
//   - otherwise: encrypt the freshly supplied plaintext and replace it.
//
// The input is not mutated.
func prepareBotSecretsForUpdate(enc *crypto.Encryptor, cfg entity.BotConfig) (out entity.BotConfig, preserve, clear bool, err error) {
	out = cfg
	out.ClearCustomAPIKey = false
	if cfg.ClearCustomAPIKey {
		out.CustomAPIKey = ""
		return out, false, true, nil
	}
	if cfg.CustomAPIKey == "" || cfg.CustomAPIKey == entity.RedactedSecret {
		out.CustomAPIKey = ""
		return out, true, false, nil
	}
	if enc != nil {
		encrypted, encErr := enc.EncryptPlaintext(cfg.CustomAPIKey)
		if encErr != nil {
			return cfg, false, false, encErr
		}
		out.CustomAPIKey = encrypted
	}
	return out, false, false, nil
}

// restoreBotSecrets decrypts persisted CustomAPIKey ciphertext in place after a
// row scan. Values without the enc prefix are legacy plaintext and pass
// through. A prefixed value that cannot be decrypted (wrong key/corrupt) is
// cleared and logged instead of aborting a listing scan; the token must be
// re-entered by the admin.
func restoreBotSecrets(enc *crypto.Encryptor, cfg *entity.BotConfig) error {
	if enc == nil || cfg.CustomAPIKey == "" {
		return nil
	}
	if !crypto.IsEncrypted(cfg.CustomAPIKey) {
		return nil
	}
	decrypted, err := enc.Decrypt(cfg.CustomAPIKey)
	if err != nil {
		logger.Warn("bot custom_api_key could not be decrypted; clearing token")
		cfg.CustomAPIKey = ""
		return nil
	}
	cfg.CustomAPIKey = decrypted
	return nil
}
```

- [ ] **Step 2: Verificar**

Run: `go build ./internal/infrastructure/database/`
Expected: PASS.

### Task 16: Adapter OpenAI — URL normalizada/join, egress+limite, erros sanitizados e header opcional

**Depends on:** [7]

**Files:**
- Modify: `internal/adapters/ai/openai/client.go`

**Verify:** `go build ./internal/adapters/ai/openai/` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `egress.NormalizeBaseURL`, `egress.BuildEndpoint`, `egress.NewHTTPClient`, `egress.Policy`, `egress.ReadLimited`, `egress.MaxResponseBytes` (Task 7).
- Produces: `ClientConfig.CustomEndpoint bool` e `AllowLocalEndpoints bool` (Task 17 repassa; Task 31 só ativa para custom). Sem `CustomEndpoint`, preserva URL, cliente HTTP padrão, proxy, headers e erros existentes.

- [ ] **Step 1: Config, construtor e import**

Manter `io`; adicionar ao bloco de imports:

```go
	"strings"

	"github.com/msgfy/linktor/internal/egress"
```

Adicionar `customEndpoint bool` no `Client` e substituir `ClientConfig` por:

```go
type ClientConfig struct {
	APIKey     string
	OrgID      string
	BaseURL    string
	Timeout    time.Duration
	MaxRetries int
	RateLimit  int // requests per minute
	CustomEndpoint      bool
	AllowLocalEndpoints bool
}
```

Substituir `NewClient`:

```go
// NewClient creates a new OpenAI client
func NewClient(config *ClientConfig) *Client {
	baseURL := config.BaseURL
	if baseURL == "" {
		baseURL = defaultBaseURL
	}

	timeout := config.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}

	rateLimit := config.RateLimit
	if rateLimit == 0 {
		rateLimit = 60 // Default 60 requests per minute
	}

	return &Client{
		httpClient: &http.Client{
			Timeout: timeout,
		},
		baseURL:     baseURL,
		apiKey:      config.APIKey,
		orgID:       config.OrgID,
		rateLimiter: rate.NewLimiter(rate.Every(time.Minute/time.Duration(rateLimit)), 1),
	}
}
```

por:

```go
// NewClient creates a new OpenAI client
func NewClient(config *ClientConfig) *Client {
	baseURL := config.BaseURL
	if baseURL == "" && !config.CustomEndpoint {
		baseURL = defaultBaseURL
	}
	timeout := config.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}

	rateLimit := config.RateLimit
	if rateLimit == 0 {
		rateLimit = 60 // Default 60 requests per minute
	}

	httpClient := &http.Client{Timeout: timeout}
	if config.CustomEndpoint {
		httpClient = egress.NewHTTPClient(egress.Policy{AllowLocal: config.AllowLocalEndpoints}, timeout)
	}
	return &Client{
		httpClient:     httpClient,
		baseURL:         baseURL,
		apiKey:          config.APIKey,
		orgID:           config.OrgID,
		rateLimiter:     rate.NewLimiter(rate.Every(time.Minute/time.Duration(rateLimit)), 1),
		customEndpoint: config.CustomEndpoint,
	}
}
```

- [ ] **Step 2: `CreateChatCompletion` — endpoint via join, limite e erro sanitizado**

Inserir antes da linha `httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/chat/completions", bytes.NewReader(body))`. Manter o caminho legado integralmente:

```go
	if c.customEndpoint {
		var result ChatCompletionResponse
		if err := c.postCustom(ctx, "/chat/completions", body, &result); err != nil {
			return nil, err
		}
		return &result, nil
	}
```

- [ ] **Step 3: `CreateEmbedding` — mesmo tratamento**

Inserir antes da linha `httpReq, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/embeddings", bytes.NewReader(body))`. Manter o caminho legado integralmente:

```go
	if c.customEndpoint {
		var result EmbeddingResponse
		if err := c.postCustom(ctx, "/embeddings", body, &result); err != nil {
			return nil, err
		}
		return &result, nil
	}
```

Adicionar este método antes de `setHeaders`:

```go
func (c *Client) postCustom(ctx context.Context, path string, body []byte, result any) error {
	endpoint, err := egress.BuildEndpoint(c.baseURL, path)
	if err != nil {
		return fmt.Errorf("invalid custom OpenAI endpoint")
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("could not create custom OpenAI request")
	}
	c.setHeaders(httpReq)
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("custom OpenAI request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("API error (%d)", resp.StatusCode)
	}
	respBody, err := egress.ReadLimited(resp.Body, egress.MaxResponseBytes)
	if err != nil {
		return fmt.Errorf("could not read custom OpenAI response")
	}
	if c.apiKey != "" {
		// Only check values that are propagated to callers; JSON field names are not returned.
		var propagated struct {
			Model   string `json:"model"`
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(respBody, &propagated); err != nil {
			return fmt.Errorf("invalid custom OpenAI response")
		}
		if strings.Contains(propagated.Model, c.apiKey) {
			return fmt.Errorf("custom OpenAI response contains a credential")
		}
		for _, choice := range propagated.Choices {
			if strings.Contains(choice.Message.Content, c.apiKey) {
				return fmt.Errorf("custom OpenAI response contains a credential")
			}
		}
	}
	if err := json.Unmarshal(respBody, result); err != nil {
		return fmt.Errorf("invalid custom OpenAI response")
	}
	return nil
}
```

- [ ] **Step 4: `setHeaders` — omitir `Authorization` sem chave**

Substituir:

```go
func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	if c.orgID != "" {
		req.Header.Set("OpenAI-Organization", c.orgID)
	}
}
```

por:

```go
func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	if !c.customEndpoint || c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	if c.orgID != "" {
		req.Header.Set("OpenAI-Organization", c.orgID)
	}
}
```

- [ ] **Step 5: Verificar**

Run: `go build ./internal/adapters/ai/openai/`
Expected: PASS.

---

## Phase 3: Adapter provider, repositório com preservação atômica e serviço de bot

> **Execution:** non-blocking — level 3 of the dependency graph. 3 tasks, one subagent each, dispatched as soon as their `Depends on:` tasks are approved and committed.

### Task 17: Adapter OpenAI provider — repassar política somente com `CustomEndpoint`

**Depends on:** [16]

**Files:**
- Modify: `internal/adapters/ai/openai/provider.go`

**Verify:** `go build ./internal/adapters/ai/openai/` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ClientConfig.CustomEndpoint`, `ClientConfig.AllowLocalEndpoints` (Task 16).
- Produces: `ProviderConfig.CustomEndpoint bool` e `ProviderConfig.AllowLocalEndpoints bool`, repassados a `ClientConfig`. Tasks 28, 31, 34 dependem.

- [ ] **Step 1: Adicionar campo em `ProviderConfig`**

Substituir:

```go
// ProviderConfig holds configuration for the OpenAI provider
type ProviderConfig struct {
	APIKey         string
	OrgID          string
	BaseURL        string
	DefaultModel   string
	EmbeddingModel string
	Timeout        time.Duration
	RateLimit      int
}
```

por:

```go
// ProviderConfig holds configuration for the OpenAI provider
type ProviderConfig struct {
	APIKey         string
	OrgID          string
	BaseURL        string
	DefaultModel   string
	EmbeddingModel string
	Timeout        time.Duration
	RateLimit      int
	CustomEndpoint      bool
	AllowLocalEndpoints bool
}
```

- [ ] **Step 2: Repassar em `NewProvider`**

Substituir:

```go
	clientConfig := &ClientConfig{
		APIKey:    config.APIKey,
		OrgID:     config.OrgID,
		BaseURL:   config.BaseURL,
		Timeout:   config.Timeout,
		RateLimit: config.RateLimit,
	}
```

por:

```go
	clientConfig := &ClientConfig{
		APIKey:              config.APIKey,
		OrgID:               config.OrgID,
		BaseURL:             config.BaseURL,
		Timeout:             config.Timeout,
		RateLimit:           config.RateLimit,
		CustomEndpoint:      config.CustomEndpoint,
		AllowLocalEndpoints: config.AllowLocalEndpoints,
	}
```

- [ ] **Step 3: Verificar**

Run: `go build ./internal/adapters/ai/openai/`
Expected: PASS.

### Task 18: Repositório de bot — encryptor opcional e preservação atômica do token

**Depends on:** [15]

**Files:**
- Modify: `internal/infrastructure/database/bot_repo.go`

**Verify:** `go build ./internal/infrastructure/database/` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `prepareBotSecretsForCreate`, `prepareBotSecretsForUpdate`, `restoreBotSecrets` (Task 15); `*crypto.Encryptor` (`pkg/crypto`); `entity.RedactedSecret`.
- Produces: `NewBotRepository(db *PostgresDB, enc *crypto.Encryptor) *BotRepository` (Task 31 e Tasks 21/29 atualizam chamadores). `Create` cifra plaintext; `Update` usa CASE no SQL para remover (`ClearCustomAPIKey`), preservar atomicamente (campo ausente/vazio/redigido) ou substituir o token cifrado; scans restauram o token sem abortar listagem em ciphertext inválido. Sem encryptor, armazenamento permanece como antes.

- [ ] **Step 1: Struct + construtor + import**

Adicionar `"github.com/msgfy/linktor/pkg/crypto"` ao import block e substituir:

```go
// BotRepository implements repository.BotRepository with PostgreSQL
type BotRepository struct {
	db *PostgresDB
}

// NewBotRepository creates a new PostgreSQL bot repository
func NewBotRepository(db *PostgresDB) *BotRepository {
	return &BotRepository{db: db}
}
```

por:

```go
// BotRepository implements repository.BotRepository with PostgreSQL
type BotRepository struct {
	db  *PostgresDB
	enc *crypto.Encryptor // optional; encrypts CustomAPIKey at rest
}

// NewBotRepository creates a new PostgreSQL bot repository.
// enc may be nil, in which case secrets are stored as-is (no encryption).
func NewBotRepository(db *PostgresDB, enc *crypto.Encryptor) *BotRepository {
	return &BotRepository{db: db, enc: enc}
}
```

- [ ] **Step 2: `Create` — cifrar antes de marshalizar**

Em `Create`, substituir:

```go
	config, err := json.Marshal(bot.Config)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal config")
	}
```

por:

```go
	configToSave, err := prepareBotSecretsForCreate(r.enc, bot.Config)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to encrypt bot secrets")
	}

	config, err := json.Marshal(configToSave)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal config")
	}
```

- [ ] **Step 3: `Update` — preservação atômica no SQL**

Em `Update`, substituir o bloco de marshal:

```go
	config, err := json.Marshal(bot.Config)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal config")
	}

	query := `
		UPDATE bots SET
			name = $1,
			type = $2,
			provider = $3,
			model = $4,
			config = $5,
			status = $6,
			channels = $7,
			updated_at = $8
		WHERE id = $9 AND tenant_id = $10
	`

	// tenant_id in the WHERE is defense-in-depth (INV-001): the service already
	// validates ownership via GetByTenantAndID, but scoping the mutation in SQL
	// means a future caller that skips that check still cannot write across
	// tenants. bot.TenantID is the loaded (validated) owner.
	result, err := r.db.Pool.Exec(ctx, query,
		bot.Name,
		string(bot.Type),
		string(bot.Provider),
		bot.Model,
		config,
		string(bot.Status),
		pq.Array(bot.Channels),
		bot.UpdatedAt,
		bot.ID,
		bot.TenantID,
	)
```

por:

```go
	configToSave, preserveToken, clearToken, err := prepareBotSecretsForUpdate(r.enc, bot.Config)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to encrypt bot secrets")
	}

	config, err := json.Marshal(configToSave)
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to marshal config")
	}

	query := `
		UPDATE bots AS b SET
			name = $1,
			type = $2,
			provider = $3,
			model = $4,
			config = CASE
				WHEN $6::boolean THEN ($5::jsonb - 'custom_api_key')
				WHEN $7::boolean THEN CASE
					WHEN COALESCE(b.config, '{}'::jsonb) ? 'custom_api_key'
					THEN ($5::jsonb - 'custom_api_key') || jsonb_build_object('custom_api_key', COALESCE(b.config, '{}'::jsonb) -> 'custom_api_key')
					ELSE ($5::jsonb - 'custom_api_key')
				END
				ELSE $5::jsonb
			END,
			status = $8,
			channels = $9,
			updated_at = $10
		WHERE id = $11 AND tenant_id = $12
			AND (NOT $7::boolean OR
				COALESCE(b.config ->> 'custom_base_url', '') =
				COALESCE($5::jsonb ->> 'custom_base_url', ''))
	`

	// tenant_id in the WHERE is defense-in-depth (INV-001): the service already
	// validates ownership via GetByTenantAndID, but scoping the mutation in SQL
	// means a future caller that skips that check still cannot write across
	// tenants. bot.TenantID is the loaded (validated) owner.
	//
	// $7 preserves the current ciphertext only if the URL still matches.
	// PostgreSQL rechecks the predicate after waiting for a concurrent writer.
	// A new token or explicit tokenless state writes the entire pair together.
	result, err := r.db.Pool.Exec(ctx, query,
		bot.Name,
		string(bot.Type),
		string(bot.Provider),
		bot.Model,
		config,
		clearToken,
		preserveToken,
		string(bot.Status),
		pq.Array(bot.Channels),
		bot.UpdatedAt,
		bot.ID,
		bot.TenantID,
	)
```

Em `Update` (não nos outros métodos), substituir o retorno `RowsAffected() == 0` por este bloco. Uma atualização preservando token que perdeu a corrida para outra URL não pode ser reaplicada sem uma edição fresca.

```go
	if result.RowsAffected() == 0 {
		if preserveToken && bot.Config.CustomBaseURL != "" {
			return errors.New(errors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
		}
		return errors.New(errors.ErrCodeNotFound, "bot not found")
	}
```

- [ ] **Step 4: Scan — decifrar após unmarshal**

Em `scanBot` e em `scanBotFromRows`, substituir (em cada um):

```go
	if err := json.Unmarshal(config, &b.Config); err != nil {
		b.Config = entity.BotConfig{}
	}

	return &b, nil
```

por:

```go
	if err := json.Unmarshal(config, &b.Config); err != nil {
		b.Config = entity.BotConfig{}
	}

	if err := restoreBotSecrets(r.enc, &b.Config); err != nil {
		return nil, err
	}

	return &b, nil
```

- [ ] **Step 5: Verificar**

Run: `go build ./internal/infrastructure/database/`
Expected: PASS.

### Task 19: Serviço de bot — inputs custom/tokenless, validação de provider/URL, vínculo de token, `GetForBot`, `UpdateConfig(+model)`

**Depends on:** [1, 7, 12]

**Files:**
- Modify: `internal/application/service/bot.go`

**Verify:** `go build ./internal/application/service/` — PASS (`go build` não compila `_test.go`; os testes do pacote são ajustados na Task 22).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.AIProviderCustom`, campos custom + `ClearCustomAPIKey`, `entity.RedactedSecret` (Task 1); `egress.NormalizeBaseURL` (Task 7); `(*AIProviderFactory).GetForBot` (existente; ramo custom na Task 12); `errors.ErrCodeBadRequest` (`pkg/errors`).
- Produces: `CreateBotInput`/`UpdateBotInput` com campos custom e `UpdateBotInput.Tokenless`; normalização e vínculo URL/token (`custom_base_url` mudou sem token novo e sem `tokenless` → 400; `tokenless` + token novo → 400; `tokenless` limpa token; vazio/redigido preserva marcando `RedactedSecret` para o repo); `UpdateConfig(ctx, botID string, config entity.BotConfig, model *string) error`; `UpdateConfigForTenant(ctx, tenantID, botID string, config entity.BotConfig, model *string) error`; `GetForBot` em `processAIMessage`/`TestBot`; `EscalateReason` genérico somente para custom.

- [ ] **Step 1: Imports**

Adicionar `"github.com/msgfy/linktor/internal/egress"` ao import block de `internal/application/service/bot.go`.

- [ ] **Step 2: `CreateBotInput` e `UpdateBotInput`**

Substituir as structs:

```go
// CreateBotInput represents input for creating a bot
type CreateBotInput struct {
	TenantID     string
	Name         string
	Type         entity.BotType
	Provider     entity.AIProviderType
	Model        string
	SystemPrompt string
	Temperature  float64
	MaxTokens    int
}
```

por:

```go
// CreateBotInput represents input for creating a bot
type CreateBotInput struct {
	TenantID     string
	Name         string
	Type         entity.BotType
	Provider     entity.AIProviderType
	Model        string
	SystemPrompt string
	Temperature  float64
	MaxTokens    int
	// Custom provider (provider "custom")
	CustomModelAlias string // user-given alias
	CustomBaseURL    string // OpenAI-compatible base URL
	CustomAPIKey     string // optional bearer token
}
```

E:

```go
// UpdateBotInput represents input for updating a bot
type UpdateBotInput struct {
	Name            *string
	Model           *string
	SystemPrompt    *string
	Temperature     *float64
	MaxTokens       *int
	WelcomeMessage  *string
	FallbackMessage *string
}
```

por:

```go
// UpdateBotInput represents input for updating a bot
type UpdateBotInput struct {
	Name            *string
	Model           *string
	SystemPrompt    *string
	Temperature     *float64
	MaxTokens       *int
	WelcomeMessage  *string
	FallbackMessage *string
	Provider        *entity.AIProviderType
	CustomModelAlias *string
	CustomBaseURL   *string
	// CustomAPIKey: empty or entity.RedactedSecret preserves the stored token;
	// any other value replaces it.
	CustomAPIKey *string
	// Tokenless explicitly configures the custom endpoint without a token,
	// removing any stored token. Mutually exclusive with a new CustomAPIKey.
	Tokenless bool
}
```

- [ ] **Step 3: `Create` — validação de provider + campos custom + normalização**

Em `Create`, substituir o início:

```go
func (s *BotServiceImpl) Create(ctx context.Context, input *CreateBotInput) (*entity.Bot, error) {
	bot := entity.NewBot(input.TenantID, input.Name, input.Type, input.Provider, input.Model)
	bot.ID = uuid.New().String()
```

por:

```go
func (s *BotServiceImpl) Create(ctx context.Context, input *CreateBotInput) (*entity.Bot, error) {
	if err := validateProvider(input.Provider); err != nil {
		return nil, err
	}
	bot := entity.NewBot(input.TenantID, input.Name, input.Type, input.Provider, input.Model)
	bot.ID = uuid.New().String()
```

Em `Create`, logo após o bloco `if input.MaxTokens > 0 { ... }` e antes de `if err := s.botRepo.Create(ctx, bot); err != nil {`, inserir:

```go
	// Custom (OpenAI-compatible) provider config
	bot.Config.CustomModelAlias = input.CustomModelAlias
	bot.Config.CustomBaseURL = input.CustomBaseURL
	bot.Config.CustomAPIKey = input.CustomAPIKey

	if err := normalizeCustomConfig(bot); err != nil {
		return nil, err
	}
	if err := validateCustomBotConfig(bot); err != nil {
		return nil, err
	}
```

- [ ] **Step 4: `Update` — provider validado, URL/token vinculados e preservação**

Substituir o corpo de `Update`:

```go
// Update updates a bot
func (s *BotServiceImpl) Update(ctx context.Context, id string, input *UpdateBotInput) (*entity.Bot, error) {
	bot, err := s.botRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if input.Name != nil {
		bot.Name = *input.Name
	}
	if input.Model != nil {
		bot.Model = *input.Model
	}
	if input.SystemPrompt != nil {
		bot.Config.SystemPrompt = *input.SystemPrompt
	}
	if input.Temperature != nil {
		bot.Config.Temperature = *input.Temperature
	}
	if input.MaxTokens != nil {
		bot.Config.MaxTokens = *input.MaxTokens
	}
	if input.WelcomeMessage != nil {
		bot.Config.WelcomeMessage = input.WelcomeMessage
	}
	if input.FallbackMessage != nil {
		bot.Config.FallbackMessage = *input.FallbackMessage
	}

	bot.UpdatedAt = time.Now()

	if err := s.botRepo.Update(ctx, bot); err != nil {
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "failed to update bot")
	}

	return bot, nil
}
```

por:

```go
// Update updates a bot
func (s *BotServiceImpl) Update(ctx context.Context, id string, input *UpdateBotInput) (*entity.Bot, error) {
	loaded, err := s.botRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	// Copy so the repository can atomically preserve the stored token while
	// the previously loaded value stays available for comparison/redaction.
	bot := *loaded
	oldBaseURL := normalizedBaseURLOrEmpty(bot.Config.CustomBaseURL)
	oldToken := bot.Config.CustomAPIKey

	if input.Name != nil {
		bot.Name = *input.Name
	}
	if input.Model != nil {
		bot.Model = *input.Model
	}
	if input.SystemPrompt != nil {
		bot.Config.SystemPrompt = *input.SystemPrompt
	}
	if input.Temperature != nil {
		bot.Config.Temperature = *input.Temperature
	}
	if input.MaxTokens != nil {
		bot.Config.MaxTokens = *input.MaxTokens
	}
	if input.WelcomeMessage != nil {
		bot.Config.WelcomeMessage = input.WelcomeMessage
	}
	if input.FallbackMessage != nil {
		bot.Config.FallbackMessage = *input.FallbackMessage
	}
	if input.Provider != nil {
		if err := validateProvider(*input.Provider); err != nil {
			return nil, err
		}
		bot.Provider = *input.Provider
	}
	if input.CustomModelAlias != nil {
		bot.Config.CustomModelAlias = *input.CustomModelAlias
	}
	if input.CustomBaseURL != nil {
		bot.Config.CustomBaseURL = *input.CustomBaseURL
	}

	newKey := ""
	if input.CustomAPIKey != nil && *input.CustomAPIKey != "" && *input.CustomAPIKey != entity.RedactedSecret {
		newKey = *input.CustomAPIKey
	}

	if err := normalizeCustomConfig(&bot); err != nil {
		return nil, err
	}
	if err := applyCustomToken(&bot, oldBaseURL, oldToken, newKey, input.Tokenless); err != nil {
		return nil, err
	}
	if err := validateCustomBotConfig(&bot); err != nil {
		return nil, err
	}

	bot.UpdatedAt = time.Now()

	if err := s.botRepo.Update(ctx, &bot); err != nil {
		return nil, err
	}

	return &bot, nil
}
```

- [ ] **Step 5: `AddEscalationRule` — nunca gravar credencial carregada como nova**

Em `AddEscalationRule`, substituir `bot.AddEscalationRule(rule)` e `return s.botRepo.Update(ctx, bot)` por:

```go
	updated := *bot
	updated.Config.CustomAPIKey = ""
	updated.AddEscalationRule(rule)
	return s.botRepo.Update(ctx, &updated)
```

O repositório preserva o token atual apenas com a mesma URL. Se uma edição concorrente moveu o endpoint, a operação recusa o snapshot.

- [ ] **Step 6: `UpdateConfig`/`UpdateConfigForTenant` — parâmetro `model`, token vinculado e validação**

Substituir:

```go
// UpdateConfig updates bot configuration
func (s *BotServiceImpl) UpdateConfig(ctx context.Context, botID string, config entity.BotConfig) error {
	bot, err := s.botRepo.FindByID(ctx, botID)
	if err != nil {
		return err
	}

	bot.Config = config
	bot.UpdatedAt = time.Now()
	return s.botRepo.Update(ctx, bot)
}
```

por:

```go
// UpdateConfig updates bot configuration. model, when non-nil, replaces the
// bot's model. The incoming config must not carry the stored token on a blank
// edit: empty/redacted keeps the stored value atomically in the repository.
func (s *BotServiceImpl) UpdateConfig(ctx context.Context, botID string, config entity.BotConfig, model *string) error {
	loaded, err := s.botRepo.FindByID(ctx, botID)
	if err != nil {
		return err
	}
	bot := *loaded
	oldBaseURL := normalizedBaseURLOrEmpty(bot.Config.CustomBaseURL)
	oldToken := bot.Config.CustomAPIKey

	newKey := ""
	if config.CustomAPIKey != "" && config.CustomAPIKey != entity.RedactedSecret {
		newKey = config.CustomAPIKey
	}
	tokenless := config.ClearCustomAPIKey
	config.ClearCustomAPIKey = false

	bot.Config = config
	if model != nil {
		bot.Model = *model
	}
	if err := normalizeCustomConfig(&bot); err != nil {
		return err
	}
	if err := applyCustomToken(&bot, oldBaseURL, oldToken, newKey, tokenless); err != nil {
		return err
	}
	if err := validateCustomBotConfig(&bot); err != nil {
		return err
	}
	bot.UpdatedAt = time.Now()
	return s.botRepo.Update(ctx, &bot)
}
```

E substituir:

```go
// UpdateConfigForTenant updates a bot's config only if it belongs to the tenant.
func (s *BotServiceImpl) UpdateConfigForTenant(ctx context.Context, tenantID, botID string, config entity.BotConfig) error {
	if _, err := s.GetByTenantAndID(ctx, tenantID, botID); err != nil {
		return err
	}
	return s.UpdateConfig(ctx, botID, config)
}
```

por:

```go
// UpdateConfigForTenant updates a bot's config only if it belongs to the tenant.
func (s *BotServiceImpl) UpdateConfigForTenant(ctx context.Context, tenantID, botID string, config entity.BotConfig, model *string) error {
	if _, err := s.GetByTenantAndID(ctx, tenantID, botID); err != nil {
		return err
	}
	return s.UpdateConfig(ctx, botID, config, model)
}
```

- [ ] **Step 7: `GetForBot` nos usos que resolvem provider a partir do bot + razão sanitizada**

No arquivo, o trecho abaixo aparece duas vezes (em `processAIMessage` e em `TestBot`) — substituir **ambas** as ocorrências:

```go
	// Get AI provider
	provider, err := s.aiFactory.Get(bot.Provider)
```

por:

```go
	// Get AI provider (custom bots resolve to their own endpoint)
	provider, err := s.aiFactory.GetForBot(bot)
```

Em `processAIMessage`, inserir após `// Use fallback message`:

```go
		reason := "AI generation failed"
		if bot.Provider != entity.AIProviderCustom {
			reason += ": " + err.Error()
		}
```

Substituir:

```go
			EscalateReason: "AI generation failed: " + err.Error(),
```

por:

```go
			EscalateReason: reason,
```

- [ ] **Step 8: Helpers de validação e vínculo do token**

Adicionar ao final do arquivo (após `formatEscalationReason`):

```go
func normalizedBaseURLOrEmpty(raw string) string {
	normalized, err := egress.NormalizeBaseURL(raw)
	if err != nil {
		return ""
	}
	return normalized
}

// normalizeCustomConfig validates and canonicalizes the custom base URL so
// stored URLs and destination comparisons always use the same form.
func normalizeCustomConfig(bot *entity.Bot) error {
	if bot.Provider != entity.AIProviderCustom || bot.Config.CustomBaseURL == "" {
		return nil
	}
	normalized, err := egress.NormalizeBaseURL(bot.Config.CustomBaseURL)
	if err != nil {
		return errors.New(errors.ErrCodeBadRequest, "invalid custom_base_url: "+err.Error())
	}
	bot.Config.CustomBaseURL = normalized
	return nil
}

// applyCustomToken enforces the token/destination binding. A changed endpoint
// cannot reuse a stored credential: the caller must provide a new key or
// explicitly configure a tokenless endpoint. Blank/redacted edits on the same
// destination preserve the stored token atomically in the repository; when the
// stored token was non-empty the in-memory marker is set to RedactedSecret so
// responses remain redacted.
func applyCustomToken(bot *entity.Bot, oldBaseURL, oldToken, newKey string, tokenless bool) error {
	newBaseURL := normalizedBaseURLOrEmpty(bot.Config.CustomBaseURL)
	destinationChanged := oldBaseURL != newBaseURL

	if tokenless && newKey != "" {
		return errors.New(errors.ErrCodeBadRequest, "custom_api_key and tokenless are mutually exclusive")
	}
	if destinationChanged && newKey == "" && !tokenless {
		return errors.New(errors.ErrCodeBadRequest, "custom_base_url changed: provide a new custom_api_key or set tokenless")
	}

	switch {
	case tokenless:
		bot.Config.CustomAPIKey = ""
		bot.Config.ClearCustomAPIKey = true
	case newKey != "":
		bot.Config.CustomAPIKey = newKey
		bot.Config.ClearCustomAPIKey = false
	default:
		bot.Config.ClearCustomAPIKey = false
		if oldToken == "" {
			bot.Config.CustomAPIKey = ""
		} else {
			bot.Config.CustomAPIKey = entity.RedactedSecret
		}
	}
	return nil
}

func validateProvider(provider entity.AIProviderType) error {
	switch provider {
	case entity.AIProviderOpenAI, entity.AIProviderAnthropic, entity.AIProviderOllama, entity.AIProviderCustom:
		return nil
	default:
		return errors.New(errors.ErrCodeBadRequest, "unsupported provider: "+string(provider))
	}
}

// validateCustomBotConfig enforces the custom-provider requirements: valid
// base URL, non-empty alias and non-empty model. The token stays optional.
func validateCustomBotConfig(bot *entity.Bot) error {
	if bot.Provider != entity.AIProviderCustom {
		return nil
	}
	if bot.Config.CustomModelAlias == "" {
		return errors.New(errors.ErrCodeBadRequest, "custom_model_alias is required when provider is custom")
	}
	if bot.Config.CustomBaseURL == "" {
		return errors.New(errors.ErrCodeBadRequest, "custom_base_url is required when provider is custom")
	}
	if _, err := egress.NormalizeBaseURL(bot.Config.CustomBaseURL); err != nil {
		return errors.New(errors.ErrCodeBadRequest, "invalid custom_base_url: "+err.Error())
	}
	if bot.Model == "" {
		return errors.New(errors.ErrCodeBadRequest, "model is required when provider is custom")
	}
	return nil
}
```

- [ ] **Step 9: Verificar**

Run: `go build ./internal/application/service/`
Expected: PASS.

---

## Phase 4: Testes existentes ajustados, testes de serviço e usecase

> **Execution:** non-blocking — level 4 of the dependency graph. 4 tasks, one subagent each, dispatched as soon as their `Depends on:` tasks are approved and committed.

### Task 20: Regressão do transporte OpenAI global e leitura do modelo no request

**Depends on:** [17]

**Files:**
- Modify: `internal/adapters/ai/openai/client_test.go`

**Verify:** `go test ./internal/adapters/ai/openai/ -run "TestClient_|TestNewClient|TestProvider_" -v` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewProvider(*ProviderConfig)` (Task 17), `ChatCompletionRequest` (existente).
- Produces: `requireRequestModel(t *testing.T, r *http.Request, want string)` para o teste HTTP da Task 28.

- [ ] **Step 1: Manter os testes existentes e adicionar regressão/helper**

Adicionar ao fim de `client_test.go` (os imports já existem):

```go
func TestNewClient_GlobalProviderUsesDefaultTransport(t *testing.T) {
	p := NewProvider(&ProviderConfig{APIKey: "sk-test"})
	require.Nil(t, p.client.httpClient.Transport, "default transport preserves ProxyFromEnvironment")
}

func requireRequestModel(t *testing.T, r *http.Request, want string) {
	t.Helper()
	var body ChatCompletionRequest
	if assert.NoError(t, json.NewDecoder(r.Body).Decode(&body)) {
		assert.Equal(t, want, body.Model)
	}
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/adapters/ai/openai/ -run "TestClient_|TestNewClient|TestProvider_" -v`
Expected: PASS.

### Task 21: Atualizar teste de construtor — `database/database_test.go`

**Depends on:** [18]

**Files:**
- Modify: `internal/infrastructure/database/database_test.go`

**Verify:** `go test ./internal/infrastructure/database/ -run TestNewBotRepository_NilDB -v` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewBotRepository(db *PostgresDB, enc *crypto.Encryptor)` (Task 18).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Ajustar a chamada**

Substituir:

```go
func TestNewBotRepository_NilDB(t *testing.T) {
	repo := NewBotRepository(nil)
	assert.NotNil(t, repo)
}
```

por:

```go
func TestNewBotRepository_NilDB(t *testing.T) {
	repo := NewBotRepository(nil, nil)
	assert.NotNil(t, repo)
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/infrastructure/database/ -run TestNewBotRepository_NilDB -v`
Expected: PASS.

### Task 22: Testes de serviço — provider, validação custom, URL/token binding e `UpdateConfig(+model)`

**Depends on:** [18, 19]

**Files:**
- Modify: `internal/application/service/bot_test.go`

**Verify:** `go test ./internal/application/service/ -v` — PASS (pacote inteiro; mock de Update emula a preservação atômica do repositório).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: semântica de preservação/conflict do repositório (Task 18); `CreateBotInput`/`UpdateBotInput` custom/tokenless, `UpdateConfig(ctx, botID, config, model *string)`, `UpdateConfigForTenant(..., model *string)`, validações (Task 19); `apperrors.IsValidation` (existente, cobre `ErrCodeBadRequest`).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Fazer o mock de Update emular a preservação do repositório**

Substituir `MockBotRepository.Update`:

```go
func (m *MockBotRepository) Update(ctx context.Context, bot *entity.Bot) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	m.Bots[bot.ID] = bot
	return nil
}
```

por:

```go
func (m *MockBotRepository) Update(ctx context.Context, bot *entity.Bot) error {
	if m.ReturnError != nil {
		return m.ReturnError
	}
	out := *bot
	if existing, ok := m.Bots[bot.ID]; ok && !out.Config.ClearCustomAPIKey &&
		(out.Config.CustomAPIKey == "" || out.Config.CustomAPIKey == entity.RedactedSecret) {
		if out.Config.CustomBaseURL != existing.Config.CustomBaseURL {
			if out.Config.CustomBaseURL == "" {
				return apperrors.New(apperrors.ErrCodeNotFound, "bot not found")
			}
			return apperrors.New(apperrors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
		}
		out.Config.CustomAPIKey = existing.Config.CustomAPIKey
	}
	out.Config.ClearCustomAPIKey = false
	m.Bots[bot.ID] = &out
	return nil
}
```

- [ ] **Step 2: Ajustar a chamada existente quebrada pela mudança de assinatura**

Em `TestBotForTenantWrappers_DenyCrossTenantAccess`, substituir:

```go
	// UpdateConfig
	if err := svc.UpdateConfigForTenant(ctx, "tenant-a", "bot-b", entity.BotConfig{}); !apperrors.IsNotFound(err) {
```

por:

```go
	// UpdateConfig
	if err := svc.UpdateConfigForTenant(ctx, "tenant-a", "bot-b", entity.BotConfig{}, nil); !apperrors.IsNotFound(err) {
```

- [ ] **Step 3: Testes novos** (adicionar ao final do arquivo)

```go
// ============================================================================
// Tests: Custom provider (OpenAI-compatible)
// ============================================================================

func TestBotService_Create_CustomValidationAndNormalization(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name  string
		input *CreateBotInput
	}{
		{
			name: "missing alias",
			input: &CreateBotInput{
				TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
				Provider: entity.AIProviderCustom, Model: "modelo-1",
				CustomBaseURL: "https://api.exemplo.com/v1",
			},
		},
		{
			name: "invalid base URL",
			input: &CreateBotInput{
				TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
				Provider: entity.AIProviderCustom, Model: "modelo-1",
				CustomModelAlias: "meu endpoint", CustomBaseURL: "ftp://invalid",
			},
		},
		{
			name: "base URL with query",
			input: &CreateBotInput{
				TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
				Provider: entity.AIProviderCustom, Model: "modelo-1",
				CustomModelAlias: "meu endpoint", CustomBaseURL: "https://api.exemplo.com/v1?x=1",
			},
		},
		{
			name: "base URL with fragment",
			input: &CreateBotInput{
				TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
				Provider: entity.AIProviderCustom, Model: "modelo-1",
				CustomModelAlias: "meu endpoint", CustomBaseURL: "https://api.exemplo.com/v1#frag",
			},
		},
		{
			name: "base URL with embedded credentials",
			input: &CreateBotInput{
				TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
				Provider: entity.AIProviderCustom, Model: "modelo-1",
				CustomModelAlias: "meu endpoint", CustomBaseURL: "https://user:pass@api.exemplo.com/v1",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			botRepo := NewMockBotRepository()
			svc := newTestBotService(botRepo, nil, nil)
			if _, err := svc.Create(ctx, tc.input); !apperrors.IsValidation(err) {
				t.Fatalf("expected validation error, got %v", err)
			}
		})
	}

	// Complete custom bot: URL normalized (trailing slash stripped) and token stored.
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, nil)
	bot, err := svc.Create(ctx, &CreateBotInput{
		TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
		Provider: entity.AIProviderCustom, Model: "modelo-1",
		CustomModelAlias: "meu endpoint", CustomBaseURL: "https://api.exemplo.com/v1/",
		CustomAPIKey: "sk-1",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if bot.Config.CustomBaseURL != "https://api.exemplo.com/v1" {
		t.Fatalf("base URL not normalized: %q", bot.Config.CustomBaseURL)
	}
	if bot.Config.CustomModelAlias != "meu endpoint" || bot.Config.CustomAPIKey != "sk-1" {
		t.Fatalf("custom config not stored: %+v", bot.Config)
	}
}

func TestBotService_Create_RejectsUnsupportedProvider(t *testing.T) {
	ctx := context.Background()
	for _, provider := range []entity.AIProviderType{"", "garbage"} {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		_, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "Bot", Type: entity.BotTypeAI,
			Provider: provider, Model: "gpt-4",
		})
		if !apperrors.IsValidation(err) {
			t.Fatalf("provider %q: expected validation error, got %v", provider, err)
		}
		if len(botRepo.Bots) != 0 {
			t.Fatalf("provider %q: bot must not be persisted", provider)
		}
	}
}

func TestBotService_Update_UnsupportedProviderRejected(t *testing.T) {
	botRepo := NewMockBotRepository()
	bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot
	svc := newTestBotService(botRepo, nil, nil)

	for _, provider := range []entity.AIProviderType{"", "unknown"} {
		p := provider
		if _, err := svc.Update(context.Background(), "bot-1", &UpdateBotInput{Provider: &p}); !apperrors.IsValidation(err) {
			t.Fatalf("provider %q: expected validation error, got %v", provider, err)
		}
		if botRepo.Bots["bot-1"].Provider != entity.AIProviderOpenAI {
			t.Fatalf("provider %q must not persist", provider)
		}
	}
}

func TestBotService_Update_CustomTokenBinding(t *testing.T) {
	ctx := context.Background()
	newCustomBot := func() (*MockBotRepository, *BotServiceImpl) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomModelAlias = "meu"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIKey = "sk-stored"
		botRepo.Bots["bot-1"] = bot
		return botRepo, svc
	}

	t.Run("same destination empty token preserves", func(t *testing.T) {
		botRepo, svc := newCustomBot()
		empty := ""
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIKey: &empty}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-stored" {
			t.Fatalf("empty token should preserve stored value, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})

	t.Run("same destination redacted preserves", func(t *testing.T) {
		botRepo, svc := newCustomBot()
		redacted := entity.RedactedSecret
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIKey: &redacted}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-stored" {
			t.Fatalf("redacted token should preserve stored value, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})

	t.Run("new token replaces", func(t *testing.T) {
		botRepo, svc := newCustomBot()
		newKey := "sk-new"
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIKey: &newKey}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-new" {
			t.Fatalf("new token should replace stored value, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})

	t.Run("destination change with blank token rejected", func(t *testing.T) {
		botRepo, svc := newCustomBot()
		newURL := "https://outro.exemplo.com/v1"
		_, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomBaseURL: &newURL})
		if !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error for changed destination without credential, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomBaseURL != "https://api.exemplo.com/v1" {
			t.Fatal("rejected update must not change stored base URL")
		}
	})

	t.Run("destination change with new token succeeds", func(t *testing.T) {
		botRepo, svc := newCustomBot()
		newURL := "https://outro.exemplo.com/v1/"
		newKey := "sk-dest"
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomBaseURL: &newURL, CustomAPIKey: &newKey}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomBaseURL != "https://outro.exemplo.com/v1" {
			t.Fatalf("new URL not normalized: %q", botRepo.Bots["bot-1"].Config.CustomBaseURL)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-dest" {
			t.Fatalf("new token not stored: %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})

	t.Run("destination change with tokenless clears token", func(t *testing.T) {
		botRepo, svc := newCustomBot()
		newURL := "https://outro.exemplo.com/v1"
		if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomBaseURL: &newURL, Tokenless: true}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "" {
			t.Fatalf("tokenless should clear stored token, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})

	t.Run("tokenless with new key rejected", func(t *testing.T) {
		_, svc := newCustomBot()
		newKey := "sk-both"
		_, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIKey: &newKey, Tokenless: true})
		if !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error for conflicting token/tokenless, got %v", err)
		}
	})
}

func TestBotService_Update_ProviderSwitchToCustomValidated(t *testing.T) {
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, nil)
	ctx := context.Background()

	bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot

	custom := entity.AIProviderCustom
	if _, err := svc.Update(ctx, "bot-1", &UpdateBotInput{Provider: &custom}); !apperrors.IsValidation(err) {
		t.Fatalf("expected validation error when switching to custom without custom config, got %v", err)
	}

	baseURL := "https://api.exemplo.com/v1/"
	alias := "meu endpoint"
	updated, err := svc.Update(ctx, "bot-1", &UpdateBotInput{
		Provider:         &custom,
		CustomBaseURL:    &baseURL,
		CustomModelAlias: &alias,
		Tokenless:        true,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if updated.Provider != entity.AIProviderCustom {
		t.Fatalf("provider not switched: %q", updated.Provider)
	}
	if updated.Config.CustomBaseURL != "https://api.exemplo.com/v1" {
		t.Fatalf("base URL not normalized: %q", updated.Config.CustomBaseURL)
	}
}

func TestBotService_UpdateConfig_CustomValidationAndModel(t *testing.T) {
	botRepo := NewMockBotRepository()
	svc := newTestBotService(botRepo, nil, nil)
	ctx := context.Background()

	bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
	bot.ID = "bot-1"
	bot.Config.CustomModelAlias = "meu"
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIKey = "sk-stored"
	botRepo.Bots["bot-1"] = bot

	t.Run("model updates and empty token preserves", func(t *testing.T) {
		newModel := "modelo-2"
		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIKey = ""
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, &newModel); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Model != "modelo-2" {
			t.Fatalf("model not updated, got %q", botRepo.Bots["bot-1"].Model)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-stored" {
			t.Fatalf("empty token should preserve stored token, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})

	t.Run("redacted token preserves", func(t *testing.T) {
		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIKey = entity.RedactedSecret
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "sk-stored" {
			t.Fatalf("redacted token should preserve stored token, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})

	t.Run("destination change with blank token rejected", func(t *testing.T) {
		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIKey = ""
		cfg.CustomBaseURL = "https://outro.exemplo.com/v1"
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error for changed destination, got %v", err)
		}
	})

	t.Run("clearing base URL rejected", func(t *testing.T) {
		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomBaseURL = ""
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); !apperrors.IsValidation(err) {
			t.Fatalf("expected validation error for empty base URL, got %v", err)
		}
	})

	t.Run("tokenless clears stored token", func(t *testing.T) {
		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIKey = ""
		cfg.ClearCustomAPIKey = true
		if err := svc.UpdateConfig(ctx, "bot-1", cfg, nil); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if botRepo.Bots["bot-1"].Config.CustomAPIKey != "" {
			t.Fatalf("tokenless should clear token, got %q", botRepo.Bots["bot-1"].Config.CustomAPIKey)
		}
	})
}
```

- [ ] **Step 4: Verificar**

Run: `go test ./internal/application/service/ -v`
Expected: PASS (todos os testes do pacote, inclusive os novos e o ajuste do Step 2).

### Task 23: Usecase — escopo da inferência, `GetForBot` e erro custom sanitizado

**Depends on:** [12, 19]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response.go`

**Verify:** `go test ./internal/application/usecase/ -count=1` — PASS; a Task 24 acrescenta a regressão de isolamento.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `(*AIProviderFactory).GetForBot(bot *entity.Bot) (AIProvider, error)` (Task 12/19).
- Produces: `NewGenerateAIResponseUseCase(aiFactory, botRepo, aiResponseRepo, contextService, knowledgeService, producer, channelRepo, conversationRepo)` com os seis parâmetros existentes e dois novos no final (Tasks 24/31).

- [ ] **Step 1: Injetar repositórios e validar antes de usar as credenciais/histórico**

Adicionar estes dois campos em `GenerateAIResponseUseCase`:

```go
	channelRepo      repository.ChannelRepository
	conversationRepo repository.ConversationRepository
```

Adicionar ao fim dos parâmetros do construtor (depois de `producer`):

```go
	channelRepo repository.ChannelRepository,
	conversationRepo repository.ConversationRepository,
```

Inicializar os campos no literal retornado:

```go
		channelRepo:      channelRepo,
		conversationRepo: conversationRepo,
```

Em `Execute`, logo antes de `// Get bot if not provided`, inserir:

```go
	if input.TenantID == "" || input.ChannelID == "" || input.ConversationID == "" {
		return nil, errors.New(errors.ErrCodeBadRequest, "tenant, channel and conversation are required")
	}
	channel, err := uc.channelRepo.FindByID(ctx, input.ChannelID)
	if err != nil || channel == nil || channel.TenantID != input.TenantID {
		return nil, errors.New(errors.ErrCodeNotFound, "channel not found")
	}
	conversation, err := uc.conversationRepo.FindByID(ctx, input.ConversationID)
	if err != nil || conversation == nil || conversation.TenantID != input.TenantID ||
		conversation.ChannelID != input.ChannelID {
		return nil, errors.New(errors.ErrCodeNotFound, "conversation not found")
	}
```

Logo antes de `if !bot.IsActive()`, inserir:

```go
	if bot == nil || bot.TenantID != input.TenantID || !bot.HasChannel(input.ChannelID) {
		return nil, errors.New(errors.ErrCodeNotFound, "no bot found for channel")
	}
```

No bloco `bot == nil`, substituir `return nil, errors.Wrap(err, errors.ErrCodeNotFound, "no bot found for channel")` por:

```go
			return nil, errors.New(errors.ErrCodeNotFound, "no bot found for channel")
```

- [ ] **Step 2: Trocar a resolução do provider e sanitizar somente a razão custom**

Em `Execute`, substituir:

```go
	// Get AI provider
	provider, err := uc.aiFactory.Get(bot.Provider)
```

por:

```go
	// Get AI provider (custom bots resolve to their own endpoint)
	provider, err := uc.aiFactory.GetForBot(bot)
```

E substituir:

```go
		output.EscalateReason = "AI generation failed: " + err.Error()
```

por:

```go
		output.EscalateReason = "AI generation failed"
		if bot.Provider != entity.AIProviderCustom {
			output.EscalateReason += ": " + err.Error()
		}
```

- [ ] **Step 3: Verificar**

Run: `go test ./internal/application/usecase/ -count=1`
Expected: PASS.

---

## Phase 5: Testes de inferência, secrets, factory e handler

> **Execution:** non-blocking — level 5 of the dependency graph. 5 tasks, one subagent each, dispatched as soon as their `Depends on:` tasks are approved and committed.

### Task 24: Testar isolamento no usecase de `/ai/generate-response`

**Depends on:** [23]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_scope_test.go`

**Verify:** `go test ./internal/application/usecase/ -count=1 -run '^TestGenerateAIResponseRejectsOutOfScope$' -v` — PASS, cinco subtests.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `usecase.NewGenerateAIResponseUseCase` (Task 23), `service.SetCustomProviderBuilder` (Task 12), `pkg/errors.AppError` existente. O handler `internal/api/handlers/ai.go` já usa o tenant autenticado e propaga `AppError` via `RespondError`; o teste cobre o ponto de autorização comum à API e ao consumidor.
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Escrever o teste de escopo** (arquivo completo)

```go
package usecase_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/require"
)

type scopeBots struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r scopeBots) FindByChannel(context.Context, string) (*entity.Bot, error) {
	return r.bot, nil
}

type scopeChannels struct {
	repository.ChannelRepository
	channel *entity.Channel
}

func (r scopeChannels) FindByID(context.Context, string) (*entity.Channel, error) {
	return r.channel, nil
}

type scopeConversations struct {
	repository.ConversationRepository
	conversation *entity.Conversation
}

func (r scopeConversations) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conversation, nil
}

func TestGenerateAIResponseRejectsOutOfScope(t *testing.T) {
	for _, tt := range []struct {
		name, botTenant, botChannel, channelTenant, conversationTenant, conversationChannel string
	}{
		{"foreign_bot", "tenant-b", "channel-a", "tenant-a", "tenant-a", "channel-a"},
		{"bot_on_other_channel", "tenant-a", "channel-b", "tenant-a", "tenant-a", "channel-a"},
		{"foreign_channel", "tenant-a", "channel-a", "tenant-b", "tenant-a", "channel-a"},
		{"foreign_conversation", "tenant-a", "channel-a", "tenant-a", "tenant-b", "channel-a"},
		{"conversation_on_other_channel", "tenant-a", "channel-a", "tenant-a", "tenant-a", "channel-b"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const secret = "sk-tenant-private"
			bot := &entity.Bot{
				TenantID: tt.botTenant, Status: entity.BotStatusActive,
				Provider: entity.AIProviderCustom, Channels: []string{tt.botChannel},
				Config: entity.BotConfig{CustomAPIKey: secret},
			}
			factory := service.NewAIProviderFactory()
			service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider {
				t.Fatal("out-of-scope request resolved the custom provider")
				return nil
			})
			t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
			// No context service: attempting to read history also fails this test.
			uc := usecase.NewGenerateAIResponseUseCase(factory, scopeBots{bot: bot}, nil, nil, nil, nil,
				scopeChannels{channel: &entity.Channel{TenantID: tt.channelTenant}},
				scopeConversations{conversation: &entity.Conversation{
					TenantID: tt.conversationTenant, ChannelID: tt.conversationChannel,
				}},
			)
			out, err := uc.Execute(context.Background(), &usecase.GenerateAIResponseInput{
				MessageID: "m", ConversationID: "c", TenantID: "tenant-a", ChannelID: "channel-a", Content: "hello",
			})
			var scoped *apperrors.AppError
			require.ErrorAs(t, err, &scoped)
			require.Equal(t, apperrors.ErrCodeNotFound, scoped.Code)
			require.Equal(t, http.StatusNotFound, scoped.StatusCode)
			require.NotContains(t, err.Error(), secret)
			require.Nil(t, out)
		})
	}
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/application/usecase/ -count=1 -run '^TestGenerateAIResponseRejectsOutOfScope$' -v`
Expected: PASS.

### Task 25: Testes dos helpers de secrets do bot — `database/bot_secrets_test.go`

**Depends on:** [15, 18, 21]

**Files:**
- Create: `internal/infrastructure/database/bot_secrets_test.go`

**Verify:** `go test ./internal/infrastructure/database/ -run "TestBotSecrets" -v` — PASS (sem DB — os helpers não tocam `r.db`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `prepareBotSecretsForCreate`, `prepareBotSecretsForUpdate`, `restoreBotSecrets` (Task 15); `crypto.NewEncryptor`, `crypto.IsEncrypted` (`pkg/crypto`).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Escrever os testes** (arquivo completo)

```go
package database

import (
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newBotSecretsEncryptor(t *testing.T) *crypto.Encryptor {
	t.Helper()
	enc, err := crypto.NewEncryptor("unit-test-encryption-key-0123456789")
	require.NoError(t, err)
	return enc
}

func TestBotSecrets_prepareForCreate_EncryptsPlaintext(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	cfg := entity.BotConfig{
		CustomModelAlias: "meu endpoint",
		CustomBaseURL:    "https://api.exemplo.com/v1",
		CustomAPIKey:     "sk-super-secret",
	}

	saved, err := prepareBotSecretsForCreate(enc, cfg)
	require.NoError(t, err)

	assert.True(t, crypto.IsEncrypted(saved.CustomAPIKey))
	assert.NotContains(t, saved.CustomAPIKey, "sk-super-secret")
	assert.Equal(t, "meu endpoint", saved.CustomModelAlias)
	assert.Equal(t, "https://api.exemplo.com/v1", saved.CustomBaseURL)
	assert.Equal(t, "sk-super-secret", cfg.CustomAPIKey)
}

func TestBotSecrets_prepareForCreate_EncryptsPrefixedPlaintext(t *testing.T) {
	enc := newBotSecretsEncryptor(t)
	plaintext := "enc:v1:not-really-ciphertext"

	saved, err := prepareBotSecretsForCreate(enc, entity.BotConfig{CustomAPIKey: plaintext})
	require.NoError(t, err)

	assert.True(t, crypto.IsEncrypted(saved.CustomAPIKey))
	assert.NotEqual(t, plaintext, saved.CustomAPIKey)

	cfg := entity.BotConfig{CustomAPIKey: saved.CustomAPIKey}
	require.NoError(t, restoreBotSecrets(enc, &cfg))
	assert.Equal(t, plaintext, cfg.CustomAPIKey)
}

func TestBotSecrets_prepareForUpdate_PreservesOnEmptyAndRedacted(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	for _, incoming := range []string{"", entity.RedactedSecret} {
		out, preserve, clear, err := prepareBotSecretsForUpdate(enc, entity.BotConfig{CustomAPIKey: incoming})
		require.NoError(t, err)
		assert.True(t, preserve, "incoming %q should preserve", incoming)
		assert.False(t, clear)
		assert.Empty(t, out.CustomAPIKey)
	}
}

func TestBotSecrets_prepareForUpdate_ClearRemovesKey(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	out, preserve, clear, err := prepareBotSecretsForUpdate(enc, entity.BotConfig{
		CustomAPIKey:      "sk-ignored",
		ClearCustomAPIKey: true,
	})
	require.NoError(t, err)
	assert.False(t, preserve)
	assert.True(t, clear)
	assert.Empty(t, out.CustomAPIKey)
	assert.False(t, out.ClearCustomAPIKey)
}

func TestBotSecrets_prepareForUpdate_EncryptsNewKeyUnconditionally(t *testing.T) {
	enc := newBotSecretsEncryptor(t)
	plaintext := "enc:v1:caller-secret"

	out, preserve, clear, err := prepareBotSecretsForUpdate(enc, entity.BotConfig{CustomAPIKey: plaintext})
	require.NoError(t, err)
	assert.False(t, preserve)
	assert.False(t, clear)
	assert.True(t, crypto.IsEncrypted(out.CustomAPIKey))
	assert.NotEqual(t, plaintext, out.CustomAPIKey)

	cfg := entity.BotConfig{CustomAPIKey: out.CustomAPIKey}
	require.NoError(t, restoreBotSecrets(enc, &cfg))
	assert.Equal(t, plaintext, cfg.CustomAPIKey)
}

func TestBotSecrets_restore_RoundTripAndLegacy(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	saved, err := prepareBotSecretsForCreate(enc, entity.BotConfig{CustomAPIKey: "sk-round-trip"})
	require.NoError(t, err)
	require.NoError(t, restoreBotSecrets(enc, &saved))
	assert.Equal(t, "sk-round-trip", saved.CustomAPIKey)

	legacy := entity.BotConfig{CustomAPIKey: "legacy-plaintext"}
	require.NoError(t, restoreBotSecrets(enc, &legacy))
	assert.Equal(t, "legacy-plaintext", legacy.CustomAPIKey)
}

func TestBotSecrets_restore_CorruptCiphertextClearsWithoutError(t *testing.T) {
	enc := newBotSecretsEncryptor(t)

	cfg := entity.BotConfig{CustomAPIKey: "enc:v1:not-a-valid-ciphertext"}
	require.NoError(t, restoreBotSecrets(enc, &cfg))
	assert.Empty(t, cfg.CustomAPIKey, "undecryptable ciphertext must not be served as a token or abort a listing")
}

func TestBotSecrets_NilEncryptorIsNoOp(t *testing.T) {
	cfg := entity.BotConfig{CustomAPIKey: "sk-plaintext"}

	saved, err := prepareBotSecretsForCreate(nil, cfg)
	require.NoError(t, err)
	assert.Equal(t, "sk-plaintext", saved.CustomAPIKey)

	updated, preserve, clear, err := prepareBotSecretsForUpdate(nil, entity.BotConfig{CustomAPIKey: "sk-new"})
	require.NoError(t, err)
	assert.False(t, preserve)
	assert.False(t, clear)
	assert.Equal(t, "sk-new", updated.CustomAPIKey)

	require.NoError(t, restoreBotSecrets(nil, &saved))
	assert.Equal(t, "sk-plaintext", saved.CustomAPIKey)
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/infrastructure/database/ -run "TestBotSecrets" -v`
Expected: PASS — todos os `TestBotSecrets_*`.

### Task 26: Teste `GetForBot` custom — `service/ai_provider_test.go`

**Depends on:** [12, 22]

**Files:**
- Modify: `internal/application/service/ai_provider_test.go`

**Verify:** `go test ./internal/application/service/ -run TestAIProviderFactory_GetForBot -v` — PASS: `TestAIProviderFactory_GetForBot` (openai, existente) + `TestAIProviderFactory_GetForBot_Custom` (novo).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `SetCustomProviderBuilder`, ramo custom de `GetForBot` (Task 12); `testAIProvider` e `NewAIProviderFactory` (existentes no arquivo).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Escrever o teste** (adicionar após `TestAIProviderFactory_GetForBot` existente)

```go
func TestAIProviderFactory_GetForBot_Custom(t *testing.T) {
	factory := NewAIProviderFactory()
	defer SetCustomProviderBuilder(nil)

	// Without a registered builder the custom branch fails loudly.
	bot := &entity.Bot{
		Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{
			CustomBaseURL: "https://api.exemplo.com/v1",
			CustomAPIKey:  "sk-test",
		},
	}
	SetCustomProviderBuilder(nil)
	if _, err := factory.GetForBot(bot); err == nil {
		t.Fatal("expected error without custom provider builder")
	}

	var gotBot *entity.Bot
	SetCustomProviderBuilder(func(b *entity.Bot) AIProvider {
		gotBot = b
		return &testAIProvider{name: entity.AIProviderCustom, available: true, models: []string{"modelo-1"}}
	})

	provider, err := factory.GetForBot(bot)
	require.NoError(t, err)
	assert.Equal(t, entity.AIProviderCustom, provider.Name())
	assert.Same(t, bot, gotBot)

	// A custom bot without a base URL is rejected.
	_, err = factory.GetForBot(&entity.Bot{Provider: entity.AIProviderCustom})
	require.Error(t, err)
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/application/service/ -run TestAIProviderFactory_GetForBot -v`
Expected: PASS — os dois testes.

### Task 27: Handlers — requests custom/tokenless, `CustomModels` com escopo/egress/sanitização e merge sem copiar token

**Depends on:** [7, 19, 23]

**Files:**
- Modify: `internal/api/handlers/bot.go`

**Verify:** `go test ./internal/api/handlers/ -run TestBotHandler -v` — PASS (testes existentes de handler de bot; os testes novos são Tasks 30 e 32).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `service.CreateBotInput`/`UpdateBotInput` custom/tokenless e `UpdateConfigForTenant(ctx, tenantID, botID, config, model *string)` (Task 19); `egress.NormalizeBaseURL`, `egress.BuildEndpoint`, `egress.NewHTTPClient`, `egress.ReadLimited`, `egress.MaxResponseBytes`, `egress.Policy` (Task 7); `middleware.GrantedScopes`/`HasScope`/`ScopeBotsRead` (existentes); `entity.AIProviderCustom`, `entity.RedactedSecret` (Task 1).
- Produces: `handlers.CreateBotRequest`/`UpdateBotRequest`/`UpdateBotConfigRequest` com campos custom e `Tokenless bool`; `(*BotHandler).CustomModels(c *gin.Context)`; tipos `CustomModelsRequest`/`customModel`; `fetchCustomModels(ctx, policy, baseURL, apiKey)`; `NewBotHandlerWithEgressPolicy(botService, policy)` (usado em `cmd/server/main.go` — Task 31). Tasks 30, 31, 32 dependem.

- [ ] **Step 1: Imports e struct do handler**

Substituir o bloco de imports por:

```go
import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/pkg/errors"
)
```

Substituir struct e construtor:

```go
// BotHandler handles bot endpoints
type BotHandler struct {
	botService *service.BotServiceImpl
}

// NewBotHandler creates a new bot handler
func NewBotHandler(botService *service.BotServiceImpl) *BotHandler {
	return &BotHandler{
		botService: botService,
	}
}
```

por:

```go
// BotHandler handles bot endpoints
type BotHandler struct {
	botService   *service.BotServiceImpl
	egressPolicy egress.Policy
}

// NewBotHandler creates a new bot handler with the default egress policy
// (local/private destinations blocked).
func NewBotHandler(botService *service.BotServiceImpl) *BotHandler {
	return &BotHandler{
		botService: botService,
	}
}

// NewBotHandlerWithEgressPolicy creates a bot handler with the deployment's
// outbound egress policy (used by custom model discovery).
func NewBotHandlerWithEgressPolicy(botService *service.BotServiceImpl, policy egress.Policy) *BotHandler {
	return &BotHandler{
		botService:   botService,
		egressPolicy: policy,
	}
}
```

- [ ] **Step 2: Requests com campos custom**

Substituir `CreateBotRequest`:

```go
// CreateBotRequest represents a create bot request
type CreateBotRequest struct {
	Name         string  `json:"name" binding:"required"`
	Type         string  `json:"type" binding:"required"`     // customer_service, sales, faq
	Provider     string  `json:"provider" binding:"required"` // openai, anthropic, ollama
	Model        string  `json:"model" binding:"required"`
	SystemPrompt string  `json:"system_prompt"`
	Temperature  float64 `json:"temperature"`
	MaxTokens    int     `json:"max_tokens"`
}
```

por:

```go
// CreateBotRequest represents a create bot request
type CreateBotRequest struct {
	Name         string  `json:"name" binding:"required"`
	Type         string  `json:"type" binding:"required"`     // customer_service, sales, faq
	Provider     string  `json:"provider" binding:"required"` // openai, anthropic, ollama, custom
	Model        string  `json:"model" binding:"required"`
	SystemPrompt string  `json:"system_prompt"`
	Temperature  float64 `json:"temperature"`
	MaxTokens    int     `json:"max_tokens"`

	// Custom provider (provider == "custom")
	CustomModelAlias string `json:"custom_model_alias"`
	CustomBaseURL    string `json:"custom_base_url"`
	CustomAPIKey     string `json:"custom_api_key"`
}
```

Substituir `UpdateBotRequest`:

```go
// UpdateBotRequest represents an update bot request
type UpdateBotRequest struct {
	Name            *string  `json:"name"`
	Model           *string  `json:"model"`
	SystemPrompt    *string  `json:"system_prompt"`
	Temperature     *float64 `json:"temperature"`
	MaxTokens       *int     `json:"max_tokens"`
	WelcomeMessage  *string  `json:"welcome_message"`
	FallbackMessage *string  `json:"fallback_message"`
}
```

por:

```go
// UpdateBotRequest represents an update bot request
type UpdateBotRequest struct {
	Name            *string  `json:"name"`
	Model           *string  `json:"model"`
	SystemPrompt    *string  `json:"system_prompt"`
	Temperature     *float64 `json:"temperature"`
	MaxTokens       *int     `json:"max_tokens"`
	WelcomeMessage  *string  `json:"welcome_message"`
	FallbackMessage *string  `json:"fallback_message"`
	Provider        *string  `json:"provider"`

	// Custom provider (provider == "custom")
	CustomModelAlias *string `json:"custom_model_alias"`
	CustomBaseURL    *string `json:"custom_base_url"`
	// CustomAPIKey: empty or "__redacted__" preserves the stored token.
	CustomAPIKey *string `json:"custom_api_key"`
	// Tokenless explicitly configures the endpoint without a token (clears it).
	Tokenless bool `json:"tokenless"`
}
```

Em `UpdateBotConfigRequest`, adicionar ao final (após `KnowledgeBaseID`):

```go
	Model            *string `json:"model"`
	CustomModelAlias *string `json:"custom_model_alias"`
	CustomBaseURL    *string `json:"custom_base_url"`
	// CustomAPIKey: empty or "__redacted__" preserves the stored token.
	CustomAPIKey *string `json:"custom_api_key"`
	// Tokenless explicitly configures the endpoint without a token (clears it).
	Tokenless bool `json:"tokenless"`
```

- [ ] **Step 3: Handler `Create` — repassar campos custom**

Em `Create`, substituir:

```go
	input := &service.CreateBotInput{
		TenantID:     tenantID,
		Name:         req.Name,
		Type:         entity.BotType(req.Type),
		Provider:     entity.AIProviderType(req.Provider),
		Model:        req.Model,
		SystemPrompt: req.SystemPrompt,
		Temperature:  req.Temperature,
		MaxTokens:    req.MaxTokens,
	}
```

por:

```go
	input := &service.CreateBotInput{
		TenantID:         tenantID,
		Name:             req.Name,
		Type:             entity.BotType(req.Type),
		Provider:         entity.AIProviderType(req.Provider),
		Model:            req.Model,
		SystemPrompt:     req.SystemPrompt,
		Temperature:      req.Temperature,
		MaxTokens:        req.MaxTokens,
		CustomModelAlias: req.CustomModelAlias,
		CustomBaseURL:    req.CustomBaseURL,
		CustomAPIKey:     req.CustomAPIKey,
	}
```

- [ ] **Step 4: Handler `Update` — provider + campos custom + tokenless**

Em `Update`, substituir:

```go
	input := &service.UpdateBotInput{
		Name:            req.Name,
		Model:           req.Model,
		SystemPrompt:    req.SystemPrompt,
		Temperature:     req.Temperature,
		MaxTokens:       req.MaxTokens,
		WelcomeMessage:  req.WelcomeMessage,
		FallbackMessage: req.FallbackMessage,
	}
```

por:

```go
	input := &service.UpdateBotInput{
		Name:             req.Name,
		Model:            req.Model,
		SystemPrompt:     req.SystemPrompt,
		Temperature:      req.Temperature,
		MaxTokens:        req.MaxTokens,
		WelcomeMessage:   req.WelcomeMessage,
		FallbackMessage:  req.FallbackMessage,
		CustomModelAlias: req.CustomModelAlias,
		CustomBaseURL:    req.CustomBaseURL,
		CustomAPIKey:     req.CustomAPIKey,
		Tokenless:        req.Tokenless,
	}
	if req.Provider != nil {
		provider := entity.AIProviderType(*req.Provider)
		input.Provider = &provider
	}
```

- [ ] **Step 5: Handler `UpdateConfig` — merge sem copiar token + model/custom/tokenless**

Em `UpdateConfig`, substituir:

```go
	// Update config fields
	config := bot.Config
	if req.SystemPrompt != nil {
```

por:

```go
	// Update config fields
	config := bot.Config
	// Never carry the decrypted stored token into the write: absent/empty/
	// redacted keeps it atomically in the repository; a new value or tokenless
	// is applied below.
	config.CustomAPIKey = ""
	config.ClearCustomAPIKey = false
	var model *string
	if req.SystemPrompt != nil {
```

E substituir (antes da chamada do serviço):

```go
	if req.KnowledgeBaseID != nil {
		config.KnowledgeBaseID = req.KnowledgeBaseID
	}

	if err := h.botService.UpdateConfigForTenant(c.Request.Context(), tenantID, id, config); err != nil {
```

por:

```go
	if req.KnowledgeBaseID != nil {
		config.KnowledgeBaseID = req.KnowledgeBaseID
	}
	if req.Model != nil {
		model = req.Model
	}
	if req.CustomModelAlias != nil {
		config.CustomModelAlias = *req.CustomModelAlias
	}
	if req.CustomBaseURL != nil {
		config.CustomBaseURL = *req.CustomBaseURL
	}
	// Empty or redacted token preserves the stored one (repo preserves
	// atomically); only a real value replaces it.
	if req.CustomAPIKey != nil && *req.CustomAPIKey != "" && *req.CustomAPIKey != entity.RedactedSecret {
		config.CustomAPIKey = *req.CustomAPIKey
	}
	if req.Tokenless {
		config.ClearCustomAPIKey = true
	}

	if err := h.botService.UpdateConfigForTenant(c.Request.Context(), tenantID, id, config, model); err != nil {
```

- [ ] **Step 6: Endpoint `CustomModels` + `fetchCustomModels`**

Adicionar ao final de `internal/api/handlers/bot.go` (antes de `RespondPaginated`):

```go
// CustomModelsRequest represents a request to list models from a custom
// OpenAI-compatible endpoint
type CustomModelsRequest struct {
	BaseURL string `json:"base_url" binding:"required"`
	APIKey  string `json:"api_key"`
	BotID   string `json:"bot_id"`
	// Tokenless explicitly requests discovery without any Authorization header.
	// Required when the base URL differs from the stored bot endpoint and no new
	// api_key is supplied.
	Tokenless bool `json:"tokenless"`
}

// customModel is one entry of the /ai/custom-models response.
type customModel struct {
	ID string `json:"id"`
}

// CustomModels godoc
// @Summary      List models from a custom OpenAI-compatible endpoint
// @Description  Calls GET {base_url}/models and returns the available model ids. When api_key is empty and bot_id is given, the stored token of that bot (tenant-scoped) is used only if base_url matches the bot's normalized stored endpoint; another destination requires api_key or tokenless. API-key callers need bots:read when bot_id is used.
// @Tags         bots
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body CustomModelsRequest true "Discovery request"
// @Success      200 {object} Response{data=object{models=[]customModel}}
// @Failure      400 {object} Response
// @Failure      401 {object} Response
// @Failure      403 {object} Response
// @Failure      502 {object} Response
// @Router       /ai/custom-models [post]
func (h *BotHandler) CustomModels(c *gin.Context) {
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	var req CustomModelsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}

	baseURL, err := egress.NormalizeBaseURL(req.BaseURL)
	if err != nil {
		RespondError(c, errors.New(errors.ErrCodeBadRequest, "invalid base_url: "+err.Error()))
		return
	}

	// Using a bot's stored credential requires bot authorization, not only the
	// /ai group's ai:use scope. Human/JWT callers are not gated by scopes.
	if req.BotID != "" {
		if scopes, isAPIKey := middleware.GrantedScopes(c); isAPIKey && !middleware.HasScope(scopes, middleware.ScopeBotsRead) {
			RespondError(c, errors.New(errors.ErrCodeForbidden, "API key is missing the required scope: "+middleware.ScopeBotsRead))
			return
		}
	}

	apiKey := ""
	switch {
	case req.APIKey != "" && req.Tokenless:
		RespondValidationError(c, "api_key and tokenless are mutually exclusive", nil)
		return
	case req.APIKey != "":
		apiKey = req.APIKey
	case req.BotID != "":
		bot, err := h.botService.GetByTenantAndID(c.Request.Context(), tenantID, req.BotID)
		if err != nil {
			RespondError(c, err)
			return
		}
		storedURL, normalizeErr := egress.NormalizeBaseURL(bot.Config.CustomBaseURL)
		sameDestination := normalizeErr == nil && storedURL == baseURL
		if !sameDestination && !req.Tokenless {
			RespondValidationError(c, "base_url differs from the bot's configured endpoint: provide api_key or set tokenless", nil)
			return
		}
		if sameDestination && !req.Tokenless {
			apiKey = bot.Config.CustomAPIKey
		}
	}

	models, err := fetchCustomModels(c.Request.Context(), h.egressPolicy, baseURL, apiKey)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, gin.H{"models": models})
}

// fetchCustomModels calls GET {baseURL}/models on an OpenAI-compatible
// endpoint and returns the model ids. The token travels only as a Bearer
// header, never in error messages or model ids.
func fetchCustomModels(ctx context.Context, policy egress.Policy, baseURL, apiKey string) ([]customModel, error) {
	endpoint, err := egress.BuildEndpoint(baseURL, "/models")
	if err != nil {
		return nil, errors.New(errors.ErrCodeBadRequest, "invalid base_url")
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New(errors.ErrCodeBadRequest, "invalid base_url")
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := egress.NewHTTPClient(policy, 10*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New(errors.ErrCodeBadGateway, "failed to reach the custom endpoint")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(errors.ErrCodeBadGateway, fmt.Sprintf("custom endpoint returned status %d", resp.StatusCode))
	}

	body, err := egress.ReadLimited(resp.Body, egress.MaxResponseBytes)
	if err != nil {
		return nil, errors.New(errors.ErrCodeBadGateway, "failed to read the custom endpoint response")
	}

	var payload struct {
		Data []customModel `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, errors.New(errors.ErrCodeBadGateway, "custom endpoint returned invalid JSON")
	}

	models := make([]customModel, 0, len(payload.Data))
	for _, m := range payload.Data {
		if m.ID == "" {
			continue
		}
		if apiKey != "" && strings.Contains(m.ID, apiKey) {
			continue
		}
		models = append(models, m)
	}
	return models, nil
}
```

- [ ] **Step 7: Verificar**

Run: `go test ./internal/api/handlers/ -run TestBotHandler -v`
Expected: PASS — todos os `TestBotHandler_*` existentes continuam verdes.

---

### Task 28: Testes do provider real OpenAI-compatible — modelo, autenticação e resposta refletida

**Depends on:** [17, 20]

**Files:**
- Create: `internal/adapters/ai/openai/custom_provider_test.go`

**Verify:** `go test ./internal/adapters/ai/openai/ -run "TestProvider_Complete_(CustomEndpointWithAndWithoutToken|UpstreamErrorNeverReflectsToken|RejectsReflectedTokenOnSuccess|AllowsTokenEqualToFieldName)" -v` - PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ProviderConfig.CustomEndpoint` (Task 17), `requireRequestModel` (Task 20).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Escrever os testes** (arquivo completo)

```go
package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProvider_Complete_CustomEndpointWithAndWithoutToken(t *testing.T) {
	const model = "modelo-1"
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		requireRequestModel(t, r, model)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID:      "chatcmpl-custom",
			Object:  "chat.completion",
			Model:   model,
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
			Usage:   Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2},
		})
	}))
	defer srv.Close()

	// With token: sends Authorization and joins the path without doubling slashes.
	withToken := NewProvider(&ProviderConfig{
		APIKey:              "sk-custom",
		BaseURL:             srv.URL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
	})
	resp, err := withToken.Complete(context.Background(), &service.CompletionRequest{
		Model:    model,
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	assert.Equal(t, "/v1/chat/completions", gotPath)
	assert.Equal(t, "Bearer sk-custom", gotAuth)

	// Without token: no Authorization header at all.
	withoutToken := NewProvider(&ProviderConfig{
		BaseURL:             srv.URL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
	})
	_, err = withoutToken.Complete(context.Background(), &service.CompletionRequest{
		Model:    model,
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "/v1/chat/completions", gotPath)
	assert.Empty(t, gotAuth)
}

func TestProvider_Complete_UpstreamErrorNeverReflectsToken(t *testing.T) {
	const secret = "sk-upstream-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key provided: ` + secret + `"}}`))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey:              secret,
		BaseURL:             srv.URL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model:    "modelo-1",
		Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), secret)
	assert.Contains(t, err.Error(), "API error (401)")
}

func TestProvider_Complete_RejectsReflectedTokenOnSuccess(t *testing.T) {
	const secret = "sk-upstream-secret"
	for _, tt := range []struct{ name, body string }{
		{"content", `{"model":"modelo-1","choices":[{"message":{"role":"assistant","content":"\u0073k-upstream-secret"}}]}`},
		{"model", `{"model":"sk-upstream-secret","choices":[{"message":{"role":"assistant","content":"ok"}}]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			p := NewProvider(&ProviderConfig{
				APIKey: secret, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
			})
			resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1"})
			require.ErrorContains(t, err, "custom OpenAI response contains a credential")
			require.Nil(t, resp)
			require.NotContains(t, err.Error(), secret)
		})
	}
}

func TestProvider_Complete_AllowsTokenEqualToFieldName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"modelo-1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()
	p := NewProvider(&ProviderConfig{
		APIKey: "id", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1"})
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.Equal(t, "ok", resp.Content)
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/adapters/ai/openai/ -run "TestProvider_Complete_(CustomEndpointWithAndWithoutToken|UpstreamErrorNeverReflectsToken|RejectsReflectedTokenOnSuccess|AllowsTokenEqualToFieldName)" -v`
Expected: PASS — 4 testes, incluindo 2 subtests de HTTP 200.

## Phase 6: Integração de tenant, descoberta e wiring

> **Execution:** non-blocking — level 6 of the dependency graph. 3 tasks, one subagent each, dispatched as soon as their `Depends on:` tasks are approved and committed.

### Task 29: Atualizar teste de integração de tenant — `tenant_isolation_integration_test.go`

**Depends on:** [18, 21, 25]

**Files:**
- Modify: `internal/infrastructure/database/tenant_isolation_integration_test.go`

**Verify:** `go vet -tags integration ./internal/infrastructure/database/` — PASS (compila os testes de integração com a nova assinatura; não executar sem PostgreSQL).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewBotRepository(db, enc)` (Task 18).
- Produces: nenhum (arquivo de teste com build tag `integration`).

- [ ] **Step 1: Ajustar a chamada**

No arquivo (build tag `//go:build integration`), substituir:

```go
	repo := NewBotRepository(db)
```

por:

```go
	repo := NewBotRepository(db, nil)
```

- [ ] **Step 2: Verificar**

Run: `go vet -tags integration ./internal/infrastructure/database/`
Expected: PASS (sem saída). Não executar os testes de integração (exigem PostgreSQL).

### Task 30: Testes httptest da descoberta, escopo de bot e redação no Create

**Depends on:** [27]

**Files:**
- Create: `internal/api/handlers/bot_custom_models_test.go`

**Verify:** `go test ./internal/api/handlers/ -run "TestBotHandler_CustomModels|TestBotHandler_Create_CustomRedactsToken" -v` — PASS (9 testes).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `(*BotHandler).CustomModels`, `CustomModelsRequest`, `customModel`, `handler.egressPolicy` (Task 27); helpers existentes do pacote: `setupBotTest` (bot_test.go), `newTestContext` (auth_test.go), `mockBotRepository`; `middleware.ScopesKey`, `middleware.ScopeAiUse`, `middleware.ScopeBotsRead`.
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Escrever os testes** (arquivo completo)

```go
package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupCustomModelsTest(t *testing.T) (*BotHandler, *mockBotRepository) {
	t.Helper()
	handler, botRepo, _ := setupBotTest(t)
	handler.egressPolicy = egress.Policy{AllowLocal: true}
	return handler, botRepo
}

func decodeCustomModels(t *testing.T, body []byte) []customModel {
	t.Helper()
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Models []customModel `json:"models"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &resp))
	require.True(t, resp.Success)
	return resp.Data.Models
}

func TestBotHandler_CustomModels_Success(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"},{"id":"modelo-2"}]}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  "sk-test",
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "/models", gotPath)
	assert.Equal(t, "Bearer sk-test", gotAuth)
	models := decodeCustomModels(t, w.Body.Bytes())
	require.Len(t, models, 2)
	assert.Equal(t, "modelo-1", models[0].ID)
	assert.Equal(t, "modelo-2", models[1].ID)
}

func TestBotHandler_CustomModels_NoTokenSendsNoAuthHeader(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL + "/v1/",
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "/v1/models", gotPath)
	assert.Empty(t, gotAuth)
	assert.Empty(t, decodeCustomModels(t, w.Body.Bytes()))
}

func TestBotHandler_CustomModels_UpstreamErrorDoesNotReflectToken(t *testing.T) {
	const secret = "sk-secret-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key ` + secret + `"}}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  secret,
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	assert.Equal(t, http.StatusBadGateway, w.Code)
	assert.NotContains(t, w.Body.String(), secret)
	assert.Contains(t, w.Body.String(), "custom endpoint returned status 401")
}

func TestBotHandler_CustomModels_FiltersTokenFromModelIDs(t *testing.T) {
	const secret = "sk-secret-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"` + secret + `-model"},{"id":"modelo-1"}]}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  secret,
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), secret)
	models := decodeCustomModels(t, w.Body.Bytes())
	require.Len(t, models, 1)
	assert.Equal(t, "modelo-1", models[0].ID)
}

func TestBotHandler_CustomModels_InvalidURL(t *testing.T) {
	handler, _ := setupCustomModelsTest(t)
	invalid := []string{
		"not-a-url",
		"ftp://api.exemplo.com",
		"",
		"https://user:pass@api.exemplo.com/v1",
		"https://api.exemplo.com/v1?x=1",
		"https://api.exemplo.com/v1#frag",
	}
	for _, baseURL := range invalid {
		w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{BaseURL: baseURL})
		c.Set("tenant_id", "tenant-1")
		handler.CustomModels(c)
		assert.Equal(t, http.StatusBadRequest, w.Code, "base_url %q should be rejected", baseURL)
	}
}

func TestBotHandler_CustomModels_BotIDUsesStoredTokenOnlyForSameDestination(t *testing.T) {
	var gotAuth string
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer srv.Close()

	handler, botRepo := setupCustomModelsTest(t)
	botRepo.Bots["bot-1"] = &entity.Bot{
		ID:       "bot-1",
		TenantID: "tenant-1",
		Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL + "/v1",
			CustomAPIKey:  "sk-stored",
		},
	}

	// Same destination after normalization (trailing slash) uses the stored key.
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL + "/v1/",
		BotID:   "bot-1",
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "Bearer sk-stored", gotAuth)

	// A different destination without new credential is rejected without any call.
	gotAuth = ""
	hits = 0
	w, c = newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: "https://outro.exemplo.com/v1",
		BotID:   "bot-1",
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.NotContains(t, w.Body.String(), "sk-stored")
	assert.Zero(t, hits)

	// Explicit tokenless on another destination sends no Authorization header.
	var otherAuth string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m2"}]}`))
	}))
	defer other.Close()
	w, c = newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL:   other.URL + "/v1",
		BotID:     "bot-1",
		Tokenless: true,
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, otherAuth)
}

func TestBotHandler_CustomModels_BotIDRequiresBotsScope(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer srv.Close()

	handler, botRepo := setupCustomModelsTest(t)
	botRepo.Bots["bot-1"] = &entity.Bot{
		ID:       "bot-1",
		TenantID: "tenant-1",
		Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL,
			CustomAPIKey:  "sk-stored",
		},
	}

	t.Run("ai:use alone is refused", func(t *testing.T) {
		w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
			BaseURL: srv.URL,
			BotID:   "bot-1",
		})
		c.Set("tenant_id", "tenant-1")
		c.Set(middleware.ScopesKey, []string{middleware.ScopeAiUse})
		handler.CustomModels(c)
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Zero(t, hits)
	})

	t.Run("bots:read allows stored token", func(t *testing.T) {
		w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
			BaseURL: srv.URL,
			BotID:   "bot-1",
		})
		c.Set("tenant_id", "tenant-1")
		c.Set(middleware.ScopesKey, []string{middleware.ScopeAiUse, middleware.ScopeBotsRead})
		handler.CustomModels(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, 1, hits)
	})
}

func TestBotHandler_CustomModels_TokenlessAndAPIKeyConflict(t *testing.T) {
	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL:   "https://api.exemplo.com/v1",
		APIKey:    "sk-test",
		Tokenless: true,
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestBotHandler_Create_CustomRedactsToken(t *testing.T) {
	handler, botRepo, _ := setupBotTest(t)

	body := CreateBotRequest{
		Name:             "Custom Bot",
		Type:             "ai",
		Provider:         "custom",
		Model:            "modelo-1",
		CustomModelAlias: "meu endpoint",
		CustomBaseURL:    "https://api.exemplo.com/v1/",
		CustomAPIKey:     "sk-super-secret",
	}

	w, c := newTestContext(http.MethodPost, "/bots", body)
	c.Set("tenant_id", "tenant-1")

	handler.Create(c)

	require.Equal(t, http.StatusCreated, w.Code)
	assert.NotContains(t, w.Body.String(), "sk-super-secret")
	assert.Contains(t, w.Body.String(), entity.RedactedSecret)

	// The stored bot keeps the real token (redaction happens at serialization)
	// and the base URL is normalized.
	var stored *entity.Bot
	for _, b := range botRepo.Bots {
		stored = b
	}
	require.NotNil(t, stored)
	assert.Equal(t, "sk-super-secret", stored.Config.CustomAPIKey)
	assert.Equal(t, "https://api.exemplo.com/v1", stored.Config.CustomBaseURL)
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/api/handlers/ -run "TestBotHandler_CustomModels|TestBotHandler_Create_CustomRedactsToken" -v`
Expected: PASS — os 9 testes (`_Success`, `_NoTokenSendsNoAuthHeader`, `_UpstreamErrorDoesNotReflectToken`, `_FiltersTokenFromModelIDs`, `_InvalidURL`, `_BotIDUsesStoredTokenOnlyForSameDestination`, `_BotIDRequiresBotsScope`, `_TokenlessAndAPIKeyConflict`, `_Create_CustomRedactsToken`; subtests incluídos no `_BotIDRequiresBotsScope`).

### Task 31: Wiring em `cmd/server/main.go`

**Depends on:** [1, 7, 8, 12, 16, 17, 18, 19, 23, 27]

**Files:**
- Modify: `cmd/server/main.go`

**Verify:** `go vet ./cmd/server/` — PASS (check local, sem gerar binário; verificações globais ficam para o final após todas as aprovações).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `database.NewBotRepository(db, enc)` (Task 18); `service.SetCustomProviderBuilder` (Task 12); `openai.ProviderConfig.CustomEndpoint` e `.AllowLocalEndpoints` (Task 17); `handlers.NewBotHandlerWithEgressPolicy` e `(*BotHandler).CustomModels` (Task 27); `egress.Policy` (Task 7); `cfg.AI.AllowLocalEndpoints` (Task 8); construtor de inferência com repositórios de canal e conversa (Task 23).
- Produces: rota `POST /api/v1/ai/custom-models` registrada no grupo `/ai` (escopo `ScopeAiUse` do grupo; handler adicionalmente exige `bots:read` quando `bot_id` é usado por API key); builder real do provider custom; helper `buildCustomAIProvider(bot, allowLocalEndpoints)` testável (Task 34).

- [ ] **Step 1: Import `egress`**

Adicionar ao import block (junto aos demais `internal/...`):

```go
	"github.com/msgfy/linktor/internal/egress"
```

- [ ] **Step 2: Encryptor no repositório de bots**

Substituir:

```go
	botRepo := database.NewBotRepository(db)
```

por:

```go
	botRepo := database.NewBotRepository(db, encryptor)
```

No final da chamada existente a `usecase.NewGenerateAIResponseUseCase`, após `producer`, acrescentar:

```go
		channelRepo,
		conversationRepo,
```

- [ ] **Step 3: Policy de egress + builder do provider custom**

Logo após `aiFactory := service.GetAIProviderFactory()`, inserir:

```go
	// Outbound egress policy shared by custom discovery and per-bot inference.
	// Local/private endpoints stay blocked unless the deployment opts in.
	aiEgressPolicy := egress.Policy{AllowLocal: cfg.AI.AllowLocalEndpoints}

	// Bots with provider "custom" run on their own OpenAI-compatible endpoint.
	// The factory cannot import the adapter (openai imports service — that
	// would be an import cycle), so the builder is injected here.
	service.SetCustomProviderBuilder(func(bot *entity.Bot) service.AIProvider {
		return buildCustomAIProvider(bot, cfg.AI.AllowLocalEndpoints)
	})
```

- [ ] **Step 4: Handler com policy e rota de descoberta**

Substituir:

```go
	// Create bot handler
	botHandler := handlers.NewBotHandler(botService)
```

por:

```go
	// Create bot handler
	botHandler := handlers.NewBotHandlerWithEgressPolicy(botService, aiEgressPolicy)
```

No grupo `/ai`, substituir:

```go
				ai.GET("/providers", aiHandler.ListProviders)
```

por:

```go
				ai.GET("/providers", aiHandler.ListProviders)
				ai.POST("/custom-models", botHandler.CustomModels)
```

- [ ] **Step 5: Helper de construção do provider custom**

Adicionar ao final de `cmd/server/main.go`:

```go
// buildCustomAIProvider builds the per-bot OpenAI-compatible provider using the
// deployment's outbound egress policy.
func buildCustomAIProvider(bot *entity.Bot, allowLocalEndpoints bool) service.AIProvider {
	return openai.NewProvider(&openai.ProviderConfig{
		APIKey:              bot.Config.CustomAPIKey,
		BaseURL:             bot.Config.CustomBaseURL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: allowLocalEndpoints,
	})
}
```

- [ ] **Step 6: Verificar**

Run: `go vet ./cmd/server/`
Expected: PASS (sem saída).

---

## Phase 7: Testes de config/update do handler, integração JSONB e wiring real

> **Execution:** non-blocking — level 7 of the dependency graph. 3 tasks, one subagent each, dispatched as soon as their `Depends on:` tasks are approved and committed.

### Task 32: Testes do handler — `PUT /config` preserva vazio/redigido, tokenless limpa, `PUT /bots/:id` valida provider e converte

**Depends on:** [27, 30]

**Files:**
- Create: `internal/api/handlers/bot_custom_config_test.go`

**Verify:** `go test ./internal/api/handlers/ -run "TestBotHandler_UpdateConfig_Custom|TestBotHandler_Update_Provider" -v` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `(*BotHandler).UpdateConfig`, `(*BotHandler).Update`, requests custom/tokenless (Task 27); `service.NewBotService`, `service.NewConversationContextService`, `service.NewFlowEngineService`, `service.NewAIProviderFactory` (existentes); helpers do pacote `newMockBotRepository`, `mockConversationContextRepository`, `newMockFlowRepository`, `newTestContext`.
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Escrever os testes** (arquivo completo)

```go
package handlers

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// preservingBotRepository mirrors BotRepository.Update semantics without a DB:
// blank/redacted incoming token keeps the stored value unless ClearCustomAPIKey
// explicitly removes it. FindByID returns a copy so the stored row is not
// mutated before Update.
type preservingBotRepository struct {
	*mockBotRepository
}

func (r *preservingBotRepository) FindByID(ctx context.Context, id string) (*entity.Bot, error) {
	bot, err := r.mockBotRepository.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	clone := *bot
	return &clone, nil
}

func (r *preservingBotRepository) Update(ctx context.Context, bot *entity.Bot) error {
	if r.ReturnError != nil {
		return r.ReturnError
	}
	existing := r.mockBotRepository.Bots[bot.ID]
	out := *bot
	if existing != nil && !out.Config.ClearCustomAPIKey &&
		(out.Config.CustomAPIKey == "" || out.Config.CustomAPIKey == entity.RedactedSecret) {
		out.Config.CustomAPIKey = existing.Config.CustomAPIKey
	}
	out.Config.ClearCustomAPIKey = false
	r.mockBotRepository.Bots[bot.ID] = &out
	return nil
}

func setupPreservingBotHandler(t *testing.T) (*BotHandler, *preservingBotRepository) {
	t.Helper()
	repo := &preservingBotRepository{mockBotRepository: newMockBotRepository()}
	channelRepo := testutil.NewMockChannelRepository()
	contextRepo := &mockConversationContextRepository{}
	contextService := service.NewConversationContextService(contextRepo, nil)
	aiFactory := service.NewAIProviderFactory()
	flowEngine := service.NewFlowEngineService(newMockFlowRepository(), contextRepo)
	botService := service.NewBotService(repo, channelRepo, contextRepo, contextService, aiFactory, flowEngine)
	return NewBotHandler(botService), repo
}

func seedCustomBotForHandler(repo *preservingBotRepository) *entity.Bot {
	bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
	bot.ID = "bot-1"
	bot.Config.CustomModelAlias = "meu"
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIKey = "sk-stored"
	repo.Bots["bot-1"] = bot
	return bot
}

func TestBotHandler_UpdateConfig_CustomPreservesTokenOnAbsentEmptyAndRedacted(t *testing.T) {
	handler, repo := setupPreservingBotHandler(t)
	seedCustomBotForHandler(repo)

	profile := "new profile"
	empty := ""
	redacted := entity.RedactedSecret
	cases := []struct {
		name string
		body UpdateBotConfigRequest
	}{
		{name: "absent", body: UpdateBotConfigRequest{SystemPrompt: &profile}},
		{name: "empty", body: UpdateBotConfigRequest{CustomAPIKey: &empty}},
		{name: "redacted", body: UpdateBotConfigRequest{CustomAPIKey: &redacted}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", tc.body)
			c.Set("tenant_id", "tenant-1")
			c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
			handler.UpdateConfig(c)

			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, "sk-stored", repo.Bots["bot-1"].Config.CustomAPIKey)
			assert.NotContains(t, w.Body.String(), "sk-stored")
			assert.Contains(t, w.Body.String(), entity.RedactedSecret)
		})
	}
}

func TestBotHandler_UpdateConfig_CustomTokenlessClearsAndDestinationChangeRequiresCredential(t *testing.T) {
	t.Run("tokenless clears stored token", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo)

		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{Tokenless: true})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)

		require.Equal(t, http.StatusOK, w.Code)
		assert.Empty(t, repo.Bots["bot-1"].Config.CustomAPIKey)
		assert.NotContains(t, w.Body.String(), "sk-stored")
	})

	t.Run("changed destination with blank token rejected; new token accepted", func(t *testing.T) {
		handler, repo := setupPreservingBotHandler(t)
		seedCustomBotForHandler(repo)

		newURL := "https://outro.exemplo.com/v1"
		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{CustomBaseURL: &newURL})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Equal(t, "https://api.exemplo.com/v1", repo.Bots["bot-1"].Config.CustomBaseURL)
		assert.Equal(t, "sk-stored", repo.Bots["bot-1"].Config.CustomAPIKey)

		newKey := "sk-dest-new"
		w, c = newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{
			CustomBaseURL: &newURL,
			CustomAPIKey:  &newKey,
		})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, "https://outro.exemplo.com/v1", repo.Bots["bot-1"].Config.CustomBaseURL)
		assert.Equal(t, "sk-dest-new", repo.Bots["bot-1"].Config.CustomAPIKey)
		assert.NotContains(t, w.Body.String(), "sk-dest-new")
	})
}

func TestBotHandler_Update_ProviderValidationAndConversionToCustom(t *testing.T) {
	handler, repo := setupPreservingBotHandler(t)
	bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	repo.Bots["bot-1"] = bot

	for _, provider := range []string{"", "garbage"} {
		p := provider
		w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{Provider: &p})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.Update(c)
		assert.Equal(t, http.StatusBadRequest, w.Code, "provider %q should be rejected", provider)
		assert.Equal(t, entity.AIProviderOpenAI, repo.Bots["bot-1"].Provider)
	}

	provider := "custom"
	model := "modelo-1"
	alias := "meu endpoint"
	baseURL := "https://api.exemplo.com/v1/"
	key := "sk-converted"
	w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{
		Provider:         &provider,
		Model:            &model,
		CustomModelAlias: &alias,
		CustomBaseURL:    &baseURL,
		CustomAPIKey:     &key,
	})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)

	require.Equal(t, http.StatusOK, w.Code)
	stored := repo.Bots["bot-1"]
	assert.Equal(t, entity.AIProviderCustom, stored.Provider)
	assert.Equal(t, "modelo-1", stored.Model)
	assert.Equal(t, "https://api.exemplo.com/v1", stored.Config.CustomBaseURL)
	assert.Equal(t, "meu endpoint", stored.Config.CustomModelAlias)
	assert.Equal(t, "sk-converted", stored.Config.CustomAPIKey)
	assert.NotContains(t, w.Body.String(), "sk-converted")
	assert.Contains(t, w.Body.String(), entity.RedactedSecret)
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/api/handlers/ -run "TestBotHandler_UpdateConfig_Custom|TestBotHandler_Update_Provider" -v`
Expected: PASS — os 3 testes (com subtests).

### Task 33: Teste de integração — JSONB cifrado, rotação URL/token e escritas concorrentes

**Depends on:** [18, 19, 21, 25, 29]

**Files:**
- Create: `internal/infrastructure/database/bot_secrets_integration_test.go`

**Verify:** `Test-BotFeatureIntegration` conforme Setup, no snapshot — PASS nos seis testes da feature; nunca usar instância PostgreSQL pré-existente.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewPostgresDB`, `testDBConfig`, `seedTenant` (helpers de integração existentes no pacote com build tag `integration`); `NewBotRepository(db, enc)` (Task 18); helpers de secrets (Task 15); `service.NewBotService` e `UpdateConfigForTenant(ctx, tenantID, botID, config, model)` (Task 19).
- Produces: nenhum (arquivo de teste com build tag `integration`).

- [ ] **Step 1: Escrever os testes** (arquivo completo)

```go
//go:build integration

package database

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/pkg/crypto"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newBotSecretsIntegrationEncryptor(t *testing.T) *crypto.Encryptor {
	t.Helper()
	enc, err := crypto.NewEncryptor("integration-test-encryption-key-01")
	require.NoError(t, err)
	return enc
}

func newCustomBotForIntegration(tenantID, token string) *entity.Bot {
	bot := entity.NewBot(tenantID, "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
	bot.ID = uuid.New().String()
	bot.Config.CustomModelAlias = "meu endpoint"
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIKey = token
	return bot
}

func TestBotRepository_CustomAPIKeyEncryptedAtRestAndReadBack(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newCustomBotForIntegration(tenantID, "sk-plain-secret")
	require.NoError(t, repo.Create(ctx, bot))

	// Raw JSONB column must hold ciphertext, never plaintext.
	var stored string
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config->>'custom_api_key' FROM bots WHERE id = $1`, bot.ID).Scan(&stored))
	assert.True(t, crypto.IsEncrypted(stored))
	assert.NotContains(t, stored, "sk-plain-secret")

	// Read-back decrypts both on FindByID and FindByTenant.
	got, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-plain-secret", got.Config.CustomAPIKey)

	listed, total, err := repo.FindByTenant(ctx, tenantID, repository.NewListParams())
	require.NoError(t, err)
	assert.EqualValues(t, 1, total)
	require.Len(t, listed, 1)
	assert.Equal(t, "sk-plain-secret", listed[0].Config.CustomAPIKey)
}

func TestBotRepository_CustomAPIKeyWithEncPrefixPlaintextRoundTrips(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	plaintext := "enc:v1:caller-supplied-plaintext"
	bot := newCustomBotForIntegration(tenantID, plaintext)
	require.NoError(t, repo.Create(ctx, bot))

	var stored string
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config->>'custom_api_key' FROM bots WHERE id = $1`, bot.ID).Scan(&stored))
	assert.True(t, crypto.IsEncrypted(stored))
	assert.NotEqual(t, plaintext, stored)

	got, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, plaintext, got.Config.CustomAPIKey)
}

func TestBotRepository_UpdatePreservesRotatedTokenAtomically(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newCustomBotForIntegration(tenantID, "sk-old")
	require.NoError(t, repo.Create(ctx, bot))

	// Stale editor loads the bot before a concurrent rotation.
	stale, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	require.Equal(t, "sk-old", stale.Config.CustomAPIKey)

	rotatedCipher, err := enc.EncryptPlaintext("sk-rotated")
	require.NoError(t, err)
	_, err = db.Pool.Exec(ctx,
		`UPDATE bots SET config = jsonb_set(config, '{custom_api_key}', to_jsonb($2::text), true) WHERE id = $1`,
		bot.ID, rotatedCipher)
	require.NoError(t, err)

	// Blank edit (PUT /config): incoming key empty must preserve the ciphertext
	// present in the row at write time, not the stale value read earlier.
	stale.Name = "renamed"
	stale.Config.CustomAPIKey = ""
	require.NoError(t, repo.Update(ctx, stale))

	var stored string
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config->>'custom_api_key' FROM bots WHERE id = $1`, bot.ID).Scan(&stored))
	assert.Equal(t, rotatedCipher, stored)
	got, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "renamed", got.Name)
	assert.Equal(t, "sk-rotated", got.Config.CustomAPIKey)

	// Redacted edit also preserves.
	got.Config.CustomAPIKey = entity.RedactedSecret
	got.Config.CustomModelAlias = "outro"
	require.NoError(t, repo.Update(ctx, got))
	got2, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "outro", got2.Config.CustomModelAlias)
	assert.Equal(t, "sk-rotated", got2.Config.CustomAPIKey)

	// Explicit tokenless removes the key.
	got2.Config.CustomAPIKey = ""
	got2.Config.ClearCustomAPIKey = true
	require.NoError(t, repo.Update(ctx, got2))
	var hasKey bool
	require.NoError(t, db.Pool.QueryRow(ctx,
		`SELECT config ? 'custom_api_key' FROM bots WHERE id = $1`, bot.ID).Scan(&hasKey))
	assert.False(t, hasKey)
	got3, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Empty(t, got3.Config.CustomAPIKey)
}

func TestBotRepository_FindByTenantSurvivesUndecryptableToken(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	valid := newCustomBotForIntegration(tenantID, "sk-ok")
	require.NoError(t, repo.Create(ctx, valid))
	broken := newCustomBotForIntegration(tenantID, "sk-will-break")
	require.NoError(t, repo.Create(ctx, broken))
	_, err = db.Pool.Exec(ctx,
		`UPDATE bots SET config = jsonb_set(config, '{custom_api_key}', to_jsonb('enc:v1:not-valid'::text), true) WHERE id = $1`,
		broken.ID)
	require.NoError(t, err)

	bots, total, err := repo.FindByTenant(ctx, tenantID, repository.NewListParams())
	require.NoError(t, err)
	assert.EqualValues(t, 2, total)
	tokens := map[string]string{}
	for _, b := range bots {
		tokens[b.ID] = b.Config.CustomAPIKey
	}
	assert.Equal(t, "sk-ok", tokens[valid.ID])
	assert.Empty(t, tokens[broken.ID])
}

func TestBotService_UpdateConfig_PreservesTokenOnEmptyAndRedacted(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	enc := newBotSecretsIntegrationEncryptor(t)
	repo := NewBotRepository(db, enc)
	tenantID := seedTenant(t, ctx, db)

	bot := newCustomBotForIntegration(tenantID, "sk-config-stored")
	require.NoError(t, repo.Create(ctx, bot))
	svc := service.NewBotService(repo, nil, nil, nil, nil, nil)

	// Empty token in PUT /config preserves the stored token.
	loaded, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	cfg := loaded.Config
	cfg.SystemPrompt = "updated prompt"
	cfg.CustomAPIKey = ""
	require.NoError(t, svc.UpdateConfigForTenant(ctx, tenantID, bot.ID, cfg, nil))

	loaded, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-config-stored", loaded.Config.CustomAPIKey)
	assert.Equal(t, "updated prompt", loaded.Config.SystemPrompt)

	// Redacted token also preserves.
	cfg = loaded.Config
	cfg.CustomAPIKey = entity.RedactedSecret
	require.NoError(t, svc.UpdateConfigForTenant(ctx, tenantID, bot.ID, cfg, nil))
	loaded, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, "sk-config-stored", loaded.Config.CustomAPIKey)

	// Tokenless clears the persisted key.
	cfg = loaded.Config
	cfg.CustomAPIKey = ""
	cfg.ClearCustomAPIKey = true
	require.NoError(t, svc.UpdateConfigForTenant(ctx, tenantID, bot.ID, cfg, nil))
	loaded, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Empty(t, loaded.Config.CustomAPIKey)
}

type rotateBeforeBotUpdate struct {
	repository.BotRepository
	rotate func(context.Context) error
}

func (r rotateBeforeBotUpdate) Update(ctx context.Context, bot *entity.Bot) error {
	if err := r.rotate(ctx); err != nil {
		return err
	}
	return r.BotRepository.Update(ctx, bot)
}

func TestBotService_AddEscalationRule_DoesNotWriteStaleCredential(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))
	repo := NewBotRepository(db, newBotSecretsIntegrationEncryptor(t))
	tenantID := seedTenant(t, ctx, db)

	for _, moved := range []bool{false, true} {
		name := "key_rotation"
		if moved {
			name = "url_and_key_rotation"
		}
		t.Run(name, func(t *testing.T) {
			bot := newCustomBotForIntegration(tenantID, "sk-before")
			require.NoError(t, repo.Create(ctx, bot))
			nextURL := bot.Config.CustomBaseURL
			if moved {
				nextURL = "https://replacement.example/v1"
			}
			// Inject the committed rotation after the service reads its snapshot but before it writes.
			wrapped := rotateBeforeBotUpdate{BotRepository: repo, rotate: func(ctx context.Context) error {
				current := *bot
				current.Config.CustomBaseURL = nextURL
				current.Config.CustomAPIKey = "sk-after"
				return repo.Update(ctx, &current)
			}}
			svc := service.NewBotService(wrapped, nil, nil, nil, nil, nil)
			err := svc.AddEscalationRule(ctx, bot.ID, entity.EscalationRule{
				Condition: entity.EscalationConditionKeyword, Value: "agent",
			})
			persisted, readErr := repo.FindByID(ctx, bot.ID)
			require.NoError(t, readErr)
			require.Equal(t, nextURL, persisted.Config.CustomBaseURL)
			require.Equal(t, "sk-after", persisted.Config.CustomAPIKey)
			if moved {
				var conflict *apperrors.AppError
				require.ErrorAs(t, err, &conflict)
				require.Equal(t, apperrors.ErrCodeConflict, conflict.Code)
				require.Empty(t, persisted.Config.EscalationRules)
			} else {
				require.NoError(t, err)
				require.Len(t, persisted.Config.EscalationRules, 1)
			}
		})
	}
}
```

- [ ] **Step 2: Verificar**

Run: `Test-BotFeatureIntegration`
Expected: PASS nos seis testes; indisponibilidade do Docker ou falha na integração não conta como PASS.

### Task 34: Teste do wiring real — factory custom + adapter OpenAI HTTP

**Depends on:** [31]

**Files:**
- Create: `cmd/server/custom_provider_test.go`

**Verify:** `go test ./cmd/server/ -run TestCustomProviderFactory_RealHTTP -v` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `buildCustomAIProvider` (Task 31), `service.SetCustomProviderBuilder`, `service.NewAIProviderFactory`, `(*AIProviderFactory).GetForBot` (Task 12), `ProviderConfig.AllowLocalEndpoints` (Task 17).
- Produces: nenhum (arquivo de teste).

- [ ] **Step 1: Escrever o teste** (arquivo completo)

```go
package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type realHTTPBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r realHTTPBotRepo) FindByID(context.Context, string) (*entity.Bot, error) {
	return r.bot, nil
}

func TestCustomProviderFactory_RealHTTP(t *testing.T) {
	const model = "modelo-1"
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		assert.Equal(t, "/v1/chat/completions", r.URL.Path)
		var request struct{ Model string `json:"model"` }
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&request)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		assert.Equal(t, model, request.Model)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":     "chatcmpl-1",
			"object": "chat.completion",
			"model":  model,
			"choices": []map[string]interface{}{{
				"index":         0,
				"message":       map[string]string{"role": "assistant", "content": "ok"},
				"finish_reason": "stop",
			}},
			"usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
		})
	}))
	defer srv.Close()

	service.SetCustomProviderBuilder(func(bot *entity.Bot) service.AIProvider {
		return buildCustomAIProvider(bot, true)
	})
	defer service.SetCustomProviderBuilder(nil)

	factory := service.NewAIProviderFactory()
	bot := &entity.Bot{
		Provider: entity.AIProviderCustom,
		Model:    model,
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL + "/v1/",
			CustomAPIKey:  "sk-real",
		},
	}

	svc := service.NewBotService(realHTTPBotRepo{bot: bot}, nil, nil, nil, factory, nil)
	resp, err := svc.TestBot(context.Background(), bot.ID, "hi")
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	assert.Equal(t, "Bearer sk-real", gotAuth)

	// Without a token the real HTTP request omits Authorization.
	bot.Config.CustomAPIKey = ""
	_, err = svc.TestBot(context.Background(), bot.ID, "hi")
	require.NoError(t, err)
	assert.Empty(t, gotAuth)
}
```

- [ ] **Step 2: Verificar**

Run: `go test ./cmd/server/ -run TestCustomProviderFactory_RealHTTP -v`
Expected: PASS.

---

## Verificação global (controller — somente após todas as tasks aprovadas)

Nenhuma task acima executa verificações amplas; rodar após o `revisor-senior` aprovar as 34 tasks:

1. Backend — vet, build e testes dos pacotes afetados:
   - `go vet ./...` → PASS (sem saída).
   - `go build ./...` → PASS (sem saída; não gera binário no repo).
   - `go test ./pkg/crypto/ ./internal/egress/ ./internal/domain/entity/ ./internal/application/service/ ./internal/application/usecase/ ./internal/infrastructure/database/ ./internal/api/handlers/ ./internal/adapters/ai/openai/ ./cmd/server/` → PASS em todos.
2. Integração isolada e limitada à feature:
   - `Test-BotFeatureIntegration` conforme Setup → PASS. Não executar a suíte de migrations contra bancos existentes.
3. Frontend — type-check global sem cache incremental (a partir de `web/admin`):
   - `node node_modules/typescript/bin/tsc --noEmit --incremental false` → exit 0.

## Verificação manual final (frontend — sem testes automatizados)

Após todas as tasks commitadas e aprovadas:

1. Subir o backend com `LINKTOR_AI_ALLOW_LOCAL_ENDPOINTS=true` (necessário para endpoint local/mock) e `web/admin` (`npm run dev` em `web/admin`).
2. Criar um bot: select de provider → **Custom**; preencher Apelido e URL (ex.: endpoint OpenAI-compatible local ou mock); token opcional.
3. Clicar **Ver modelos**: o select de modelos é preenchido via `POST /api/v1/ai/custom-models`; escolher um modelo e salvar. Confirmar que o campo de token fica limpo após salvar e que trocar URL/token invalida a lista/seleção (uma resposta atrasada não preenche modelos do destino anterior).
4. URL inválida (ex.: `ftp://x`, URL com query/fragmento ou credenciais embutidas) → toast com erro legível e formulário permanece editável.
5. **Conversão no detalhe:** abrir um bot existente `openai`, mudar o seletor de provider para **Custom** (habilitado), preencher Apelido/URL, marcar **Endpoint sem autenticação** (ou digitar um token novo), clicar **Ver modelos**, escolher um modelo e salvar; recarregar e confirmar que provider `custom`, modelo e configuração persistiram via `PUT /bots/:id`.
6. Editar o bot no detalhe: token em branco mostra placeholder de preservação; **Ver modelos** sem token usa o token salvo (`bot_id`) apenas quando a URL não mudou; com URL diferente e token em branco, exibe erro pedindo token novo ou **Endpoint sem autenticação**; salvar altera apelido/URL/modelo e limpa o token digitado.
7. Conferir que bots `openai`/`anthropic`/`ollama` seguem com o comportamento anterior (formulário e criação inalterados).
8. No detalhe, converter `custom` para outro provider: salvar deve ficar desabilitado até escolher um modelo do destino. Em Network, salvar somente modelo/token deve emitir um `PUT /bots/:id`; salvar somente temperatura deve emitir um `PUT /bots/:id/config`; nenhuma requisição deve levar campos inalterados.
9. Alterar modelo e temperatura juntos; em DevTools de rede, bloquear apenas `/bots/<id>/config` antes de salvar. Confirmar toast de sucesso parcial, modelo atualizado e temperatura ainda no rascunho. Desbloquear e salvar novamente: somente `PUT /bots/:id/config`, sem reenviar o token nem repetir o `PUT /bots/:id`.

