# Spec V4 — Use case multimodal: entrada, saída, slots, auditoria e projeção HTTP

Issue: https://github.com/LeonardoDiasRR/linktor/issues/17 · Fatia **V4** da decomposição
(`plano-orquestrador.md`). Branch: `feat/ai-multimodal-v4-use-case`. **Onda 1** — paralela às
demais verticais. Base do PR: branch da F0.

## Goal

Tornar o `GenerateAIResponseUseCase` multimodal: carregar anexos da mensagem atual (entrada),
processar/persistir/auditar anexos de saída, controlar slot e prazo total da geração custom e
expor a projeção HTTP assinada. É o orquestrador da inferência multimodal.

## Escopo

**Dentro (tasks do monólito T15–T35):**
- **T15/T16:** `SetMultimodalDeps` (messageRepo obrigatório) + campo
  `GenerateAIResponseOutput.Attachments`; `Execute` inalterado nesta task.
- **T17:** harness de testes (`mmMessageRepo`, `mmStore`, `mmProvider`, `mmSetup`, etc.).
- **T18/T19:** tags JSON em `usecase.AttachmentInput`.
- **T20–T22:** carga de anexos da mensagem atual (`prepareInputMessages`): `FindByID`, vínculo
  obrigatório, escopo de mídia, assinatura da cópia de request, auditoria com URL durável, log
  não-custom, notas de fora-do-escopo; ligar no `Execute`.
- **T23–T25:** slot de geração custom + prazo total (45 s geração, reserva
  `min(5s, restante/2)`); liberação em toda saída.
- **T26–T29:** testes de saída (segurança/MIME/filename, orçamento de canal, ciclo de vida/
  escalonamento, janela de URL assinada).
- **T30:** `output_candidates.go` — coleta/validação de candidatos de saída.
- **T31:** `output_upload.go` — upload, orçamento do primeiro restante e limpeza.
- **T32:** ligar processamento de saída, escalonamento e auditoria no `Execute`.
- **T33:** `http_output.go` — `HTTPOutput` (cópia assinada).
- **T34/T35:** teste do contrato HTTP de `POST /ai/generate` + projeção `HTTPOutput` no handler.

**Extensão de escopo autorizada (2026-12-19):** `internal/infrastructure/database/message_repo.go`
e `internal/infrastructure/database/message_link_test.go` (Tasks 48–49 do plano), exclusivamente
para `FindMessageConversationID` — a consulta de vínculo antes do `FindByID` exigida pela revisão
r3c do plano (achado: `FindByID` carrega anexos antes da verificação de vínculo). A interface
`repository.MessageRepository` permanece intocada; `cmd/server` (V7), adapter (V6), `bot.go` (V1)
e `ai_provider.go` continuam fora do escopo.

**Fora:** o adapter (V6), o wiring `cmd/server` (V7), o caminho legado (V1). Esta fatia toca
`internal/application/usecase/*`, o handler `internal/api/handlers/ai.go` e os dois arquivos
`database` autorizados acima.

## Dependências

- **F0** (contratos `service.*`, `media.*`). Não depende do adapter/custombody (consome o provider
  via interface).

## Requisitos

1. **Entrada:** só a mensagem atual leva anexos; histórico texto. `FindByID` + vínculo
   `message.ConversationID == conversation.ID`; ausência/vínculo inválido degradam com logs
   distintos, erro operacional propaga. Escopo via `media.ScopedInputURL`; request leva cópia
   assinada, auditoria guarda URL durável sem query/assinatura.
2. **Saída:** resultado escalado **não** processa/baixa/persiste/referencia anexos. Não escalado:
   resolve bytes, `media.ValidateOutputMedia`, sanitiza filename, pré-valida capability +
   `BodyBytes` do primeiro restante, sobe aprovados para `attachments/<tenantID>/ai/<uuid><ext>`,
   URL durável de proxy. Toda falha gera log + nota visível; objeto gravado descartado é removido.
3. **Slot/prazo:** geração custom limitada a 45 s + reserva; `callCtx` ativo até o prazo total;
   liberação do slot em toda saída.
4. **Auditoria:** `promptData["output_attachments"]` guarda metadados/URL durável (sem `Data`);
   falha de auditoria gera `ai_response_audit_failed` sanitizado e entrega a saída válida se o
   chamador ainda estiver ativo.
5. **HTTP:** `POST /ai/generate` devolve cópias assinadas (`HTTPOutput`) sem alterar o resultado
   usado para entrega/auditoria; request inalterado (seção 4 da spec-mãe).

### Correções obrigatórias

- **Achado 4 — arquivo parcial em timeout:** a limpeza tardia só roda se `Upload` retornar `nil`;
  o caminho de erro também não agenda remoção quando `ctx.Err() != nil`. O `LocalClient` usa
  `os.WriteFile`, que pode deixar arquivo parcial ao falhar. A V4 deve tentar remover a chave
  descartada após o upload terminar, **inclusive quando ele retorna erro**, sem bloquear a
  finalização; testar escrita parcial seguida de erro após o prazo.
- **Achado 2 — prazo HTTP:** o use case admite 45 s de geração + reserva, mas o servidor tem
  `WriteTimeout` de 15 s e o handler repassa só o contexto da requisição. Definir um prazo HTTP
  que preserve margem para escrever a resposta, **sem reduzir o orçamento NATS** (este último é da
  V7/wiring); testar com servidor real. A V4 cuida da parte do use case/handler.
- **Achado 1 (parte HTTP):** o teste da T34 chama o handler diretamente; a rota publicada é
  `/api/v1/ai/generate-response`, não `/ai/generate`. A V4 alinha o teste à rota real (a correção
  da rota no router é da V7).

## Contratos-chave

```go
// internal/application/usecase/generate_ai_response.go
func (uc *GenerateAIResponseUseCase) SetMultimodalDeps(messageRepo repository.MessageRepository,
    mediaStore storage.Client, mediaSigner *storage.MediaSigner, egressPolicy egress.Policy,
    mediaBase string) error
// GenerateAIResponseOutput.Attachments []*AttachmentInput `json:"attachments,omitempty"`
// internal/application/usecase/http_output.go
func (uc *GenerateAIResponseUseCase) HTTPOutput(result *GenerateAIResponseOutput) *GenerateAIResponseOutput
// internal/application/usecase/output_upload.go
func (uc *GenerateAIResponseUseCase) processOutputAttachments(ctx, cleanupParent context.Context,
    input *GenerateAIResponseInput, channel *entity.Channel, baseText string,
    attachments []service.MediaAttachment, issues []service.OutputAttachmentIssue) ([]*AttachmentInput, []string)
```

Consome de F0: contratos `service.*` e helpers `media.*`.

## Critérios de aceite

- Entrada: anexo vinculado e no escopo chega ao provider assinado; fora do escopo/outra conversa
  degrada com nota/log; não-custom loga e segue texto-only; `MessageID` propagado.
- Saída: escalado não grava nada; aceito grava exatamente os objetos válidos, referenciados na
  auditoria e no output; rejeições individuais com nota visível; objeto descartado tardiamente é
  removido **mesmo em erro de upload** (achado 4).
- Slot: segunda execução custom espera/cancela respeitando `ctx`; erro/liberação não vazam slot.
- HTTP: envelope `data.attachments[]` com URL assinada (`sig`/`exp`), filename fallback, sem
  `data`; request com `content` vazio continua 400; prazo HTTP preserva margem de escrita (achado 2).
- `go test ./internal/application/usecase/... ./internal/api/handlers/...` verdes.

## Testes

Harness `mm*` (T17) + testes de entrada (T20), cancelamento/slot (T23), saída (T26–T29), upload/
limpeza (T31, incluindo escrita parcial + erro após prazo) e HTTP (T34, contra a rota real). Usa
fakes de storage/repositório; JetStream só entra na integração da V7.