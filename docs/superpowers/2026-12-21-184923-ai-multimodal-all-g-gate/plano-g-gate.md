# Plano de Implementação — G Gate: forwarding de anexos para todos os providers (issue #46)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Remover o gate que restringe anexos ao provider `custom` no use case (`prepareInputMessages`) e no caminho legado (`processAIMessage`), encaminhar `AllowLocalEndpoints` do snapshot de configuração aos seis builders nativos em `cmd/server/main.go`, impedir vazamento de URL/credencial/mídia no escalonamento (inclusive pós-retry falho) e provar o fluxo completo com adapter nativo não-custom em e2e.

**Architecture:** `internal/application/usecase/multimodal_input.go` deixa de condicionar `prepareInputMessages`/`rejectedInputNotes` a `bot.Provider == entity.AIProviderCustom` e perde o log `ai_attachment_not_forwarded_non_custom`; `internal/application/service/bot.go` aplica a mesma política ao caminho legado (notas próprias de mensagem desvinculada/mídia fora de escopo, log `ai_attachment_degraded`); `generate_ai_response.go` e `bot.go` deixam de anexar `err.Error()` ao `EscalateReason` (M4). `cmd/server/main.go` passa `in.Env.AllowLocalEndpoints` (já existente em `service.ProviderEnvConfig`, `ai_credentials.go:53`, e já populado em `main.go:281`) para o `ProviderConfig` dos seis builders nativos (`openai`, `anthropic`, `ollama`, `openrouter`, `opencode` Go e Zen), todos já consumidores de `egress.Policy` desde P1–P5. Testes em `cmd/server/` cobrem o wiring real (builder → client → política, com stub de API local via rewrite de `http.DefaultTransport`) e o e2e não-custom (OpenAI nativo sobre a mesma fixture de mídia assinada da #35), incluindo falha pós-retry sem vazamento.

**Tech Stack:** Go 1.27.4 no ambiente (`module github.com/msgfy/linktor`), `testing` + `github.com/stretchr/testify`, `net/http/httptest`, `encoding/json`, `encoding/base64`, `os/exec` (logs em child process), `internal/adapters/ai/{openai,anthropic,ollama,openrouter,opencode}` (consumidos, sem alteração), `internal/application/{usecase,service}`, `internal/egress`, `internal/media`, `internal/infrastructure/storage`, `pkg/logger`, `pkg/testutil`, `golangci-lint` (config `.golangci.yml`).

## Global Constraints

- Branch: `feat/issue-46-g-gate`, criada a partir de `feat/issue-46-multimodal-all-providers` (integração em `b546e0dd`, já com F0 + P1–P5 mergeadas). Base do diff para checagem de escopo: commit do plano aprovado.
- Baseline verificado neste worktree (`b546e0dd`): `go test ./internal/application/... ./cmd/server/... -count=1` → PASS (`service` 8.251s, `usecase` 11.262s, `cmd/server` 3.937s). `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -checks=U1000 ./internal/application/usecase/... ./internal/application/service/... ./cmd/server/...` → apenas 4 achados pré-existentes: `cmd\server\call_signals_test.go:136:2: field call is unused (U1000)`, `internal\application\service\coexistence_monitor_test.go:37:6: func timePtr is unused (U1000)`, `internal\application\service\history_import.go:319:32: func (*HistoryImportService).importContact is unused (U1000)`, `internal\application\service\history_import.go:369:32: func (*HistoryImportService).importMessage is unused (U1000)`.
- Escopo de arquivos (G): somente os 12 arquivos listados em **Arquivos da G** + este plano. **Não tocar** em `internal/adapters/ai/**` (inclusive `mediamap/**`, `openai/**`, `anthropic/**`, `openrouter/**`, `ollama/**`, `opencode/**`, `upstreamerr/**`), `internal/application/service/ai_credentials.go`, `internal/api/handlers/**`, `internal/egress/**`, `internal/media/**`, `internal/infrastructure/**`, `go.mod`, `.golangci.yml`, arquivos não rastreados (`web/admin/AGENTS.md`, `web/admin/CLAUDE.md`, `.tmp-genhash/`).
- Contratos reais já mergeados (consumidos, não recriados): `service.ProviderEnvConfig.AllowLocalEndpoints` (`ai_credentials.go:53`) e `main.go:281` já o preenche; todos os `ProviderConfig` nativos já têm `AllowLocalEndpoints bool` (default `false`, restritivo) e o consomem em `egress.Policy{AllowLocal: ...}` no fetch de mídia; `service.AIProviderFactory.Get/GetForBot`, `SetProviderEnvConfig`, `SetEnvCredentials`; `usecase.GenerateAIResponseUseCase.SetMultimodalDeps`; `service.MediaSigner.SignURL` (nil-safe); `media.ScopedInputURL`.
- O gate do use case e o gate legado passam a carregar/escopar/assinar anexos da última mensagem para **todos** os providers; apenas a última mensagem recebe `Attachments` (histórico permanece texto-only).
- Saída permanece restrita a `custom` (`generate_ai_response.go:266–285` e `output_non_custom_test.go` intactos). Audit preserva URLs duráveis sem `sig`/`exp`; `message_id` em log só canônico (UUID); logs nunca carregam URL, credencial, bytes ou id não canônico.
- M4: `output.EscalateReason` (use case) e `BotResponse.EscalateReason` (legado) são exatamente `"AI generation failed"` para todos os providers, sem `err.Error()`, inclusive quando o adapter falha após o retry texto-only.
- Egress: default restritivo (`AllowLocalEndpoints` zero = `false`); somente `true` (snapshot vindo de `LINKTOR_AI_ALLOW_LOCAL_ENDPOINTS`, `main.go:249`) habilita mídia loopback/privada. Produção continua lendo o opt-in apenas em `main.go:249` (env-only).
- TDD: tasks de teste antes da implementação correspondente (vermelho registrado). **Um arquivo por task** (o controller commita apenas o arquivo em `Files:`). Tasks no mesmo pacote são sequenciais (`Depends on:` em cadeia) porque Go compila o pacote inteiro incluindo `_test.go`.
- O implementador deixa alterações não commitadas; o controller faz `code-review-graph update` (ou `build` se o grafo for de outra branch) antes de cada commit. Rodar `gofmt -w` no arquivo da task e manter imports em 3 grupos (stdlib; terceiros; `github.com/msgfy/linktor/...`). Nomes de testes em inglês; comentários podem ser em pt-BR.
- Lint no ambiente (pré-existente): `golangci-lint` global v1.64.8 não typecheca com Go 1.27.4 (`export data version 5 is greater than maximum supported version 2`). Procedimento aprovado: binário isolado v2.16.0 + config v2 espelho + `--new-from-rev`; se indisponível, registrar a exceção e rodar `go vet`, `staticcheck -checks=U1000` e `gofmt -l` (ver Gate final). Nenhum achado novo pode ser ignorado.

---

## Escopo

**Dentro:**
- `internal/application/usecase/multimodal_input.go` — remover o gate `bot.Provider == entity.AIProviderCustom` (`:93`) e o log `ai_attachment_not_forwarded_non_custom` (`:117–121`); estender `rejectedInputNotes` (nota de mensagem não vinculada em `:61` e de mídia fora de escopo em `:104`) e o aviso de repositório não configurado (`:49`) a todos os providers.
- `internal/application/usecase/generate_ai_response.go` — M4: remover `:243–245` (append de `err.Error()` no `EscalateReason`).
- `internal/application/service/bot.go` — remover o gate legado (`:576–581`) e o log `ai_attachment_not_forwarded_non_custom`; M4: remover `:642–644` (append de `err.Error()` no `reason`).
- Testes: `internal/application/usecase/generate_ai_response_input_logs_test.go`, `generate_ai_response_input_unlinked_test.go`, `generate_ai_response_input_scope_test.go` (atualização dos que exigiam o comportamento antigo), novos `generate_ai_response_input_forwarding_test.go` e `generate_ai_response_multimodal_escalation_test.go`; `internal/application/service/bot_multimodal_test.go` (substituição dos testes de não-encaminhamento, notas/logs para não-custom, escalonamento sem vazamento).
- `cmd/server/main.go` — seis builders nativos (`:2598–2638`) encaminham `AllowLocalEndpoints: in.Env.AllowLocalEndpoints`.
- `cmd/server/native_egress_wiring_test.go` (novo) — wiring real builder → client → política para os seis providers, com default restritivo.
- `cmd/server/multimodal_noncustom_integration_test.go` (novo) — e2e não-custom (OpenAI nativo) com sucesso de mídia, degradação de fetch e falha pós-retry sem vazamento.

**Fora:**
- `internal/adapters/ai/mediamap/**` e os adapters `openai`/`openrouter`/`anthropic`/`ollama`/`opencode`/`upstreamerr` — já implementam mapeamento, admissão, retry, `AllowLocalEndpoints` e erros sanitizados (P1–P5/F0); apenas consumidos.
- `internal/application/service/ai_credentials.go` — `ProviderEnvConfig.AllowLocalEndpoints` já existe (`:53`); sem alteração.
- Saída multimodal para não-custom (`processOutputAttachments` e `generate_ai_response.go:266–285`), `output_non_custom_test.go`.
- Caminho `TestBot` (`bot.go:999`, diagnóstico sanitizado do teste de bot) — outro caminho, fora do M4.
- Audit, `FindMessageConversationID`, mensagens ausentes/não vinculadas (logs e ausência de nota na mensagem), texto-only e representação de cada adapter.
- Qualquer feature não pedida (config por bot, base URL configurável para nativos, novos env vars, allowlist de capabilities).

---

## Decisões de design (código real pós-P1–P5 × esboço da spec)

1. **Gate real no use case tem três condições custom-only, não só `:93`:** além de `if bot.Provider == entity.AIProviderCustom` em `:93`, a nota de mensagem não vinculada em `:61` tem o mesmo guard, e o aviso `ai_attachment_message_repo_unconfigured` em `:49` também é custom-only ("custom bots keep the existing text-only path"). Para cumprir o requisito 1 ("`rejectedInputNotes` ... estendida a todos os providers" e "carrega/escopa/assina anexos para todos"), as três condições de provider são removidas; com `messageRepo == nil` todos seguem texto-only e logam o aviso. O log `:117–121` (e o `else if`) é removido.
2. **Linha do `generate_ai_response.go` não está na matriz do orquestrador:** o requisito 5 da spec nomeia explicitamente `generate_ai_response.go:242–245` (M4), e nenhuma vertical (F0/P1–P5) toca esse arquivo. Pela matriz estrita G teria só `usecase/multimodal_input.go + testes`; a spec prevalece e G edita `generate_ai_response.go` (e cria o teste correspondente em `usecase/`). `service/bot.go:641–644` já está sob G pela linha `service/bot.go + bot_multimodal_test.go` da matriz.
3. **M4 é remoção total do append:** no código real, o `custom` nunca anexava `err.Error()` (`generate_ai_response.go:243–245` e `bot.go:642–644` só anexavam para `bot.Provider != custom`). A correção mínima e completa é remover o `if`/append, deixando `EscalateReason == "AI generation failed"` para todos; nenhum adapter precisa mudar (os erros já são tipados/sanitizados em P1–P5). O caso "pós-retry falho" é coberto pelo e2e (400 com anexos → retry texto-only → 500) e pelas unit tests (provider devolve erro com URL/credencial/mídia e o `EscalateReason` não carrega nada).
4. **`bot_multimodal_test.go` tem um segundo teste que depende do gate:** a spec cita `:151` (evento esperado em `LegacyNonCustomDoesNotForward`), mas `TestProcessAIMessage_Multimodal_TextOnlyPayloadByteIdentical` subteste `"non-custom with valid attachment"` (`:261–284`) também fixa o comportamento antigo (anexo descartado, JSON byte-idêntico ao baseline). Ele é trocado por `"non-custom text-only without attachments"` (byte-idêntico sem anexos) e o encaminhamento não-custom passa a ser fixado por `LegacyNonCustomForwards`. Os testes de logs legados usam `captureWarnLogs` em child process com `-test.run=^<t.Name()>$`; para não aninhar child process em subteste, os cenários não-custom usam funções top-level separadas chamando helpers (`runLegacyUnlinkedDegrades`/`runLegacyOutOfScopeDegrades`).
5. **`acl` de egress já pronto nos adapters:** desde P1–P5 cada `ProviderConfig` nativo tem `AllowLocalEndpoints bool` e o consome no fetch de mídia (`openai`: `Client.allowLocal`; `anthropic`/`openrouter`/`opencode`: `Provider.allowLocal`; `ollama`: `Provider.policy`). O único wiring restante é `cmd/server/main.go:2598–2638`, onde os seis builders não leem `in.Env.AllowLocalEndpoints`; `main.go:249,281` já calculam e guardam o snapshot. Nenhum adapter é alterado.
6. **Teste do wiring real sem rede (`http.DefaultTransport` rewrite em subprocesso):** `openai`/`anthropic`/`openrouter`/`opencode` usam origins fixas em produção e só `ollama` recebe `BaseURL` do snapshot (`OllamaBaseURL`); `openrouter`/`opencode` têm `baseURL` de teste não exportado. Para exercitar **builder de produção → adapter → política** dos seis sem tocar a rede, o teste de `cmd/server` troca `http.DefaultTransport` por um `RoundTripper` que reescreve requisições de hosts não-loopback para um `httptest.Server` local (os clients das APIs usam `&http.Client{Transport: nil}`, logo `DefaultTransport`; o fetch de mídia usa `egress.NewHTTPClient`, com `Transport` próprio, e continua governado por `AllowLocalEndpoints`). `modelcatalog.Refresh` de `openrouter`/`opencode` no construtor também cai no stub (`/models` → `{"data":[]}`). Como `ollama.NewClient` dispara `go checkAvailability()` (GET `/tags`) e testes existentes de `cmd/server` (`dedicated_providers_test.go`) criam clientes Ollama, os testes com rewrite rodam o corpo em child process (`os.Args[0]` + env) para o processo pai nunca alterar `http.DefaultTransport`; o filho do wiring instala o transporte uma só vez antes dos builders e não o restaura. `cmd/server` não usa `t.Parallel()`; `go test -race ./cmd/server/... -count=1` valida ausência de data races.
7. **E2E não-custom usa a fixture da #35 + builder de produção:** o novo e2e reutiliza os tipos da fixture em `multimodal_integration_test.go` (`v7intPNG`, `v7intMessageRepo`, `v7intStore`, `v7intChannelRepo`, `v7intConversationRepo`, `v7intContactRepo`, `v7intContextRepo`, `v7intBotRepo`, `v7intResponseRepo` — mesmo `package main`), a mesma verificação de URL assinada (`MediaKeyFromURL` + `MediaSigner.Verify`) e acrescenta o rewrite de transporte para o stub da API OpenAI. Usa `registerAIProviderBuilders` + `ProviderEnvConfig{AllowLocalEndpoints: true}` + `SetEnvCredentials(openai)` (não registra provider fake), logo o sucesso com mídia só fica verde com o wiring da Task 12 e com o gate removido (Tasks 5/9). Sem o wiring, o fetch loopback é bloqueado (`fetch_failed`), o corpo não tem `data:` e o retry pós-400 não acontece (`sent == 0`).
8. **Escolha do provider no e2e:** OpenAI nativo (exemplo da spec), via `AIProviderOpenAI`; o `bot` tem `Model` explícito (`gpt-4o-mini`) e `Config.FallbackMessage = "fallback"`. O cenário de degradação usa a URL assinada válida com o media server respondendo 404 (GET realmente tentado, `fetch_failed` → nota `[Anexo image "a.png" não enviado ao modelo: falha ao obter o arquivo.]` e `content` string). O cenário de falha pós-retry usa 400 seguido de 500 com segredo/URL no corpo (ignorado pelo client nativo), asserta `EscalateReason == "AI generation failed"` (pré-fix seria `"AI generation failed: OpenAI completion failed: API error (500)"`), 2 POSTs, 1 GET e nenhum vazamento no output.
9. **`service/bot.go` legado mantém as notas próprias:** o caminho legado não usa `mediamap`; continua com `"[Anexo não enviado ao modelo: mensagem não vinculada à conversa.]"` e `"[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]"`, logs `ai_attachment_degraded` (`reason` `message_unlinked`/`media_out_of_scope`, `message_id` apenas quando UUID canônico via `logMessageIDField`, `conversation_id`, `attachment_id`) e `media.SafeFilename`. Só a condição de provider é removida. A assinatura usa `s.mediaSigner.SignURL` (nil-safe); produção já chama `botService.SetMediaSigner(...)` em `main.go`.
10. **Escalonamento em `bot.go`:** `reason` deixa de ser variável e passa a literal `"AI generation failed"` no retorno de erro de `provider.Complete`; `TestBot` (`bot.go:999`) não é alterado.
11. **Sem colisão com testes existentes:** `generate_ai_response_input_logs_test.go` e `generate_ai_response_input_scope_test.go` passam a exigir o comportamento novo para não-custom (logs sanitizados sem `not_forwarded`; anexo encaminhado com URL assinada e audit durável). Testes que passavam `signer == nil` para não-custom só fazem sentido em URLs fora de escopo/ausentes (o `SignURL` é nil-safe, mas as asserções de `exp=`/`sig=` exigem signer nos cenários de encaminhamento).
12. **Nenhum log `ai_attachment_not_forwarded_non_custom` restante em `*.go`:** o gate final verifica `git grep` em arquivos Go; menções históricas em `docs/superpowers/**` (specs/planos anteriores) não são editadas.

---

## Arquivos da G (lista completa e definitiva)

| Arquivo | Ação | Task |
|---|---|---|
| `internal/application/usecase/generate_ai_response_input_forwarding_test.go` | Criar | 1 |
| `internal/application/usecase/generate_ai_response_input_logs_test.go` | Modificar | 2 |
| `internal/application/usecase/generate_ai_response_input_unlinked_test.go` | Modificar | 3 |
| `internal/application/usecase/generate_ai_response_input_scope_test.go` | Modificar | 4 |
| `internal/application/usecase/multimodal_input.go` | Modificar | 5 |
| `internal/application/usecase/generate_ai_response_multimodal_escalation_test.go` | Criar | 6 |
| `internal/application/usecase/generate_ai_response.go` | Modificar | 7 |
| `internal/application/service/bot_multimodal_test.go` | Modificar | 8 |
| `internal/application/service/bot.go` | Modificar | 9 |
| `cmd/server/native_egress_wiring_test.go` | Criar | 10 |
| `cmd/server/multimodal_noncustom_integration_test.go` | Criar | 11 |
| `cmd/server/main.go` | Modificar | 12 |

Não alterar: qualquer arquivo de `internal/adapters/ai/**`, `internal/application/service/ai_credentials.go`, `internal/api/**`, `internal/infrastructure/**`, testes existentes fora dos listados (`bot_test.go`, `generate_ai_response_output_*_test.go`, `multimodal_integration_test.go`), `web/admin/**`.

---

## Rastreabilidade requisitos → tasks

| Requisito/Teste da spec G | Tasks |
|---|---|
| 1. Gate do use case: `prepareInputMessages` carrega/escopa/assina para todos; `rejectedInputNotes` estendida; remover log `ai_attachment_not_forwarded_non_custom`; atualizar `generate_ai_response_input_logs_test.go` | 1, 2, 3, 4, 5 |
| Testes: forward para cada provider não-custom (6 tipos); notas de rejeição (mensagem não vinculada; mídia fora de escopo; mensagem ausente inalterada) para não-custom; substituição dos testes de `not_forwarded` | 1 (novos), 2 (logs), 3 (unlinked), 4 (scope) |
| 2. Gate legado (`service/bot.go:576–581`): forwards para todos; notas/logs; atualizar `bot_multimodal_test.go:151` (e o subteste `:261–284`) | 8, 9 |
| 3. Wiring de egress (M2): seis builders encaminham `AllowLocalEndpoints` do snapshot; default restritivo sem snapshot; teste do wiring real (builder → client → política) | 10, 12 |
| 4. E2E não-custom em `cmd/server/`: fluxo completo (mensagem com anexo → use case → adapter nativo → resposta) com sucesso de mídia e degradação de fetch | 11, 12 (e 5/9 para o gate) |
| 5. Escalonamento sem vazamento (M4): `generate_ai_response.go:242–245` e `service/bot.go:641–644` sem URL/credencial/mídia, inclusive retry falho; testes dedicados | 6, 7 (use case), 8, 9 (legado), 11 (e2e pós-retry) |
| 6. Inalterado: audit com URLs duráveis, vínculo (`FindMessageConversationID`), mensagens ausentes/não vinculadas, texto-only, saída custom-only | Asserções das Tasks 2, 3, 4, 8, 11 (e suítes existentes no Gate final) |
| Critérios de aceite: `go test ./internal/application/... ./cmd/server/... -count=1` verde; lint limpo/fallback; nenhum log `not_forwarded`; e2e não-custom verde | Gate final |

---

## Phase 1: Gate do use case — testes de forward/notas/logs e implementação

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free. Tasks 1–5 são sequenciais (mesmo pacote `internal/application/usecase`).

### Task 1: `generate_ai_response_input_forwarding_test.go` — forward para os seis providers não-custom e notas de rejeição

**Depends on:** []

**Files:**
- Create: `internal/application/usecase/generate_ai_response_input_forwarding_test.go` — the one file this task writes.

**Verify:** `go test ./internal/application/usecase -run '^TestGenerateAIResponse_MultimodalInput_(ForwardsAttachmentsToAllNonCustomProviders|RejectedNotesExtendedToNonCustom)$' -count=1` — expected FAIL: os subtests não-custom de forward recebem `Attachments` vazio (gate ainda ativo); os casos `foreign_conversation` e `media_out_of_scope` de `RejectedNotesExtendedToNonCustom` esperam a nota e recebem somente `"analise"`; `missing_message` já passa. O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mmSetup`, `mmProvider`, `mmMessageRepo`, `mmBot`, `mmInput`, `newMMStore` (helpers existentes em `generate_ai_response_multimodal_*_test.go`), `service.CompletionResponse`, `entity.MessageAttachment`, `storage.NewMediaSigner`, `media.ScopedInputURL` (via use case).
- Produces: constantes/variável de pacote `mmScopedMediaURL` e `mmNonCustomProviders` (usadas pela Task 6) e os contratos comportamentais de forward/notas para OpenAI, Anthropic, OpenRouter, Ollama, OpenCode Go e OpenCode Zen. A Task 6 reutiliza `mmNonCustomProviders`.

- [ ] **Step 1: Write the test file**

```go
package usecase_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const mmScopedMediaURL = "https://api.test/api/v1/media/attachments/tenant-1/a.png"

var mmNonCustomProviders = []entity.AIProviderType{
	entity.AIProviderOpenAI,
	entity.AIProviderAnthropic,
	entity.AIProviderOpenRouter,
	entity.AIProviderOllama,
	entity.AIProviderOpenCodeGo,
	entity.AIProviderOpenCodeZen,
}

func TestGenerateAIResponse_MultimodalInput_ForwardsAttachmentsToAllNonCustomProviders(t *testing.T) {
	for _, provider := range mmNonCustomProviders {
		t.Run(string(provider), func(t *testing.T) {
			repo := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {
				ID: "msg-1", ConversationID: "conv-1",
				Attachments: []*entity.MessageAttachment{{
					ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png",
					URL: mmScopedMediaURL, SizeBytes: 12,
				}},
			}}}
			p := &mmProvider{name: provider, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
			uc, audit := mmSetup(t, "webchat", repo, p, newMMStore(),
				storage.NewMediaSigner("secret", "https://api.test", time.Hour))
			in := mmInput()
			in.Bot = mmBot(provider)
			_, err := uc.Execute(context.Background(), in)
			require.NoError(t, err)
			require.NotNil(t, p.lastReq)
			require.GreaterOrEqual(t, len(p.lastReq.Messages), 2)
			last := p.lastReq.Messages[len(p.lastReq.Messages)-1]
			require.Equal(t, "user", last.Role)
			assert.Equal(t, "analise", last.Content)
			require.Len(t, last.Attachments, 1)
			att := last.Attachments[0]
			assert.Equal(t, "att-1", att.ID)
			assert.Equal(t, "image", att.Type)
			assert.Equal(t, "image/png", att.MimeType)
			assert.Equal(t, "a.png", att.Filename)
			assert.Equal(t, int64(12), att.SizeBytes)
			assert.Contains(t, att.URL, "exp=")
			assert.Contains(t, att.URL, "sig=")
			assert.NotEqual(t, mmScopedMediaURL, att.URL)
			for _, m := range p.lastReq.Messages[:len(p.lastReq.Messages)-1] {
				assert.Empty(t, m.Attachments, "histórico não carrega anexos")
			}
			require.NotNil(t, audit.last)
			promptJSON, err := json.Marshal(audit.last.Prompt["messages"])
			require.NoError(t, err)
			assert.Contains(t, string(promptJSON), mmScopedMediaURL)
			assert.NotContains(t, string(promptJSON), "sig=")
			assert.NotContains(t, string(promptJSON), "exp=")
		})
	}
}

func TestGenerateAIResponse_MultimodalInput_RejectedNotesExtendedToNonCustom(t *testing.T) {
	cases := []struct {
		name     string
		repo     *mmMessageRepo
		wantNote string
	}{
		{
			name: "foreign_conversation",
			repo: &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {
				ID: "msg-1", ConversationID: "other-conv",
				Attachments: []*entity.MessageAttachment{{
					ID: "att-1", Type: "image", MimeType: "image/png", Filename: "f.png", URL: mmScopedMediaURL,
				}},
			}}},
			wantNote: "[Anexo não enviado ao modelo: mensagem não pertence à conversa atual.]",
		},
		{
			name: "media_out_of_scope",
			repo: &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {
				ID: "msg-1", ConversationID: "conv-1",
				Attachments: []*entity.MessageAttachment{{
					ID: "att-1", Type: "image", MimeType: "image/png", Filename: "f.png",
					URL: "https://api.test/api/v1/media/attachments/other/x.png",
				}},
			}}},
			wantNote: "[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]",
		},
		{
			name: "missing_message",
			repo: &mmMessageRepo{},
		},
	}
	for _, provider := range mmNonCustomProviders {
		for _, tc := range cases {
			t.Run(string(provider)+"/"+tc.name, func(t *testing.T) {
				p := &mmProvider{name: provider, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
				uc, _ := mmSetup(t, "webchat", tc.repo, p, newMMStore(),
					storage.NewMediaSigner("secret", "https://api.test", time.Hour))
				in := mmInput()
				in.Bot = mmBot(provider)
				_, err := uc.Execute(context.Background(), in)
				require.NoError(t, err)
				require.NotNil(t, p.lastReq)
				require.NotEmpty(t, p.lastReq.Messages)
				last := p.lastReq.Messages[len(p.lastReq.Messages)-1]
				assert.Empty(t, last.Attachments)
				want := "analise"
				if tc.wantNote != "" {
					want += "\n" + tc.wantNote
				}
				assert.Equal(t, want, last.Content)
			})
		}
	}
}
```

- [ ] **Step 2: Run the new tests and record the failing baseline**

Run: `go test ./internal/application/usecase -run '^TestGenerateAIResponse_MultimodalInput_(ForwardsAttachmentsToAllNonCustomProviders|RejectedNotesExtendedToNonCustom)$' -count=1`

Expected: FAIL nos subtests de forward (todos os 6 providers: `last.Attachments` vazio) e nos casos `foreign_conversation`/`media_out_of_scope` (conteúdo sem nota); `missing_message` e o caso de forward do provider custom não existem aqui.

### Task 2: `generate_ai_response_input_logs_test.go` — remover expectativas do log `not_forwarded`

**Depends on:** [1]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response_input_logs_test.go:27–38,82–89,112–122` — the one file this task writes.

**Verify:** `go test ./internal/application/usecase -run '^TestGenerateAIResponse_(MultimodalInput_Logs|HostileMessageIDNotLogged)$' -count=1` — expected FAIL nos dois testes: o cenário não-custom ainda não emite `ai_attachment_degraded` para o anexo `att-3` (`in5`) / `att-2` (`nonCustomRepo`), porque o child process só emite o evento legado de não encaminhamento para esse anexo. O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mmSetup`, `mmInput`, `mmBot`, `mmMessageRepo`, `newMMStore`, `TestGenerateAIResponse_MultimodalInput_Logs`/`TestGenerateAIResponse_HostileMessageIDNotLogged` (existentes; child process via `AI_USECASE_INPUT_LOG_CHILD`/`AI_USECASE_HOSTILE_MSGID_CHILD`).
- Produces: expectativas positivas do evento de degradação do anexo não-custom: `ai_attachment_degraded` com `reason=media_out_of_scope` e `attachment_id` `att-3` (teste de logs) / `att-2` (teste de message_id hostil), comprovando o caminho novo sem mencionar o nome do log removido nos arquivos de teste.

- [ ] **Step 1: Substituir a expectativa do log removido pela asserção positiva do anexo não-custom**

Em `TestGenerateAIResponse_MultimodalInput_Logs`, trocar o bloco `for _, want := range []string{...}` (`:27–38`) por:

```go
		for _, want := range []string{
			`"msg":"ai_attachment_message_lookup_failed"`,
			`"msg":"ai_attachment_message_missing"`,
			`"msg":"ai_attachment_message_unlinked"`,
			`"msg":"ai_attachment_degraded"`,
			`"reason":"media_out_of_scope"`,
			`"reason":"link_lookup_failed"`,
		} {
			assert.Contains(t, string(b), want)
		}
		// Non-custom scenario (in5): its attachment degrades with its own id.
		assert.Regexp(t,
			`"msg":"ai_attachment_degraded"[^\n]*"reason":"media_out_of_scope"[^\n]*"attachment_id":"att-3"`,
			string(b))
```

Trocar o comentário do cenário `in5` (`:82`) por:

```go
	// Non-custom provider with an out-of-scope attachment degrades with a
	// sanitized media_out_of_scope log and stays without attachments.
```

Manter o cenário `p5` como está (`mmProvider{name: entity.AIProviderOpenAI...}`, repo com `https://api.test/a.png`, `mmSetup(..., newMMStore(), nil)`): a URL não é de mídia escopada, então `ScopedInputURL` devolve `allowed=false` e o path não toca o signer nulo.

- [ ] **Step 2: Substituir a expectativa do log removido pela asserção positiva do anexo não-custom no teste de message_id hostil**

Em `TestGenerateAIResponse_HostileMessageIDNotLogged`, trocar o bloco `for _, want := range []string{...}` (`:112–122`) por:

```go
		for _, want := range []string{
			`"msg":"ai_attachment_message_repo_unconfigured"`,
			`"msg":"ai_attachment_message_missing"`,
			`"msg":"ai_attachment_message_unlinked"`,
			`"msg":"ai_attachment_degraded"`,
			`"msg":"ai_attachment_message_lookup_failed"`,
			`"msg":"ai_output_attachment_skipped"`,
			`"msg":"ai_output_attachment_rejected"`,
			`"msg":"ai_response_audit_failed"`,
		} {
			assert.Contains(t, out, want)
		}
		// Non-custom scenario (nonCustomRepo): attachment_id identifies its event.
		assert.Regexp(t,
			`"msg":"ai_attachment_degraded"[^\n]*"reason":"media_out_of_scope"[^\n]*"attachment_id":"att-2"`,
			out)
```

- [ ] **Step 3: Run the logs tests and record the failing baseline**

Run: `go test ./internal/application/usecase -run '^TestGenerateAIResponse_(MultimodalInput_Logs|HostileMessageIDNotLogged)$' -count=1`

Expected: FAIL — o cenário não-custom ainda não loga `ai_attachment_degraded` para `att-3`/`att-2` até a Task 5.

### Task 3: `generate_ai_response_input_unlinked_test.go` — nota de mensagem desvinculada para não-custom

**Depends on:** [2]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response_input_unlinked_test.go:67–73` — the one file this task writes.

**Verify:** `go test ./internal/application/usecase -run '^TestGenerateAIResponse_MultimodalInput_Unlinked' -count=1` — expected FAIL em `TestGenerateAIResponse_MultimodalInput_UnlinkedDoesNotRevealAttachments/openai`: com a mensagem de outra conversa, o não-custom ainda recebe `baseline` sem a nota (gate em `:61`). O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mmSetup`, `mmProvider`, `mmMessageRepo`, `mmBot`, `mmInput`, `newMMStore`, `generate_ai_response_multimodal_fakes_test.go`.
- Produces: asserção única (custom e openai) de que a nota `[Anexo não enviado ao modelo: mensagem não pertence à conversa atual.]` é acrescentada à última mensagem sem afetar o histórico; nenhum anexo/metadata estrangeira entra no request e `FindByID` não é chamado.

- [ ] **Step 1: Estender a nota ao branch não-custom**

Trocar o bloco final do loop (`:67–73`):

```go
			if provider == entity.AIProviderCustom {
				last := len(with.Messages) - 1
				assert.Equal(t, baseline.Messages[last].Content+"\n"+note, with.Messages[last].Content)
				assert.Equal(t, baseline.Messages[:last], with.Messages[:last])
			} else {
				assert.Equal(t, baseline, with, "non-custom keeps the original text-only prompt")
			}
```

por:

```go
			last := len(with.Messages) - 1
			assert.Equal(t, baseline.Messages[last].Content+"\n"+note, with.Messages[last].Content)
			assert.Equal(t, baseline.Messages[:last], with.Messages[:last])
```

- [ ] **Step 2: Run the unlinked tests and record the failing baseline**

Run: `go test ./internal/application/usecase -run '^TestGenerateAIResponse_MultimodalInput_Unlinked' -count=1`

Expected: FAIL em `...UnlinkedDoesNotRevealAttachments/openai` (conteúdo esperado com nota, recebido sem); `.../custom`, `...UnlinkedSkipsAudit` e o caso de anexo ausente continuam passando.

### Task 4: `generate_ai_response_input_scope_test.go` — cenário não-custom passa a encaminhar anexo do escopo

**Depends on:** [3]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response_input_scope_test.go:59–69` — the one file this task writes.

**Verify:** `go test ./internal/application/usecase -run '^TestGenerateAIResponse_MultimodalInput_LookupFailureScopeAndNonCustom$' -count=1` — expected FAIL no final do teste: o cenário `nonCustom` espera 1 anexo assinado no request e audit com URL durável sem assinatura; hoje recebe `Attachments` vazio. O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mmSetup`, `mmProvider`, `mmMessageRepo`, `mmBot`, `mmInput`, `newMMStore`, `storage.NewMediaSigner`, `encoding/json`.
- Produces: cenário não-custom do teste de escopo com URL escopada (`https://api.test/api/v1/media/attachments/tenant-1/a.png`), signer não nulo e asserções de encaminhamento assinado + audit durável.

- [ ] **Step 1: Atualizar o cenário não-custom**

Trocar o bloco `nonCustom` (`:59–69`) por:

```go
	nonCustom := &mmProvider{name: entity.AIProviderOpenAI, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	repo := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://api.test/api/v1/media/attachments/tenant-1/a.png"}}}}}
	unc, audit := mmSetup(t, "webchat", repo, nonCustom, newMMStore(), storage.NewMediaSigner("secret", "https://api.test", time.Hour))
	inc := mmInput()
	inc.Bot = mmBot(entity.AIProviderOpenAI)
	_, err = unc.Execute(context.Background(), inc)
	require.NoError(t, err)
	require.NotEmpty(t, nonCustom.lastReq.Messages)
	last := nonCustom.lastReq.Messages[len(nonCustom.lastReq.Messages)-1]
	require.Len(t, last.Attachments, 1)
	assert.Equal(t, "att-1", last.Attachments[0].ID)
	assert.Contains(t, last.Attachments[0].URL, "sig=")
	assert.Contains(t, last.Attachments[0].URL, "exp=")
	body, err := json.Marshal(audit.last.Prompt)
	require.NoError(t, err)
	assert.Contains(t, string(body), "https://api.test/api/v1/media/attachments/tenant-1/a.png")
	assert.NotContains(t, string(body), "sig=")
	assert.NotContains(t, string(body), "exp=")
```

- [ ] **Step 2: Run the scope test and record the failing baseline**

Run: `go test ./internal/application/usecase -run '^TestGenerateAIResponse_MultimodalInput_LookupFailureScopeAndNonCustom$' -count=1`

Expected: FAIL em `require.Len(t, last.Attachments, 1)` (recebido 0 até a Task 5); as asserções anteriores de lookup/escopo (custom) continuam passando.

### Task 5: `multimodal_input.go` — remover o gate custom e o log `not_forwarded`

**Depends on:** [4]

**Files:**
- Modify: `internal/application/usecase/multimodal_input.go:46–52,58–64,92–123` — the one file this task writes.

**Verify:**
- `go test ./internal/application/usecase -run '^TestGenerateAIResponse_(MultimodalInput|HostileMessageID)' -count=1` — expected PASS (fecha o vermelho das Tasks 1–4; `GenerateAIResponse` do helper).
- `go test ./internal/application/usecase/... -count=1` — expected PASS (suíte do pacote).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `media.ScopedInputURL`, `uc.mediaSigner.SignURL`, `uc.mediaBase`, `uc.messageRepo`, `entity.AIProviderType` (não mais condicionado a `custom`), `logger`/`zap`.
- Produces: `prepareInputMessages` processa anexos da mensagem atual para qualquer provider; `rejectedInputNotes` recebe as notas de mensagem não vinculada e mídia fora de escopo para qualquer provider; `ai_attachment_message_repo_unconfigured` é logado para qualquer provider quando `messageRepo == nil`; o log `ai_attachment_not_forwarded_non_custom` deixa de existir. `preparedInput.auditMessages`/`requestMessages`/`messageLinkRejected` e o restante do fluxo (ausente, vínculo, audit) ficam iguais.

- [ ] **Step 1: Remover a condição custom do aviso de repositório não configurado**

Trocar o bloco `:46–52` por:

```go
	messageLinkRejected := false
	// Until SetMultimodalDeps wires the multimodal dependencies, every bot
	// keeps the existing text-only path: no repository means no attachments
	// loaded.
	if input.MessageID != "" && uc.messageRepo == nil {
		logger.Warn("ai_attachment_message_repo_unconfigured",
			append(logMessageIDField(input.MessageID), zap.String("conversation_id", conversation.ID))...)
	}
```

- [ ] **Step 2: Estender a nota de mensagem não vinculada a todos os providers**

Trocar a função `unlinked` (`:58–64`) por:

```go
		unlinked := func() {
			messageLinkRejected = true
			logger.Warn("ai_attachment_message_unlinked", fields...)
			rejectedInputNotes = append(rejectedInputNotes, "[Anexo não enviado ao modelo: mensagem não pertence à conversa atual.]")
		}
```

- [ ] **Step 3: Remover o gate de carregamento/assinatura e o log `not_forwarded`**

Trocar o bloco `if msg != nil { ... }` (`:92–123`) por:

```go
		if msg != nil {
			for _, att := range msg.Attachments {
				if att == nil {
					continue
				}
				base := service.MediaAttachment{
					ID: att.ID, Type: att.Type, MimeType: att.MimeType, Filename: att.Filename,
					SizeBytes: att.SizeBytes,
				}
				durable, allowed := media.ScopedInputURL(att.URL, uc.mediaBase, input.TenantID, string(channel.Type), channel.ID)
				if !allowed {
					rejectedInputNotes = append(rejectedInputNotes, "[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]")
					logger.Warn("ai_attachment_degraded", append(fields,
						zap.String("reason", "media_out_of_scope"), zap.String("attachment_id", att.ID))...)
					continue
				}
				audit := base
				audit.URL = durable
				auditAttachments = append(auditAttachments, audit)
				signed := base
				signed.URL = uc.mediaSigner.SignURL(durable)
				requestAttachments = append(requestAttachments, signed)
			}
		}
```

Manter intactos: `logMessageIDField`, `appendResponseNotes`, o tratamento de `FindMessageConversationID`/`FindByID`/ausência/erro operacional, a aplicação de `auditAttachments` e `rejectedInputNotes` em `auditMessages`/`requestMessages` (`:126–142`).

- [ ] **Step 4: Rodar a suíte do pacote**

Run: `go test ./internal/application/usecase/... -count=1`

Expected: PASS.

---

## Phase 2: Escalonamento sem vazamento no use case (M4)

> **Execution:** non-blocking — level 2. Tasks 6–7 sequenciais (mesmo pacote `internal/application/usecase`).

### Task 6: `generate_ai_response_multimodal_escalation_test.go` — falha do provider sem vazamento

**Depends on:** [5]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_multimodal_escalation_test.go` — the one file this task writes.

**Verify:** `go test ./internal/application/usecase -run '^TestGenerateAIResponse_MultimodalEscalationDoesNotLeakProviderError$' -count=1` — expected FAIL nos subtests não-custom (`openai`, `anthropic`, `openrouter`, `ollama`, `opencode-go`, `opencode-zen`): `EscalateReason` recebe `": " + err.Error()` e expõe URL/credencial/mídia; o subtest `custom` já passa. O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mmNonCustomProviders` (Task 1), `mmProvider`, `mmBot`, `mmLinkedRepo`, `mmInput`, `newMMStore`, `mmSetup`, `encoding/json`, `errors`, `entity.AIProviderCustom`.
- Produces: contrato executável do M4 no use case: para todos os providers, erro do adapter com URL/credencial/filename/data URL no texto não aparece em `GenerateAIResponseOutput`; `ShouldEscalate=true`, `Response=FallbackMessage`, `EscalateReason == "AI generation failed"`, sem audit.

- [ ] **Step 1: Write the test file**

```go
package usecase_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_MultimodalEscalationDoesNotLeakProviderError(t *testing.T) {
	secretErr := errors.New(`POST https://api.openai.com/v1/chat/completions failed: key sk-secret-credential file a.png data:image/png;base64,QUJD`)
	for _, provider := range append([]entity.AIProviderType{entity.AIProviderCustom}, mmNonCustomProviders...) {
		t.Run(string(provider), func(t *testing.T) {
			p := &mmProvider{name: provider, err: secretErr}
			uc, audit := mmSetup(t, "webchat", mmLinkedRepo(), p, newMMStore(), nil)
			in := mmInput()
			in.Bot = mmBot(provider)
			in.Bot.Config.FallbackMessage = "fallback"
			out, err := uc.Execute(context.Background(), in)
			require.NoError(t, err)
			require.NotNil(t, out)
			assert.True(t, out.ShouldEscalate)
			assert.Equal(t, "fallback", out.Response)
			assert.Equal(t, "AI generation failed", out.EscalateReason)
			raw, err := json.Marshal(out)
			require.NoError(t, err)
			for _, forbidden := range []string{
				"api.openai.com", "sk-secret-credential", "a.png", "data:image/png",
			} {
				assert.NotContains(t, string(raw), forbidden)
			}
			assert.Nil(t, audit.last, "falha do adapter não persiste auditoria")
		})
	}
}
```

- [ ] **Step 2: Run the escalation test and record the failing baseline**

Run: `go test ./internal/application/usecase -run '^TestGenerateAIResponse_MultimodalEscalationDoesNotLeakProviderError$' -count=1`

Expected: FAIL nos 6 subtests não-custom (`EscalateReason` = `"AI generation failed: POST https://api.openai.com/... sk-secret-credential ..."`); `custom` passa.

### Task 7: `generate_ai_response.go` — M4: remover append de `err.Error()`

**Depends on:** [6]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response.go:236–247` — the one file this task writes.

**Verify:**
- `go test ./internal/application/usecase -run '^TestGenerateAIResponse_MultimodalEscalationDoesNotLeakProviderError$' -count=1` — expected PASS.
- `go test ./internal/application/usecase/... -count=1` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `bot.Config.FallbackMessage`.
- Produces: em erro de `provider.Complete`, `output.Response = bot.Config.FallbackMessage`, `output.Confidence = 0`, `output.ShouldEscalate = true`, `output.EscalateReason = "AI generation failed"` (sem `err.Error()`) para todos os providers; resto de `Execute` inalterado (inclusive saída restrita a custom em `:266–285` e `customGenerationSlot` em `:159`).

- [ ] **Step 1: Remover o append condicional do erro**

Trocar o bloco `if err != nil { ... }` de `provider.Complete` (`:237–247`) por:

```go
	if err != nil {
		// Use fallback message if AI fails; the reason never carries the
		// adapter error so URL, credential or media never surface.
		output.Response = bot.Config.FallbackMessage
		output.Confidence = 0.0
		output.ShouldEscalate = true
		output.EscalateReason = "AI generation failed"
		return output, nil
	}
```

- [ ] **Step 2: Run the use case suite**

Run: `go test ./internal/application/usecase/... -count=1`

Expected: PASS.

---

## Phase 3: Caminho legado (`service/bot.go`) — gate, notas/logs e M4

> **Execution:** non-blocking — level 3. Tasks 8–9 sequenciais (mesmo pacote `internal/application/service`); independentes do pacote do use case (podem rodar em paralelo às Phases 1–2).

### Task 8: `bot_multimodal_test.go` — não-custom encaminha, notas/logs e escalonamento sem vazamento

**Depends on:** []

**Files:**
- Modify: `internal/application/service/bot_multimodal_test.go:3–19,21–25,47–98,146–178,180–233,235–285` (e testes hostil e `LegacyRetryFailed` ao final) — the one file this task writes.

**Verify:** `go test ./internal/application/service -run '^TestProcessAIMessage_Multimodal' -count=1` — expected FAIL:
- `LegacyNonCustomForwards`: o child emite `ai_attachment_not_forwarded_non_custom` (evento inesperado) e o request não tem anexo;
- `LegacyNonCustomUnlinkedConversationDegrades` e `LegacyNonCustomOutOfScopeDegrades`: o child loga `not_forwarded` em vez de `ai_attachment_degraded` (`message_unlinked`/`media_out_of_scope`);
- `LegacyHostileMessageIDNotLogged`: o caminho custom ainda loga `ai_attachment_degraded` com o `message_id` hostil cru e o evento contém `message_id`;
- `EscalationDoesNotLeakProviderError/openai`: `EscalateReason` inclui `": " + err.Error()`;
- `LegacyRetryFailed`: sem anexo não ocorre o segundo envio; após a Task 9 exigir dois envios (imagem → só texto) e fallback sanitizado. A Task 11 verifica o mesmo contrato no wire com o adapter real.
- Passam no baseline vermelho: `LegacyCustomGetsSignedAttachments`, `LegacyUnlinkedConversationDegrades` (custom), `LegacyOutOfScopeDegrades` (custom), `TextOnlyPayloadByteIdentical` (ambos os subtests), `EscalationDoesNotLeakProviderError/custom`.
O vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `captureWarnLogs`, `assertLegacyDegradationLogs`, `legacyBaselineJSON`, `legacyValidAttachment`, `legacyConversation`, `legacyCustomBot`, `legacyNoteUnlinked`, `legacyNoteOutOfScope`, `mockAIProvider`, `newTestBotService`, `service.SetCustomProviderBuilder`, `storage.NewMediaSigner`, `entity.*`, `encoding/json`, `errors`.
- Produces: cobertura do caminho legado para não-custom (forward assinado + filename sanitizado; notas/logs de mensagem desvinculada e mídia fora de escopo; texto-only sem anexos byte-idêntico nos dois providers), do `message_id` canônico nos logs de degradação (UUID válido presente; identificador hostil omitido) e do M4 no legado (custom e openai). Reutiliza helpers `runLegacyUnlinkedDegrades`/`runLegacyOutOfScopeDegrades` chamados por testes top-level (evita child process aninhado em `captureWarnLogs`).

- [ ] **Step 1: Adicionar o import `errors`**

No bloco de imports de `bot_multimodal_test.go`, acrescentar:

```go
	"errors"
```

- [ ] **Step 2: Substituir `LegacyNonCustomDoesNotForward` por `LegacyNonCustomForwards`**

Trocar o teste `TestProcessAIMessage_Multimodal_LegacyNonCustomDoesNotForward` (`:146–178`) por:

```go
func TestProcessAIMessage_Multimodal_LegacyNonCustomForwards(t *testing.T) {
	if events, inParent := captureWarnLogs(t); inParent {
		assert.Empty(t, events, "forward para não-custom não emite log de não encaminhamento")
		return
	}
	ctx := context.Background()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: entity.AIProviderOpenAI, available: true}
	factory.Register(mock)
	svc := newTestBotService(NewMockBotRepository(), nil, factory)
	svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", "msg-1"))
	bot := entity.NewBot("tenant-1", "OpenAI", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	message := &entity.Message{
		ID: "msg-1", ConversationID: "conv-1", Content: "hi",
		Attachments: []*entity.MessageAttachment{legacyValidAttachment()},
	}
	_, err := svc.processAIMessage(ctx, message, legacyConversation("conv-1"), bot, &entity.ConversationContext{})
	require.NoError(t, err)
	require.NotNil(t, mock.lastReq)
	assert.Equal(t, "msg-1", mock.lastReq.MessageID)
	last := mock.lastReq.Messages[len(mock.lastReq.Messages)-1]
	require.Len(t, last.Attachments, 1)
	att := last.Attachments[0]
	assert.Equal(t, "att-1", att.ID)
	assert.Equal(t, "image", att.Type)
	assert.Equal(t, "image/png", att.MimeType)
	assert.Equal(t, "bad__name.png", att.Filename)
	assert.Equal(t, int64(10), att.SizeBytes)
	assert.Contains(t, att.URL, "exp=")
	assert.Contains(t, att.URL, "sig=")
	assert.Equal(t, "hi", last.Content)
	for _, m := range mock.lastReq.Messages[:len(mock.lastReq.Messages)-1] {
		assert.Empty(t, m.Attachments, "histórico não carrega anexos")
	}
}
```

- [ ] **Step 3: Cobrir mensagem desvinculada e mídia fora de escopo para não-custom**

Adicionar junto às constantes `legacy*` (`:21–25`):

```go
const legacyMessageUUID = "3f2504e0-4f89-11d3-9a0c-0305e82c3828"
```

Em `assertLegacyDegradationLogs` (`:78–98`), trocar `"message_id": "msg-1"` por `"message_id": legacyMessageUUID`.

Trocar `TestProcessAIMessage_Multimodal_LegacyUnlinkedConversationDegrades` (`:180–205`) e `TestProcessAIMessage_Multimodal_LegacyOutOfScopeDegrades` (`:207–233`) por helpers + quatro testes top-level; os helpers usam `legacyMessageUUID` em `AddUserMessage` e `entity.Message.ID` (os logs de degradação comprovam o UUID canônico; o identificador hostil é coberto pelo teste adicional abaixo):

```go
func runLegacyUnlinkedDegrades(t *testing.T, provider entity.AIProviderType) {
	t.Helper()
	if events, inParent := captureWarnLogs(t); inParent {
		assertLegacyDegradationLogs(t, events, "other-conv", "message_unlinked", "att-1")
		return
	}
	ctx := context.Background()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: provider, available: true}
	var bot *entity.Bot
	if provider == entity.AIProviderCustom {
		bot = legacyCustomBot()
		SetCustomProviderBuilder(func(*entity.Bot) AIProvider { return mock })
		t.Cleanup(func() { SetCustomProviderBuilder(nil) })
	} else {
		bot = entity.NewBot("tenant-1", "OpenAI", entity.BotTypeAI, provider, "gpt-4")
		factory.Register(mock)
	}
	svc := newTestBotService(NewMockBotRepository(), nil, factory)
	svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", legacyMessageUUID))
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "other-conv", "older", "msg-0"))
	message := &entity.Message{
		ID: legacyMessageUUID, ConversationID: "conv-1", Content: "hi",
		Attachments: []*entity.MessageAttachment{legacyValidAttachment()},
	}
	_, err := svc.processAIMessage(ctx, message, legacyConversation("other-conv"), bot, &entity.ConversationContext{})
	require.NoError(t, err)
	require.NotNil(t, mock.lastReq)
	last := mock.lastReq.Messages[len(mock.lastReq.Messages)-1]
	assert.Empty(t, last.Attachments)
	assert.Equal(t, "hi"+legacyNoteUnlinked, last.Content)
	assert.NotContains(t, last.Content, "https://")
}

func TestProcessAIMessage_Multimodal_LegacyUnlinkedConversationDegrades(t *testing.T) {
	runLegacyUnlinkedDegrades(t, entity.AIProviderCustom)
}

func TestProcessAIMessage_Multimodal_LegacyNonCustomUnlinkedConversationDegrades(t *testing.T) {
	runLegacyUnlinkedDegrades(t, entity.AIProviderOpenAI)
}

func runLegacyOutOfScopeDegrades(t *testing.T, provider entity.AIProviderType) {
	t.Helper()
	if events, inParent := captureWarnLogs(t); inParent {
		assertLegacyDegradationLogs(t, events, "conv-1", "media_out_of_scope", "att-1", "att-2")
		return
	}
	ctx := context.Background()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: provider, available: true}
	var bot *entity.Bot
	if provider == entity.AIProviderCustom {
		bot = legacyCustomBot()
		SetCustomProviderBuilder(func(*entity.Bot) AIProvider { return mock })
		t.Cleanup(func() { SetCustomProviderBuilder(nil) })
	} else {
		bot = entity.NewBot("tenant-1", "OpenAI", entity.BotTypeAI, provider, "gpt-4")
		factory.Register(mock)
	}
	svc := newTestBotService(NewMockBotRepository(), nil, factory)
	svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", legacyMessageUUID))
	message := &entity.Message{
		ID: legacyMessageUUID, ConversationID: "conv-1", Content: "hi",
		Attachments: []*entity.MessageAttachment{
			{ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://evil.example/api/v1/media/attachments/tenant-1/a.png", SizeBytes: 10},
			{ID: "att-2", Type: "image", MimeType: "image/png", Filename: "b.png", URL: "https://evil.example/api/v1/media/attachments/tenant-1/b.png", SizeBytes: 11},
		},
	}
	_, err := svc.processAIMessage(ctx, message, legacyConversation("conv-1"), bot, &entity.ConversationContext{})
	require.NoError(t, err)
	require.NotNil(t, mock.lastReq)
	last := mock.lastReq.Messages[len(mock.lastReq.Messages)-1]
	assert.Empty(t, last.Attachments)
	assert.Equal(t, "hi"+legacyNoteOutOfScope+legacyNoteOutOfScope, last.Content)
}

func TestProcessAIMessage_Multimodal_LegacyOutOfScopeDegrades(t *testing.T) {
	runLegacyOutOfScopeDegrades(t, entity.AIProviderCustom)
}

func TestProcessAIMessage_Multimodal_LegacyNonCustomOutOfScopeDegrades(t *testing.T) {
	runLegacyOutOfScopeDegrades(t, entity.AIProviderOpenAI)
}

func TestProcessAIMessage_Multimodal_LegacyHostileMessageIDNotLogged(t *testing.T) {
	if events, inParent := captureWarnLogs(t); inParent {
		require.Len(t, events, 1)
		assert.Equal(t, map[string]any{
			"level":           "warn",
			"msg":             "ai_attachment_degraded",
			"reason":          "media_out_of_scope",
			"attachment_id":   "att-1",
			"conversation_id": "conv-1",
		}, events[0])
		raw, err := json.Marshal(events)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "message_id")
		assert.NotContains(t, string(raw), "signed-secret-credential")
		assert.NotContains(t, string(raw), "https://api.test")
		return
	}
	ctx := context.Background()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: entity.AIProviderCustom, available: true}
	SetCustomProviderBuilder(func(*entity.Bot) AIProvider { return mock })
	t.Cleanup(func() { SetCustomProviderBuilder(nil) })
	svc := newTestBotService(NewMockBotRepository(), nil, factory)
	svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
	const hostile = "https://api.test/api/v1/media/x.png?sig=signed-secret-credential"
	require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", hostile))
	message := &entity.Message{
		ID: hostile, ConversationID: "conv-1", Content: "hi",
		Attachments: []*entity.MessageAttachment{{
			ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png",
			URL: "https://api.test/a.png",
		}},
	}
	_, err := svc.processAIMessage(ctx, message, legacyConversation("conv-1"), legacyCustomBot(), &entity.ConversationContext{})
	require.NoError(t, err)
	require.NotNil(t, mock.lastReq)
}
```

- [ ] **Step 4: Trocar o subteste não-custom com anexo do teste de payload texto-only**

Em `TestProcessAIMessage_Multimodal_TextOnlyPayloadByteIdentical`, trocar o subteste `"non-custom with valid attachment"` (`:261–284`) por:

```go
	t.Run("non-custom text-only without attachments", func(t *testing.T) {
		factory := NewAIProviderFactory()
		mock := &mockAIProvider{name: entity.AIProviderOpenAI, available: true}
		factory.Register(mock)
		svc := newTestBotService(NewMockBotRepository(), nil, factory)
		svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
		require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", "msg-1"))
		bot := entity.NewBot("tenant-1", "OpenAI", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		expected := legacyBaselineJSON(t, svc, bot, "conv-1", "hi")
		message := &entity.Message{ID: "msg-1", ConversationID: "conv-1", Content: "hi"}
		_, err := svc.processAIMessage(ctx, message, legacyConversation("conv-1"), bot, &entity.ConversationContext{})
		require.NoError(t, err)
		require.NotNil(t, mock.lastReq)
		assert.Equal(t, "msg-1", mock.lastReq.MessageID)
		got, err := json.Marshal(mock.lastReq)
		require.NoError(t, err)
		assert.Equal(t, string(expected), string(got))
		assert.NotContains(t, string(got), `"attachments"`)
		assert.NotContains(t, string(got), "message_id")
		assert.NotContains(t, string(got), "msg-1")
	})
```

Manter intacto o subteste `"custom text-only without attachments"` (`:238–259`). O forward não-custom com anexo passa a ser coberto por `LegacyNonCustomForwards`.

- [ ] **Step 5: Adicionar o teste de escalonamento sem vazamento (M4 legado)**

Acrescentar ao final do arquivo:

```go
func TestProcessAIMessage_Multimodal_EscalationDoesNotLeakProviderError(t *testing.T) {
	secretErr := errors.New(`POST https://api.openai.com/v1/chat/completions failed: key sk-secret-credential file a.png`)
	for _, provider := range []entity.AIProviderType{entity.AIProviderCustom, entity.AIProviderOpenAI} {
		t.Run(string(provider), func(t *testing.T) {
			ctx := context.Background()
			factory := NewAIProviderFactory()
			mock := &mockAIProvider{name: provider, available: true, err: secretErr}
			var bot *entity.Bot
			if provider == entity.AIProviderCustom {
				bot = legacyCustomBot()
				SetCustomProviderBuilder(func(*entity.Bot) AIProvider { return mock })
				t.Cleanup(func() { SetCustomProviderBuilder(nil) })
			} else {
				bot = entity.NewBot("tenant-1", "OpenAI", entity.BotTypeAI, provider, "gpt-4")
				factory.Register(mock)
			}
			svc := newTestBotService(NewMockBotRepository(), nil, factory)
			svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
			require.NoError(t, svc.contextService.AddUserMessage(ctx, "conv-1", "hi", "msg-1"))
			bot.Config.FallbackMessage = "fallback"
			message := &entity.Message{
				ID: "msg-1", ConversationID: "conv-1", Content: "hi",
				Attachments: []*entity.MessageAttachment{legacyValidAttachment()},
			}
			resp, err := svc.processAIMessage(ctx, message, legacyConversation("conv-1"), bot, &entity.ConversationContext{})
			require.NoError(t, err)
			require.NotNil(t, resp)
			assert.True(t, resp.ShouldEscalate)
			assert.Equal(t, "fallback", resp.Content)
			assert.Equal(t, "AI generation failed", resp.EscalateReason)
			raw, err := json.Marshal(resp)
			require.NoError(t, err)
			for _, forbidden := range []string{"api.openai.com", "sk-secret-credential", "a.png"} {
				assert.NotContains(t, string(raw), forbidden)
			}
		})
	}
}
```

- [ ] **Step 6: Exercitar o erro final do retry no legado**

Acrescentar ao mesmo arquivo. `processAIMessage` chama `Complete` uma vez; o retry pertence ao adapter. O double registra os envios sem importar `openai` (que já importa `service`); a prova HTTP 400→500 via `ProcessMessage` fica na Task 11.

```go
type legacyRetryProvider struct {
	mockAIProvider
	attempts []Message
}

func (p *legacyRetryProvider) Complete(_ context.Context, req *CompletionRequest) (*CompletionResponse, error) {
	last := req.Messages[len(req.Messages)-1]
	p.attempts = append(p.attempts, last)
	if len(last.Attachments) == 0 {
		return nil, errors.New("400 without media")
	}
	// Simulate a 400 with a sent part, then a failed text-only retry.
	last.Attachments = nil
	p.attempts = append(p.attempts, last)
	return nil, errors.New("500 https://api.openai.com/v1 sk-retry-secret a.png data:image/png;base64,QUJD")
}

func TestProcessAIMessage_Multimodal_LegacyRetryFailed(t *testing.T) {
	ctx := context.Background()
	p := &legacyRetryProvider{mockAIProvider: mockAIProvider{name: entity.AIProviderOpenAI, available: true}}
	factory := NewAIProviderFactory()
	factory.Register(p)
	svc := newTestBotService(NewMockBotRepository(), nil, factory)
	svc.SetMediaSigner(storage.NewMediaSigner("secret", "https://api.test", time.Hour), "https://api.test")
	bot := entity.NewBot("tenant-1", "OpenAI", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.Config.FallbackMessage = "fallback"
	msg := &entity.Message{ID: "msg-1", ConversationID: "conv-1", Content: "hi",
		Attachments: []*entity.MessageAttachment{legacyValidAttachment()}}
	require.NoError(t, svc.contextService.AddUserMessage(ctx, msg.ConversationID, msg.Content, msg.ID))
	resp, err := svc.processAIMessage(ctx, msg, legacyConversation(msg.ConversationID), bot, &entity.ConversationContext{})
	require.NoError(t, err)
	require.Len(t, p.attempts, 2)
	require.Len(t, p.attempts[0].Attachments, 1)
	assert.Contains(t, p.attempts[0].Attachments[0].URL, "sig=")
	assert.Empty(t, p.attempts[1].Attachments)
	assert.Equal(t, "hi", p.attempts[1].Content)
	require.NotNil(t, resp)
	assert.True(t, resp.ShouldEscalate)
	assert.Equal(t, "fallback", resp.Content)
	assert.Equal(t, "AI generation failed", resp.EscalateReason)
	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	for _, forbidden := range []string{"https://", "sig=", "sk-retry-secret", "a.png", "data:image", "QUJD"} {
		assert.NotContains(t, string(raw), forbidden)
	}
}
```

- [ ] **Step 7: Run the legacy multimodal tests and record the failing baseline**

Run: `go test ./internal/application/service -run '^TestProcessAIMessage_Multimodal' -count=1`

Expected: FAIL em `LegacyNonCustomForwards` (evento `not_forwarded`/sem anexo), `LegacyNonCustomUnlinkedConversationDegrades` e `LegacyNonCustomOutOfScopeDegrades` (evento `not_forwarded`), `LegacyHostileMessageIDNotLogged` (o caminho custom ainda loga o `message_id` hostil), `EscalationDoesNotLeakProviderError/openai` (motivo com `err.Error()`) e `LegacyRetryFailed` (uma tentativa sem anexo); os demais passam.

### Task 9: `bot.go` — remover o gate legado, o log `not_forwarded` e o vazamento no escalonamento

**Depends on:** [8]

**Files:**
- Modify: `internal/application/service/bot.go:114–116,571–625,639–651,694–708` — the one file this task writes.

**Verify:**
- `go test ./internal/application/service -run '^TestProcessAIMessage_Multimodal' -count=1` — expected PASS.
- `go test ./internal/application/service/... -count=1` — expected PASS (suíte do pacote).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `media.ScopedInputURL`, `media.SafeFilename`, `s.mediaSigner.SignURL`, `s.mediaBase`, `s.channelRepo`, `uuid.Parse` (já importado) (todos existentes).
- Produces: `processAIMessage` mapeia anexos da última mensagem `user` para qualquer provider (assinados/escopados ou degradados com nota+log `ai_attachment_degraded`); os logs de degradação usam `logMessageIDField` (apenas UUID canônico; identificador hostil omitido); o log `ai_attachment_not_forwarded_non_custom` deixa de existir; em erro de `provider.Complete`, `EscalateReason` é literal `"AI generation failed"` sem `err.Error()`. Nada mais de `processAIMessage`/`handleToolCalls`/`TestBot` muda.

- [ ] **Step 1: Atualizar o comentário de `SetMediaSigner`**

Trocar a última linha do comentário (`:114–116`, `"on a custom bot"`) por:

```go
// SetMediaSigner installs the optional media URL signer used for legacy
// processAIMessage input attachments (nil-safe). Must be called before the
// first ProcessMessage on a bot with attachments.
```

- [ ] **Step 2: Remover o gate de provider no mapeamento de anexos legado**

Trocar o bloco `:571–625` (do comentário `// Map the current message's attachments...` até o `}` de fechamento) por:

```go
	// Map the current message's attachments onto the last user message;
	// unlinked messages and out-of-scope media degrade with a visible note and
	// warning instead of being signed or forwarded.
	requestMessages := append([]Message(nil), messages...)
	if message != nil && len(message.Attachments) > 0 && len(requestMessages) > 0 && requestMessages[len(requestMessages)-1].Role == "user" {
		linked := message.ConversationID == conversation.ID
		channelType := ""
		if linked && s.channelRepo != nil {
			if ch, err := s.channelRepo.FindByID(ctx, conversation.ChannelID); err == nil && ch != nil && ch.TenantID == conversation.TenantID {
				channelType = string(ch.Type)
			}
		}
		atts := make([]MediaAttachment, 0, len(message.Attachments))
		for _, att := range message.Attachments {
			if att == nil {
				continue
			}
			if !linked {
				requestMessages[len(requestMessages)-1].Content += "\n[Anexo não enviado ao modelo: mensagem não vinculada à conversa.]"
				logger.Warn("ai_attachment_degraded",
					append(logMessageIDField(message.ID),
						zap.String("reason", "message_unlinked"),
						zap.String("conversation_id", conversation.ID),
						zap.String("attachment_id", att.ID))...)
				continue
			}
			durable, allowed := media.ScopedInputURL(att.URL, s.mediaBase, conversation.TenantID, channelType, conversation.ChannelID)
			if !allowed {
				requestMessages[len(requestMessages)-1].Content += "\n[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]"
				logger.Warn("ai_attachment_degraded",
					append(logMessageIDField(message.ID),
						zap.String("reason", "media_out_of_scope"),
						zap.String("conversation_id", conversation.ID),
						zap.String("attachment_id", att.ID))...)
				continue
			}
			atts = append(atts, MediaAttachment{
				ID:        att.ID,
				Type:      att.Type,
				MimeType:  att.MimeType,
				Filename:  media.SafeFilename(att.Filename),
				URL:       s.mediaSigner.SignURL(durable),
				SizeBytes: att.SizeBytes,
			})
		}
		requestMessages[len(requestMessages)-1].Attachments = atts
	}
```

- [ ] **Step 3: Adicionar o helper de `message_id` canônico**

Acrescentar logo após `messageID` (`:694–700`) o mesmo padrão de validação de `usecase/multimodal_input.go:24–33` (`uuid` e `zap` já estão importados em `bot.go`):

```go
// logMessageIDField exposes a message id as a correlation log field only when
// it is a canonical lowercase UUID; anything else is dropped.
func logMessageIDField(raw string) []zap.Field {
	id, err := uuid.Parse(raw)
	if err != nil || id.String() != raw {
		return nil
	}
	return []zap.Field{zap.String("message_id", raw)}
}
```

- [ ] **Step 4: Remover o append de `err.Error()` no escalonamento (M4)**

Trocar o bloco `if err != nil { ... }` de `provider.Complete` (`:639–651`) por:

```go
	if err != nil {
		// Use fallback message; the reason never carries the adapter error so
		// URL, credential or media never surface.
		return &BotResponse{
			Content:        bot.Config.FallbackMessage,
			Confidence:     0,
			ShouldEscalate: true,
			EscalateReason: "AI generation failed",
		}, nil
	}
```

- [ ] **Step 5: Rodar a suíte do pacote**

Run: `go test ./internal/application/service/... -count=1`

Expected: PASS (inclui `TestProcessAIMessage_Multimodal*`, `TestBotService_TestBot_*` e demais testes existentes).

---

## Phase 4: Wiring de egress dos seis builders e e2e não-custom (`cmd/server`)

> **Execution:** non-blocking — level 4. Tasks 10–12 são sequenciais (mesmo pacote `cmd/server`); a Task 11 também depende das Tasks 7 e 9 (M4 nos dois caminhos).

### Task 10: `native_egress_wiring_test.go` — builder de produção → client → política para os seis providers

**Depends on:** []

**Files:**
- Create: `cmd/server/native_egress_wiring_test.go` — the one file this task writes.

**Verify:** `go test ./cmd/server -run '^TestNativeProviderBuilders_ForwardAllowLocalEndpoints$' -count=1` — expected FAIL apenas nos 6 subtests com `allowLocal=true` (GET de mídia = 0 em vez de 1, pois os builders ignoram `in.Env.AllowLocalEndpoints` e o adapter fica restritivo); os 6 subtests `allowLocal=false` passam (default restritivo). O vermelho é o deliverable desta task. Após a Task 12 (teste verde), rodar também `go test -race ./cmd/server -run '^TestNativeProviderBuilders_ForwardAllowLocalEndpoints$' -count=1` → PASS sem data races; o gate final executa `go test -race ./cmd/server/... -count=1`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `registerAIProviderBuilders`, `service.NewAIProviderFactory`, `SetProviderEnvConfig`, `SetEnvCredentials`, `ProviderEnvConfig{OllamaBaseURL, AllowLocalEndpoints}`, `factory.Get`, `provider.Complete`, `service.CompletionRequest/Message/MediaAttachment`, `entity.AIProvider*`, `egress.Policy` (via adapters), `v7intPNG` (fixture existente de `multimodal_integration_test.go`), `httptest`.
- Produces: `nativeWiringRewriteTransport` (reutilizado pela Task 11) e a matriz 6 providers × `AllowLocalEndpoints` (`false` default restritivo / `true` opt-in). O transporte reescreve apenas hosts não-loopback; o fetch de mídia usa o `Transport` próprio do `egress.NewHTTPClient` e permanece governado por `AllowLocalEndpoints`. Só o filho exclusivo (`LINKTOR_NATIVE_WIRING_CHILD=1`) escreve em `http.DefaultTransport`, uma vez antes dos builders, sem restauração nem em falha ou timeout. Não usar `t.Parallel()`.

- [ ] **Step 1: Write the test file**

```go
package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nativeWiringRewriteTransport sends every non-loopback request to the local
// stub so the adapters' fixed production origins stay offline. It affects only
// the API clients (default transport); media fetches use egress.NewHTTPClient's
// own transport and remain governed by AllowLocalEndpoints.
type nativeWiringRewriteTransport struct {
	base http.RoundTripper
	host string
}

func (t nativeWiringRewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if host := clone.URL.Hostname(); host != "127.0.0.1" && host != "localhost" {
		u := *clone.URL
		u.Scheme = "http"
		u.Host = t.host
		clone.URL = &u
		clone.Host = ""
	}
	return t.base.RoundTrip(clone)
}

func TestNativeProviderBuilders_ForwardAllowLocalEndpoints(t *testing.T) {
	if os.Getenv("LINKTOR_NATIVE_WIRING_CHILD") != "1" {
		cmd := exec.Command(os.Args[0],
			"-test.run=^TestNativeProviderBuilders_ForwardAllowLocalEndpoints$",
			"-test.timeout=90s")
		cmd.Env = append(os.Environ(), "LINKTOR_NATIVE_WIRING_CHILD=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}
	var mu sync.Mutex
	gets := 0
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		gets++
		mu.Unlock()
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(v7intPNG)
	}))
	t.Cleanup(mediaSrv.Close)

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/models"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[]}`))
		case strings.HasSuffix(r.URL.Path, "/tags"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":[]}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(apiSrv.Close)

	// This child exits after the test. Never race Ollama's async probe by restoring the transport.
	http.DefaultTransport = nativeWiringRewriteTransport{base: http.DefaultTransport, host: strings.TrimPrefix(apiSrv.URL, "http://")}

	providers := []entity.AIProviderType{
		entity.AIProviderOpenAI,
		entity.AIProviderAnthropic,
		entity.AIProviderOpenRouter,
		entity.AIProviderOllama,
		entity.AIProviderOpenCodeGo,
		entity.AIProviderOpenCodeZen,
	}
	for _, providerType := range providers {
		for _, allowLocal := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/allowLocal=%t", providerType, allowLocal), func(t *testing.T) {
				mu.Lock()
				gets = 0
				mu.Unlock()

				factory := service.NewAIProviderFactory()
				registerAIProviderBuilders(factory)
				factory.SetProviderEnvConfig(service.ProviderEnvConfig{
					OllamaBaseURL:       apiSrv.URL,
					AllowLocalEndpoints: allowLocal,
				})
				factory.SetEnvCredentials(map[entity.AIProviderType]string{
					entity.AIProviderOpenAI:      "sk-wiring-openai",
					entity.AIProviderAnthropic:   "sk-wiring-anthropic",
					entity.AIProviderOpenRouter:  "sk-wiring-openrouter",
					entity.AIProviderOpenCodeGo:  "sk-wiring-opencode",
					entity.AIProviderOpenCodeZen: "sk-wiring-opencode",
				})

				provider, err := factory.Get(providerType)
				require.NoError(t, err)
				_, _ = provider.Complete(context.Background(), &service.CompletionRequest{
					Model:          "m",
					MaxTokens:      16,
					Temperature:    0.1,
					MessageID:      "3f2504e0-4f89-11d3-9a0c-0305e82c3828",
					ConversationID: "conv-wiring",
					Messages: []service.Message{{
						Role: "user", Content: "olha",
						Attachments: []service.MediaAttachment{{
							Type: "image", MimeType: "image/png", Filename: "a.png",
							URL: mediaSrv.URL + "/a.png",
						}},
					}},
				})

				want := 0
				if allowLocal {
					want = 1
				}
				mu.Lock()
				got := gets
				mu.Unlock()
				assert.Equal(t, want, got, "builder deve encaminhar AllowLocalEndpoints do snapshot ao adapter")
			})
		}
	}
}
```

- [ ] **Step 2: Run the wiring test and record the failing baseline**

Run: `go test ./cmd/server -run '^TestNativeProviderBuilders_ForwardAllowLocalEndpoints$' -count=1`

Expected: FAIL nos 6 subtests `allowLocal=true` (esperado 1 GET, obtido 0); os 6 `allowLocal=false` passam. Observação: o teste roda em child process (`LINKTOR_NATIVE_WIRING_CHILD=1`) e o pai propaga a falha via `require.NoError`; `POST` ao stub retorna 500 e é ignorado (`_, _ = provider.Complete(...)`); o GET de mídia ocorre antes do POST; para OpenRouter/OpenCode o `modelcatalog.Refresh` do construtor é atendido pelo stub (`/models` → `{"data":[]}`); para Ollama o stub responde `/tags` com `{"models":[]}`. Verificar que o transporte permanece instalado até o filho sair, independentemente de `/tags`.

### Task 11: `multimodal_noncustom_integration_test.go` — e2e não-custom (sucesso, degradação e retry falho)

**Depends on:** [10, 7, 9]

**Files:**
- Create: `cmd/server/multimodal_noncustom_integration_test.go` — the one file this task writes.

**Verify:** `go test ./cmd/server -run '^TestGenerateAIResponse_NonCustomIntegration$' -count=1` — expected FAIL nos 4 subtests antes da Task 12: o GET é bloqueado (`mediaGets == 0`) e o 400 sem mídia não dispara retry. Após a Task 12, `go test -race ./cmd/server -run '^TestGenerateAIResponse_NonCustomIntegration$' -count=1` → PASS sem data races, inclusive `legacy_retry_failed_escalation_does_not_leak` (1 GET, POST multimodal 400 → POST texto-only 500, fallback sanitizado). Verificar que só o filho OpenAI restaura o transporte entre subtestes síncronos, sem Ollama nem `t.Parallel()`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `nativeWiringRewriteTransport` (Task 10), `registerAIProviderBuilders`, `service.ProviderEnvConfig{AllowLocalEndpoints: true}`, `SetEnvCredentials`, `usecase.NewGenerateAIResponseUseCase/NewSendMessageUseCase/GenerateAIResponseInput`, `botResponseCallback`, fixture `v7int*` de `multimodal_integration_test.go` (`v7intPNG`, `v7intMessageRepo`, `v7intStore`, `v7intBotRepo`, `v7intChannelRepo`, `v7intConversationRepo`, `v7intContactRepo`, `v7intContextRepo`, `v7intResponseRepo`), `storage.NewMediaSigner`/`MediaKeyFromURL`, `media.ProxyURL`, `egress.Policy`, `nats.BotResponseRequest/BotResponseHandler`, `testutil.NewMockProducer`.
- Produces: e2e completo do fluxo não-custom (callback NATS → use case → builder de produção → OpenAI nativo → stub local → send) com fixture de mídia assinada da #35; o corpo roda em child process (`LINKTOR_NONCUSTOM_E2E_CHILD=1`) para isolar o rewrite de `http.DefaultTransport`. Sucesso com `data:image/png;base64,...` (GET único, audit durável), degradação de fetch (404 → nota, `content` string) e falha pós-retry 400→500 sem vazamento tanto via `Execute` (Task 7) quanto via `service.NewBotService(...).ProcessMessage` → `processAIMessage` (Task 9).

- [ ] **Step 1: Write the test file**

```go
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/testutil"
)

type v7ncFixture struct {
	legacy    func(context.Context) (*service.BotResponse, error)
	uc        *usecase.GenerateAIResponseUseCase
	callback  nats.BotResponseHandler
	req       *nats.BotResponseRequest
	msgRepo   *v7intMessageRepo
	producer  *testutil.MockProducer
	respRepo  *v7intResponseRepo
	tenant    string
	mediaURL  string
	mediaGets func() int
	posts     func() []string
}

func newV7NonCustomFixture(t *testing.T, serveMedia bool, api func(w http.ResponseWriter, attempt int, body string)) *v7ncFixture {
	t.Helper()
	runID := uuid.NewString()
	tenant := "tenant-" + runID
	channelID := "ch-" + runID
	convID := "conv-" + runID
	contactID := "contact-" + runID
	botID := "bot-" + runID
	msgID := "msg-" + runID

	var postsMu sync.Mutex
	var posts []string
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		raw, _ := io.ReadAll(r.Body)
		postsMu.Lock()
		posts = append(posts, string(raw))
		attempt := len(posts)
		postsMu.Unlock()
		api(w, attempt, string(raw))
	}))
	t.Cleanup(apiSrv.Close)

	var mediaMu sync.Mutex
	mediaGets := 0
	var mediaSigner *storage.MediaSigner
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		mediaMu.Lock()
		mediaGets++
		signer := mediaSigner
		mediaMu.Unlock()
		key, ok := storage.MediaKeyFromURL(r.URL.String())
		query := r.URL.Query()
		if !ok || signer.Verify(key, query.Get("exp"), query.Get("sig")) != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if !serveMedia || key != "attachments/"+tenant+"/in.png" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(v7intPNG)
	}))
	t.Cleanup(mediaSrv.Close)
	mediaMu.Lock()
	mediaSigner = storage.NewMediaSigner("secret", mediaSrv.URL, time.Hour)
	mediaMu.Unlock()

	orig := http.DefaultTransport
	http.DefaultTransport = nativeWiringRewriteTransport{base: orig, host: strings.TrimPrefix(apiSrv.URL, "http://")}
	// OpenAI only: calls finish synchronously before the next fixture.
	t.Cleanup(func() { http.DefaultTransport = orig })

	ch := &entity.Channel{ID: channelID, TenantID: tenant, Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: convID, TenantID: tenant, ChannelID: channelID, ContactID: contactID}
	contact := &entity.Contact{ID: contactID, TenantID: tenant}
	bot := &entity.Bot{
		ID: botID, TenantID: tenant, Status: entity.BotStatusActive, Provider: entity.AIProviderOpenAI,
		Model: "gpt-4o-mini", Channels: []string{channelID},
		Config: entity.BotConfig{ConfidenceThreshold: 0.5, FallbackMessage: "fallback"},
	}

	factory := service.NewAIProviderFactory()
	registerAIProviderBuilders(factory)
	factory.SetProviderEnvConfig(service.ProviderEnvConfig{AllowLocalEndpoints: true})
	factory.SetEnvCredentials(map[entity.AIProviderType]string{entity.AIProviderOpenAI: "sk-v7nc-secret"})

	msgRepo := &v7intMessageRepo{convID: convID, msg: &entity.Message{
		ID: msgID, ConversationID: convID,
		Attachments: []*entity.MessageAttachment{{
			ID: "att-" + runID, Type: "image", MimeType: "image/png", Filename: "a.png",
			URL: media.ProxyURL(mediaSrv.URL, "attachments/"+tenant+"/in.png"),
		}},
	}}
	store := &v7intStore{}
	producer := testutil.NewMockProducer()
	respRepo := &v7intResponseRepo{}
	uc := usecase.NewGenerateAIResponseUseCase(
		factory, v7intBotRepo{bot: bot}, respRepo,
		service.NewConversationContextService(v7intContextRepo{convID: convID}, nil), nil, producer,
		v7intChannelRepo{ch: ch}, v7intConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(msgRepo, store, mediaSigner, egress.Policy{AllowLocal: true}, mediaSrv.URL))
	sendUC := usecase.NewSendMessageUseCase(msgRepo, v7intConversationRepo{conv: conv}, v7intChannelRepo{ch: ch}, v7intContactRepo{contact: contact}, producer)

	return &v7ncFixture{
		legacy: func(ctx context.Context) (*service.BotResponse, error) {
			repo := v7intContextRepo{convID: convID}
			svc := service.NewBotService(v7intBotRepo{bot: bot}, v7intChannelRepo{ch: ch}, repo,
				service.NewConversationContextService(repo, nil), factory, nil)
			svc.SetMediaSigner(mediaSigner, mediaSrv.URL)
			msg := *msgRepo.msg
			msg.Content = "olha"
			return svc.ProcessMessage(ctx, &msg, conv, bot)
		},
		uc:       uc,
		callback: botResponseCallback(uc, sendUC),
		req:      &nats.BotResponseRequest{MessageID: msgID, ConversationID: convID, TenantID: tenant, ChannelID: channelID, BotID: botID},
		msgRepo:  msgRepo, producer: producer, respRepo: respRepo,
		tenant:   tenant, mediaURL: mediaSrv.URL,
		mediaGets: func() int { mediaMu.Lock(); defer mediaMu.Unlock(); return mediaGets },
		posts: func() []string {
			postsMu.Lock()
			defer postsMu.Unlock()
			return append([]string(nil), posts...)
		},
	}
}

func v7ncOpenAIResponse(w http.ResponseWriter, content string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"id":"chatcmpl-v7nc","object":"chat.completion","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"message":{"role":"assistant","content":"` + content + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
}

func TestGenerateAIResponse_NonCustomIntegration(t *testing.T) {
	if os.Getenv("LINKTOR_NONCUSTOM_E2E_CHILD") != "1" {
		cmd := exec.Command(os.Args[0],
			"-test.run=^TestGenerateAIResponse_NonCustomIntegration$",
			"-test.timeout=120s")
		cmd.Env = append(os.Environ(), "LINKTOR_NONCUSTOM_E2E_CHILD=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}
	t.Run("success_with_media", func(t *testing.T) {
		f := newV7NonCustomFixture(t, true, func(w http.ResponseWriter, _ int, _ string) {
			v7ncOpenAIResponse(w, "ok")
		})
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		require.NoError(t, f.callback(ctx, f.req))

		assert.Equal(t, 1, f.mediaGets(), "anexo baixado uma vez pelo adapter nativo")
		posts := f.posts()
		require.Len(t, posts, 1, "resposta 200 não repete o POST")
		body := posts[0]
		assert.Contains(t, body, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(v7intPNG))
		assert.Contains(t, body, `"type":"image_url"`)
		assert.NotContains(t, body, "sig=")
		assert.NotContains(t, body, "exp=")
		assert.NotContains(t, body, f.mediaURL)
		assert.NotContains(t, body, "127.0.0.1")

		require.Len(t, f.producer.OutboundMessages, 1)
		assert.Equal(t, "ok", f.producer.OutboundMessages[0].Content)

		f.msgRepo.mu.Lock()
		created := append([]*entity.Message(nil), f.msgRepo.created...)
		f.msgRepo.mu.Unlock()
		require.Len(t, created, 1)
		assert.Equal(t, "ok", created[0].Content)

		audit := f.respRepo.lastResponse()
		require.NotNil(t, audit)
		promptJSON, err := json.Marshal(audit.Prompt)
		require.NoError(t, err)
		assert.Contains(t, string(promptJSON), "attachments/"+f.tenant+"/in.png")
		assert.NotContains(t, string(promptJSON), "sig=")
		assert.NotContains(t, string(promptJSON), "exp=")
	})

	t.Run("fetch_degradation_keeps_text_only_with_note", func(t *testing.T) {
		f := newV7NonCustomFixture(t, false, func(w http.ResponseWriter, _ int, _ string) {
			v7ncOpenAIResponse(w, "ok")
		})
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		require.NoError(t, f.callback(ctx, f.req))

		assert.Equal(t, 1, f.mediaGets(), "GET único do anexo degradado")
		posts := f.posts()
		require.Len(t, posts, 1)
		var payload struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		require.NoError(t, json.Unmarshal([]byte(posts[0]), &payload))
		require.NotEmpty(t, payload.Messages)
		var content string
		require.NoError(t, json.Unmarshal(payload.Messages[len(payload.Messages)-1].Content, &content),
			"todos os anexos degradados mantêm content string")
		assert.Equal(t, `[Anexo image "a.png" não enviado ao modelo: falha ao obter o arquivo.]`, content)
		assert.NotContains(t, posts[0], "data:")
		assert.NotContains(t, posts[0], base64.StdEncoding.EncodeToString(v7intPNG))
		require.Len(t, f.producer.OutboundMessages, 1)
		assert.Equal(t, "ok", f.producer.OutboundMessages[0].Content)
	})

	checkRetry := func(t *testing.T, legacy bool) {
		t.Helper()
		f := newV7NonCustomFixture(t, true, func(w http.ResponseWriter, attempt int, _ string) {
			if attempt == 1 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"rejected sk-v7nc-secret https://api.openai.com/v1"}}`))
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"message":"boom sk-v7nc-secret https://api.openai.com/v1/chat/completions a.png data:image/png;base64,QUJD"}}`))
		})
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var result any
		if legacy {
			out, err := f.legacy(ctx)
			require.NoError(t, err)
			require.NotNil(t, out)
			assert.True(t, out.ShouldEscalate)
			assert.Equal(t, "fallback", out.Content)
			assert.Equal(t, "AI generation failed", out.EscalateReason)
			result = out
		} else {
			out, err := f.uc.Execute(ctx, &usecase.GenerateAIResponseInput{
				MessageID: f.req.MessageID, ConversationID: f.req.ConversationID,
				TenantID: f.req.TenantID, ChannelID: f.req.ChannelID,
			})
			require.NoError(t, err)
			require.NotNil(t, out)
			assert.True(t, out.ShouldEscalate)
			assert.Equal(t, "fallback", out.Response)
			assert.Equal(t, "AI generation failed", out.EscalateReason)
			result = out
		}
		raw, err := json.Marshal(result)
		require.NoError(t, err)
		for _, forbidden := range []string{
			"sk-v7nc-secret", "api.openai.com", "a.png", "data:image", "https://", "http://", "sig=", "QUJD", base64.StdEncoding.EncodeToString(v7intPNG),
		} {
			assert.NotContains(t, string(raw), forbidden)
		}
		posts := f.posts()
		require.Len(t, posts, 2, "400 com anexos enviados faz um único retry texto-only")
		assert.Equal(t, 1, f.mediaGets(), "retry não baixa mídia de novo")
		assert.Contains(t, posts[0], "data:image/png;base64,"+base64.StdEncoding.EncodeToString(v7intPNG))
		var retry struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		require.NoError(t, json.Unmarshal([]byte(posts[1]), &retry))
		require.NotEmpty(t, retry.Messages)
		assert.Contains(t, retry.Messages[len(retry.Messages)-1].Content, "retirado nesta tentativa somente texto")
		assert.NotContains(t, posts[1], f.mediaURL)
		assert.NotContains(t, posts[1], "data:")
		assert.NotContains(t, posts[1], base64.StdEncoding.EncodeToString(v7intPNG))
		assert.Nil(t, f.respRepo.lastResponse(), "falha do adapter não persiste auditoria")
	}
	t.Run("retry_failed_escalation_does_not_leak", func(t *testing.T) { checkRetry(t, false) })
	t.Run("legacy_retry_failed_escalation_does_not_leak", func(t *testing.T) { checkRetry(t, true) })
}
```

- [ ] **Step 2: Run the e2e test and record the failing baseline**

Run: `go test ./cmd/server -run '^TestGenerateAIResponse_NonCustomIntegration$' -count=1`

Expected: FAIL nos 4 subtests — antes do wiring da Task 12 o provider OpenAI de produção fica com `AllowLocalEndpoints=false`, bloqueia o GET de loopback (`mediaGets() == 0`), o POST sai sem `data:` (nota de `fetch_failed`) e o 400 com `sent == 0` não dispara retry em nenhum dos caminhos.

### Task 12: `main.go` — encaminhar `AllowLocalEndpoints` nos seis builders nativos

**Depends on:** [11]

**Files:**
- Modify: `cmd/server/main.go:2598–2638` — the one file this task writes.

**Verify:**
- `go test ./cmd/server -run '^TestNativeProviderBuilders_ForwardAllowLocalEndpoints$|^TestGenerateAIResponse_NonCustomIntegration$' -count=1` — expected PASS (fecha o vermelho das Tasks 10 e 11).
- `go test ./cmd/server/... -count=1` — expected PASS (inclui `dedicated_providers_test.go`, `custom_provider_test.go`, `multimodal_integration_test.go`, `server_wiring_test.go`).
- `go test -race ./cmd/server/... -count=1` — expected PASS sem data races (rewrite isolado em subprocessos; nenhuma restauração no filho com Ollama).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `service.ProviderBuildInput.Env.AllowLocalEndpoints` (`service.ProviderEnvConfig`), `openai.ProviderConfig`, `anthropic.ProviderConfig`, `ollama.ProviderConfig`, `openrouter.ProviderConfig`, `opencode.ProviderConfig` (todos com campo `AllowLocalEndpoints bool` já existente desde P1–P5).
- Produces: cada um dos seis builders repassa `in.Env.AllowLocalEndpoints` ao respectivo `ProviderConfig`; `main.go:249–250,270–282` e `buildCustomAIProvider` (`:2581–2591`) ficam intactos. Default restritivo preservado quando o snapshot não traz o valor (`AllowLocalEndpoints` zero = `false`).

- [ ] **Step 1: Encaminhar o snapshot nos seis builders**

Trocar o corpo de `registerAIProviderBuilders` (`main.go:2598–2638`) por:

```go
func registerAIProviderBuilders(aiFactory *service.AIProviderFactory) {
	aiFactory.RegisterBuilder(entity.AIProviderOpenAI, func(in service.ProviderBuildInput) service.AIProvider {
		return openai.NewProvider(&openai.ProviderConfig{
			APIKey:              in.Credential,
			OrgID:               in.Env.OpenAIOrgID,
			DefaultModel:        in.Env.OpenAIDefaultModel,
			AllowLocalEndpoints: in.Env.AllowLocalEndpoints,
		})
	})
	aiFactory.RegisterBuilder(entity.AIProviderAnthropic, func(in service.ProviderBuildInput) service.AIProvider {
		return anthropic.NewProvider(&anthropic.ProviderConfig{
			APIKey:              in.Credential,
			DefaultModel:        in.Env.AnthropicDefaultModel,
			AllowLocalEndpoints: in.Env.AllowLocalEndpoints,
		})
	})
	aiFactory.RegisterBuilder(entity.AIProviderOllama, func(in service.ProviderBuildInput) service.AIProvider {
		return ollama.NewProvider(&ollama.ProviderConfig{
			APIKey:              in.Credential,
			BaseURL:             in.Env.OllamaBaseURL,
			DefaultModel:        in.Env.OllamaDefaultModel,
			AllowLocalEndpoints: in.Env.AllowLocalEndpoints,
		})
	})
	aiFactory.RegisterBuilder(entity.AIProviderOpenRouter, func(in service.ProviderBuildInput) service.AIProvider {
		return openrouter.NewProvider(&openrouter.ProviderConfig{
			APIKey:              in.Credential,
			DefaultModel:        in.Env.OpenRouterDefaultModel,
			SiteURL:             in.Env.OpenRouterSiteURL,
			AppTitle:            in.Env.OpenRouterAppTitle,
			AllowLocalEndpoints: in.Env.AllowLocalEndpoints,
		})
	})
	aiFactory.RegisterBuilder(entity.AIProviderOpenCodeGo, func(in service.ProviderBuildInput) service.AIProvider {
		return opencode.NewGoProvider(&opencode.ProviderConfig{
			APIKey:              in.Credential,
			DefaultModel:        in.Env.OpenCodeGoDefaultModel,
			AllowLocalEndpoints: in.Env.AllowLocalEndpoints,
		})
	})
	aiFactory.RegisterBuilder(entity.AIProviderOpenCodeZen, func(in service.ProviderBuildInput) service.AIProvider {
		return opencode.NewZenProvider(&opencode.ProviderConfig{
			APIKey:              in.Credential,
			DefaultModel:        in.Env.OpenCodeZenDefaultModel,
			AllowLocalEndpoints: in.Env.AllowLocalEndpoints,
		})
	})
}
```

- [ ] **Step 2: Rodar os testes do pacote `cmd/server`**

Run: `go test ./cmd/server/... -count=1` e `go test -race ./cmd/server/... -count=1`

Expected: PASS, sem data races.

---

## Gate final (critérios de aceite da spec)

Na branch da G, somente após a conclusão de `[9, 12]` (controller):

1. **Suíte da spec:** `go test ./internal/application/... ./cmd/server/... -count=1` → PASS (usecase, service, cmd/server e demais pacotes de application verdes) e `go test -race ./cmd/server/... -count=1` → PASS sem data races.
2. **Sem log legado:** `git grep -n 'ai_attachment_not_forwarded_non_custom' -- '*.go'` → exit 1 / nenhuma ocorrência em código Go ou testes (menções históricas em `docs/superpowers/**` permanecem).
3. **E2E não-custom:** `go test ./cmd/server -run '^TestGenerateAIResponse_NonCustomIntegration$' -count=1` → PASS (sucesso com mídia + degradação fetch + retry falho sem vazamento).
4. **Wiring de egress:** `go test ./cmd/server -run '^TestNativeProviderBuilders_ForwardAllowLocalEndpoints$' -count=1` → PASS (6 providers × `allowLocal=false/true`; default restritivo).
5. **Escalonamento/M4 e gates:** `go test ./internal/application/usecase -run '^TestGenerateAIResponse_(MultimodalEscalationDoesNotLeakProviderError|MultimodalInput_)' -count=1` e `go test ./internal/application/service -run '^TestProcessAIMessage_Multimodal' -count=1` → PASS.
6. **Build:** `go build ./...` → PASS.
7. **Lint (exceção pré-existente documentada — `golangci-lint` v1.64.8 × Go 1.27.4):** tentar o procedimento aprovado (binário isolado v2.16.0 + config v2 espelho + `--new-from-rev`); se indisponível, registrar a exceção no PR e rodar:
   - `go vet ./internal/application/usecase/... ./internal/application/service/... ./cmd/server/...` → PASS;
   - `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -checks=U1000 ./internal/application/usecase/... ./internal/application/service/... ./cmd/server/...` → somente os 4 achados pré-existentes do baseline (`cmd\server\call_signals_test.go:136:2`, `internal\application\service\coexistence_monitor_test.go:37:6`, `internal\application\service\history_import.go:319:32`, `internal\application\service\history_import.go:369:32`); zero diagnósticos novos;
   - `gofmt -l internal/application/usecase/generate_ai_response_input_forwarding_test.go internal/application/usecase/generate_ai_response_input_logs_test.go internal/application/usecase/generate_ai_response_input_unlinked_test.go internal/application/usecase/generate_ai_response_input_scope_test.go internal/application/usecase/multimodal_input.go internal/application/usecase/generate_ai_response_multimodal_escalation_test.go internal/application/usecase/generate_ai_response.go internal/application/service/bot_multimodal_test.go internal/application/service/bot.go cmd/server/native_egress_wiring_test.go cmd/server/multimodal_noncustom_integration_test.go cmd/server/main.go` (apenas os 12 arquivos `.go` da tabela **Arquivos da G**; não incluir este plano Markdown) → vazio.
8. **Escopo do diff:** `git diff --name-only <base>..HEAD` contém apenas os 12 arquivos da tabela **Arquivos da G** (mais o plano no commit do plano); `git diff --check` sem erros. Nenhum arquivo de `internal/adapters/ai/**`, `ai_credentials.go`, `internal/api/**`, `web/admin/**` ou não rastreado em commits.
9. **Regressão:** suítes existentes verdes, incluindo `generate_ai_response_output_non_custom_test.go`, `generate_ai_response_output_*_test.go`, `generate_ai_response_input_ownership_test.go`, `generate_ai_response_signed_url_test.go`, `TestProcessAIMessage_Multimodal_LegacyCustomGetsSignedAttachments`, `TestProcessAIMessage_Multimodal_TextOnlyPayloadByteIdentical` (custom e non-custom sem anexo), `TestGenerateAIResponse_Integration` (custom, #35), `dedicated_providers_test.go`, `custom_provider_test.go` e `bot_test.go`.

## Riscos e pontos de atenção

- **Mudança de transporte global em testes:** só os filhos alteram `http.DefaultTransport`. Apenas o filho OpenAI da Task 11 restaura o transporte entre fixtures síncronas. Não usar `t.Parallel()` e manter o rewrite restrito a hosts não-loopback (`egress.NewHTTPClient` tem `Transport` próprio).
- **Ollama em teste de wiring:** `ollama.NewClient` dispara `go checkAvailability()` (GET `/tags`); o handler não sincroniza a leitura do transporte pelo cliente. A Task 10 instala o rewrite antes dos builders e não o restaura. O `Complete` do teste não depende de disponibilidade.
- **OpenRouter/OpenCode no wiring:** `NewProvider`/`newProvider` executam `modelcatalog.Refresh` no construtor; o stub precisa responder `{"data":[]}` em qualquer path com sufixo `/models` (os providers ficam com catálogo vazio, sem falha). O `POST` do teste retorna 500 e é ignorado; o que importa é o contagem de GETs de mídia.
- **Signer nulo em testes de use case:** anexos válidos de não-custom passam a chamar `uc.mediaSigner.SignURL`; `SignURL` é nil-safe, mas asserções de `exp=`/`sig=` (e o e2e com verificação de assinatura) exigem `storage.NewMediaSigner`. Cenários de URL fora de escopo/mensagem ausente continuam funcionando sem signer.
- **`captureWarnLogs` e nomes de testes:** o helper usa `t.Name()` no env do child process (`LINKTOR_TEST_V1_WARN_CHILD`) e `-test.run=^<nome>$`. Os cenários não-custom são testes top-level (helpers chamados por eles), não subtests, para não depender do parsing de `/` no `-test.run`.
- **Ordem no mesmo pacote:** Go compila o pacote inteiro incluindo `_test.go`; as cadeias `1→7` (usecase), `8→9` (service) e `10→11→12` (cmd/server) são sequenciais. A Task 11 depende de `[10, 7, 9]` pelo helper de transporte e pelo M4 dos dois caminhos. O gate final exige a conclusão de `[9, 12]`.
- **`bot.go` legado e não-custom:** qualquer bot com anexos agora entra no mapeamento legado e chama `s.mediaSigner.SignURL`; produção já configura `botService.SetMediaSigner(...)` no boot (`main.go`). Sem signer o URL sai sem assinatura (nil-safe), comportamento já existente para custom; o fetch do adapter pode degradar por `fetch_failed` se a URL não estiver assinada/escopada.
- **`TestBot` não muda:** o M4 cobre `processAIMessage` (legado) e `Execute` (use case); `TestBot` (`bot.go:999`) mantém o diagnóstico sanitizado existente (`TestBotService_TestBot_PropagatesSanitizedDiagnostic`), fora do escopo.
- **M4 pós-retry falho:** o use case não vê o retry; a garantia vem de (a) não anexar `err.Error()` em `generate_ai_response.go`/`bot.go` e (b) e2e com OpenAI nativo 400→500 verificando `EscalateReason == "AI generation failed"`, 2 POSTs, 1 GET e ausência de segredos no output. Os erros dos adapters já são sanitizados (P1–P5); não alterar `upstreamerr`/adapters.
- **Sem `unsupported_media` novo no use case/legado:** o use case e o caminho legado não escolhem tipo; quem decide suporte é cada adapter (`mediamap`), já coberto em P1–P5. As Tasks 1–5/8–9 não adicionam notas ou logs de tipo não suportado.
