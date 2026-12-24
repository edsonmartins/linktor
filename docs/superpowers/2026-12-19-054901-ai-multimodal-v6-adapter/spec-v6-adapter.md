# Spec V6 — Adapter OpenAI multimodal (provedor custom)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/17 · Fatia **V6** da decomposição
(`plano-orquestrador.md`). Branch: `feat/ai-multimodal-v6-adapter`. **Onda 2** — após V3. Base do
PR: branch da F0.

## Goal

Fazer o adapter OpenAI (`internal/adapters/ai/openai`) traduzir `MediaAttachment` em partes de
`content`/`input` e extrair mídia das respostas, **somente** quando `CustomEndpoint == true`, nos
dois estilos (Chat Completions e Responses). Inclui retry texto-only em 4xx, slot de completion
cancelável e orçamento de corpo de 88 MiB.

## Escopo

**Dentro (tasks do monólito T53–T77):**
- **T53/T54:** tipos isolados do caminho custom multimodal (`customContent`, partes de chat/
  responses, `mappedMessage`).
- **T55–T63:** testes de entrada (Chat/Responses), teto de URL, regressão texto-only, retry,
  extração de saída (Chat/Responses), orçamento de corpo e slot.
- **T64/T65:** `APIStatusError` + orçamento de corpo custom no client; `allowLocal` no client.
- **T66:** helpers de mídia/notas de entrada (`input_media.go`).
- **T67/T68:** mapeamento de entrada Chat/Responses.
- **T69:** montagem de bodies com retry texto-only (`request_body.go`).
- **T70:** helpers do retry texto-only (`retry.go`).
- **T71:** helpers de campos/bytes/URL da extração de saída (`extract_media.go`).
- **T72:** extração Chat por item (`extract_chat.go`).
- **T73:** slot de completion custom cancelável (`completion_slot.go`).
- **T74/T75:** completion Chat/Responses custom com retry.
- **T76:** dispatch das completions custom com slot (`complete_dispatch.go`).
- **T77:** rotear `Provider.Complete` custom para o caminho multimodal.

**Fora:** `custombody` (V3, consumido aqui), o use case (V4), o wiring (V7). Provedores nativos e
OpenRouter não mudam.

## Dependências

- **F0** (contratos `service.*`, `media.*`).
- **V3** (`custombody.ValidateResponsesAndMedia`, tipos `ResponsesResponse` estendidos) — o
  caminho Responses delega a validação/extração unificada da V3.

## Requisitos

1. **Somente custom:** o mapeamento multimodal vale só quando `CustomEndpoint == true`;
   `CustomEndpoint == false` (OpenAI nativo) nunca mapeia anexos.
2. **Tipos isolados:** não alterar `ChatMessage`, `ChatCompletionRequest`, `ChatCompletionResponse`
   nem `ResponsesRequest` legados. Request/decoder multimodais privados e roteados só para custom.
3. **Payload texto-only idêntico:** sem anexos, os tipos emitem os mesmos campos e bytes da #16
   (`content` como string) nos dois estilos.
4. **Entrada (matriz):** imagem por URL; áudio baixado + base64 (`wav`/`mp3` no Chat; MIMEs
   aceitos no Responses, data URL ≤ 50 MiB); PDF baixado com `data:` + filename sanitizado (Chat);
   vídeo/tipo/MIME não suportado degradam com nota + log `ai_attachment_degraded`. Ordem: texto
   primeiro, depois anexos na ordem recebida.
5. **Retry texto-only:** se havia partes de anexo e o endpoint custom retorna 4xx, refazer **uma
   vez** sem partes de anexo, preservando histórico/notas e acrescentando nota por parte removida;
   log `ai_multimodal_retry_text_only`. Transporte/5xx/validação em HTTP 200/4xx sem mídia não
   fazem retry.
6. **Saída:** extrair por MIME toda parte multimídia nos dois estilos, em ordem, sem transformar
   citações/anotações em anexos; bytes inline exigem MIME concreto detectável; itens inválidos
   descartados individualmente; `output_text.text` estrito.
7. **Slot:** um slot por processo para completion custom; espera cancelável; liberação em toda
   saída.
8. **Orçamento:** 88 MiB de corpo JSON por direção só nas completions custom (inclusive entrada
   texto-only); demais usos do helper custom mantêm 4 MiB; OpenRouter 8 MiB; nativo `io.ReadAll`.
   `ScanCompletionJSON` no teto de 32.768 tokens.
9. **Erro tipado:** status HTTP do client custom em erro tipado (`errors.As`), só status (sem
   corpo/credencial).

### Correção obrigatória (achado 7 da 5ª rejeição)

**`requestHasAttachments` sem consumidor:** a T77 roteia toda completion custom sem consultar esse
helper, e `.golangci.yml` habilita `unused`. A V6 deve **remover o helper** do plano (ou dar-lhe um
consumidor real), evitando warning de lint.

## Contratos-chave

```go
// internal/adapters/ai/openai (privados do caminho custom)
type customContent struct{ raw json.RawMessage } // string (texto-only) ou array (partes)
func textContent(s string) customContent
func chatPartsContent(parts []customChatPart) customContent
func responsesPartsContent(parts []customResponsesPart) customContent
type mappedMessage struct{ role, text string; notes, retryNotes []string; parts []any }
func (p *Provider) completeCustomMultimodal(ctx, req, model, maxTokens, temperature, startTime) (*service.CompletionResponse, error)
func acquireCustomCompletionSlot(ctx context.Context) (func(), error)
type APIStatusError struct{ StatusCode int }
```

Consome de F0: `service.MediaAttachment`/`OutputAttachmentIssue`, `media.*`. Consome de V3:
`custombody.ValidateResponsesAndMedia`, `custombody.ResponsesResponse`.

## Critérios de aceite

- Chat e Responses montam as partes corretas (matriz de tipos), degradam com nota/log o que não é
  suportado, e mantêm payload texto-only byte a byte idêntico.
- 4xx com mídia → exatamente 1 retry texto-only com notas; sem retry para transporte/5xx/validação
  em 200/4xx sem mídia.
- Extração de saída preserva ordem, ignora citações, descarta itens inválidos individualmente e
  exige MIME detectável em bytes inline.
- Slot serializa completions custom e é liberado em cancelamento/erro; orçamento de 88 MiB aplicado
  só nas completions custom.
- `go test ./internal/adapters/ai/openai/... ./internal/adapters/ai/openrouter/...` verdes; sem
  warning de `unused` (achado 7).

## Testes

T55–T63: matriz de entrada (Chat/Responses), teto de URL por `SizeBytes`, regressão texto-only,
retry, extração de saída (Chat/Responses, incluindo resposta mista), orçamento de corpo com
fixture PNG reconhecível, slot. Usa `httptest` para o endpoint custom; sem JetStream.