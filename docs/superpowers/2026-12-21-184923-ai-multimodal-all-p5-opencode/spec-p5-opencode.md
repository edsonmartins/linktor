# Spec P5 — OpenCode Go/Zen: inferência multimodal (issue #46)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/46
Onda: 1 (paralela a P1–P4). Depende de: F0 (mergeada na integração).

## Goal

O adapter OpenCode (gateways Go/Zen, wire OpenAI-compatible) passa a enviar anexos inline com
admissão, retry texto-only único e **separação entre o tipo de mensagem de entrada e o de resposta**
(hoje compartilham `chatMessage`).

## Escopo

**Dentro:**
- `internal/adapters/ai/opencode/`: `client.go` (split de tipos + redirect se aplicável),
  `provider.go` (mapeamento), testes.

**Fora:**
- pacote openai/mediamap (consumidos); use case/wiring; demais adapters.

## Requisitos

1. **Split de tipos (m2)** — `chatMessage{Role, Content string}` (`client.go:45–48`) é compartilhado
   entre `chatRequest.Messages` (entrada) e `chatChoice.Message` (resposta — `client.go:74–77`):
   separar o tipo de **entrada** (`Content any`: string sem anexos; partes com anexos) do tipo de
   **resposta** (`Content string` — resposta textual intacta).
2. **Mapeamento** — mensagens com anexos via contrato de preparação do mediamap (`Supports` =
   sempre true: imagem → `image_url`; áudio → `input_audio`; demais → `file`); sem anexos: content
   string (byte-idêntico).
3. **Admissão** — `mediamap.DefaultAdmission.Acquire(ctx)` antes do primeiro GET quando há anexos;
   `Release` defer até o fim do retry; texto-only não adquire.
4. **Retry** — 4xx com anexos enviados → 1 reconstrução texto-only (sem re-download) + log
   `ai_multimodal_retry_text_only`; 4xx sem anexos/5xx/timeout/cancelamento propagam sem retry.
   O adapter já usa `upstreamerr` (`client.go:114–115`): verificar que o status HTTP está disponível
   para a discriminação; se não estiver, tipificar localmente sem texto upstream.
5. **Degradação** — motivos fechados do mediamap (`invalid_url`/`too_large`/`empty_download`/
   `fetch_failed`); sem `unsupported_media` (m6 — todos os tipos são enviados).
6. **Redirect de POST** — verificar a proteção do POST multimodal contra redirect externo; se o
   client padrão seguir redirect, proteger (mesmo critério da P1).

## Testes obrigatórios

- Payload por tipo (imagem/áudio/arquivo) + GET único + débito real.
- Regressão texto-only: corpo byte-idêntico (content string); resposta continua `Content string`.
- Matriz de retry: 4xx com anexos → 1 retry (log); 4xx sem anexos/5xx/cancelado → sem retry;
  GETs não repetidos.
- Admissão: limite, cancelamento via ctx, texto-only intocado.
- Degradação: motivos fechados; nota no prompt; sem `unsupported_media`.
- Respostas hostis ecoando mídia; redirects 307/308 externos conforme requisito 6.
- Separação de tipos: asserção de que `chatChoice.Message` não aceita `Content any` (resposta
  textual) e que os fixtures de resposta não mudaram.

## Critérios de aceite

- `go test ./internal/adapters/ai/opencode/... -count=1` verde.
- `golangci-lint run ./internal/adapters/ai/opencode/...` limpo nos arquivos da spec.
- Sessão OpenCode (`x-opencode-session`) intocada: header e comportamento existentes inalterados.