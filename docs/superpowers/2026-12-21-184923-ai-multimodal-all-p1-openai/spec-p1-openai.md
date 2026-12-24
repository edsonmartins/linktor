# Spec P1 — OpenAI nativo: inferência multimodal (issue #46)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/46
Onda: 1 (paralela a P2–P5). Depende de: F0 (mergeada na integração).

## Goal

No caminho nativo do provedor OpenAI (`customEndpoint == false`), anexos de entrada viram partes
inline no wire Chat Completions, com admissão de mídia, retry texto-only único em rejeição e
erros tipados sem conteúdo upstream.

## Escopo

**Dentro:**
- `internal/adapters/ai/openai/provider.go` (caminho nativo a partir de `provider.go:166`);
- novo arquivo de mapeamento de entrada nativa (ex.: `input_native.go`) + testes;
- `custom_wire_test.go:384` (m3) + testes novos.

**Fora:**
- caminho custom (`completeCustomMultimodal`, `postWithRetry`, slot) e o envelope `customContent`;
- arquivos de propriedade da F0 (`input_media.go`, `inline_media.go`, `custom_types.go`,
  `client.go`, `request_body.go`, `input_chat.go`, `input_responses.go`) — consome, não altera;
- openrouter/anthropic/ollama/opencode; use case/wiring.

## Requisitos

1. **Admissão** — quando a request traz anexos: `mediamap.DefaultAdmission.Acquire(ctx)` **antes do
   primeiro GET**, `Release` via defer, mantida até o término do retry. Texto-only não adquire.
2. **Mapeamento** — mensagem com anexos: conteúdo via contrato de preparação do mediamap
   (`Supports` = sempre true: imagem → `image_url` data URL; áudio → `input_audio`; demais tipos →
   parte `file`, inclusive vídeo e não-PDF — o provider rejeita → retry). Sem anexos: content
   **string** (byte-idêntico ao atual).
3. **Degradação** — falha de fetch/URL/tamanho segue o vocabulário fechado do mediamap
   (`invalid_url`, `too_large`, `empty_download`, `fetch_failed`) com nota no prompt + log; **sem**
   `unsupported_media` neste adapter (m6 — todos os tipos são enviados).
4. **Retry (M4/S1)** — POST via client tipado (F0); erro 4xx **com anexos efetivamente enviados** →
   exatamente uma reconstrução texto-only (sem novo download) + log `ai_multimodal_retry_text_only`;
   4xx sem anexos, 5xx e timeout propagam como hoje; cancelamento não repete.
5. **Erros tipados** — consome o erro tipado da F0 (status, sem texto upstream); nenhum corpo
   upstream com mídia atravessa para o escalonamento.
6. **Redirect de POST** — o caminho de POST nativo não segue redirects externos
   (`openai/provider.go:45–53` e `client.go:87–96` não ativam proteção hoje): `CheckRedirect`
   rejeitando redirect para host diferente do endpoint configurado.
7. **Fixture `custom_wire_test.go:384` (m3)** — o cenário nativo hoje roda com loopback bloqueado
   (`AllowLocalEndpoints: custom` no helper, `custom_wire_test.go:117`): habilitar egress local
   **apenas na fixture positiva** e manter um cenário negativo com política restritiva.

## Testes obrigatórios

- Payload por tipo: imagem (data URL), áudio (`input_audio` data+format), arquivo/vídeo (parte
  `file` com filename sanitizado); GET único por anexo; débito do tamanho real.
- Regressão texto-only: corpo byte-idêntico ao atual (content string; nenhum `data:`).
- Matriz de retry: 4xx com anexos → 1 retry texto-only (log); 4xx sem anexos → sem retry; 5xx →
  sem retry; ctx cancelado → sem retry; GETs não repetidos no retry.
- Admissão: além do limite bloqueia; `Acquire` cancela via ctx; texto-only não adquire; duas
  conversas distintas com mídia competem corretamente (sem deadlock).
- Degradação: URL inválida sem GET; `SizeBytes` acima do teto sem GET; download vazio; saldo
  excedido — motivo fechado no log, nota no prompt, sem `unsupported_media`.
- Respostas hostis (corpo ecoando mídia) e redirects 307/308 externos: POST não vaza para outro
  host; erro não carrega corpo upstream.
- Fixture m3 atualizada (positiva com egress local + negativa restritiva).

## Critérios de aceite

- Testes focados verdes: `go test ./internal/adapters/ai/openai -run '^TestNative(Multimodal|Retry|Admission|Redirect)' -count=1`
  (nomes refinados no plano) e suíte completa do pacote verde.
- `golangci-lint run ./internal/adapters/ai/openai/...` limpo nos arquivos da spec.
- Payload texto-only do nativo idêntico byte a byte (golden/asserção existente atualizado).