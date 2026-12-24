# Spec P2 — OpenRouter: inferência multimodal (issue #46)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/46
Onda: 1 (paralela a P1/P3–P5). Depende de: F0 (mergeada na integração).

## Goal

O adapter OpenRouter (reusa `openai.Client`/`ChatMessage`) passa a enviar anexos inline no wire
Chat Completions, com admissão, retry texto-only único e **classificação estruturada** dos erros
embutidos em HTTP 200 antes da conversão para `UpstreamError`.

## Escopo

**Dentro:**
- `internal/adapters/ai/openrouter/provider.go` (+ testes);
- `internal/adapters/ai/upstreamerr/` apenas se necessário para preservar o código original
  estruturado (`upstreamerr.go:80–85` hoje não preserva) — propriedade da P2 nesta onda.

**Fora:**
- pacote openai (consumido, não alterado — contrato de entrada e erros tipados vêm da F0);
- use case/wiring; demais adapters.

## Requisitos

1. **Entrada** — mensagens com anexos usam o contrato de entrada compartilhado (F0):
   `Content any` (string sem anexos; partes com anexos); mapeamento via mediamap
   (`Supports` = sempre true); sem anexos: content string (byte-idêntico).
2. **Admissão** — `mediamap.DefaultAdmission.Acquire(ctx)` antes do primeiro GET quando há anexos;
   `Release` defer até o fim do retry; texto-only não adquire.
3. **Classificação estruturada (M5)** — `inlineError` (`provider.go:250–255`, `resp.Error.Code`) e
   `choiceError` (`provider.go:260–268`, `choice.Error.Code`) devem **classificar o código original
   ANTES** da conversão `upstreamerr.Envelope`/`New` (que perde o código — `upstreamerr.go:80–85`):
   preservar o código em campo estruturado (extensão do `UpstreamError` ou classificação local) para
   o retry distinguir 4xx de 5xx. **Não interpretar texto livre** em nenhuma hipótese.
4. **Retry** — 4xx real **ou embutido em 200 reconhecido como 4xx** com anexos enviados → uma
   reconstrução texto-only (sem re-download) + log `ai_multimodal_retry_text_only`; 5xx, código
   ausente/desconhecido, `finish_reason=error` sem código e texto-only propagam sem retry.
5. **Erros** — corpo upstream com mídia não atravessa para o escalonamento (o compositão de erro
   do OpenRouter já omite free-text; manter e testar).

## Testes obrigatórios

- Matriz de códigos estruturados: 4xx reconhecido (retry), 5xx (sem retry), código ausente (sem
  retry), código desconhecido (sem retry), `finish_reason=error` sem código (sem retry) — cada um
  com e sem anexos enviados.
- Payload por tipo (imagem/áudio/arquivo) + GET único + débito real.
- Regressão texto-only: corpo byte-idêntico (content string; resposta `Content string` intacta).
- Admissão: limite, cancelamento via ctx, texto-only intocado.
- Degradação: motivos fechados do mediamap (`invalid_url`/`too_large`/`empty_download`/
  `fetch_failed`); sem `unsupported_media` (m6).
- Resposta hostis ecoando mídia: erro final sem corpo upstream.

## Critérios de aceite

- `go test ./internal/adapters/ai/openrouter/... -count=1` verde (e `./internal/adapters/ai/upstreamerr/...`
  se tocado).
- `golangci-lint run ./internal/adapters/ai/openrouter/...` limpo nos arquivos da spec.
- Nenhum `UpstreamError` resultante sem código original quando o provider o forneceu.