# Spec V2 — Senders/outbound: fetch compartilhado + sanitização de filename

Issue: https://github.com/LeonardoDiasRR/linktor/issues/17 · Fatia **V2** da decomposição
(`plano-orquestrador.md`). Branch: `feat/ai-multimodal-v2-senders`. **Onda 1** — paralela às
demais verticais. Base do PR: branch da F0.

## Goal

Extrair o `FetchMedia` de `internal/outbound` para `internal/media` (já feito na F0) e migrar os
senders (email, mattermost, slack) para o helper compartilhado, sanitizando o `filename` derivado
de metadado do provedor/URL antes de montar cabeçalhos MIME. Remove o fetch duplicado de
`internal/outbound`.

## Escopo

**Dentro (tasks do monólito T14, T38–T44):**
- **T14:** teste de sanitização de filename nos cabeçalhos MIME do sender de email.
- **T38/T39:** email — sanitizar filename no `buildOutboundEmail` e migrar para
  `media.FetchMedia`.
- **T40:** mattermost — migrar as duas chamadas `outbound.FetchMedia` para `media.FetchMedia`;
  logs de fallback com `media.ErrorReason`.
- **T41:** slack — idem mattermost.
- **T42/T43:** remover o teste duplicado e o `fetch.go` de `internal/outbound`.
- **T44:** teste de regressão de payload texto-only no OpenRouter (garante que nada vazou).

**Fora:** o use case, o wiring e a implementação do adapter de IA (V6). Esta fatia toca
`internal/adapters/{email,mattermost,slack}` e remove `internal/outbound/fetch*.go`; o T44 é apenas
um guard de regressão do payload texto-only do OpenRouter (roda cedo, depende só da F0).

## Dependências

- **F0** (`media.FetchMedia`, `media.SafeFilename`, `media.ErrorReason`).

## Requisitos

1. **Filename sanitizado:** o nome de anexo vindo de metadado do provedor ou derivado de URL
   (percent-encoded) é sanitizado (`media.SafeFilename`, fallback `"file"`) antes de virar
   `Attachment.Filename` e cabeçalhos MIME. CR/LF, aspas, `;` e separadores de path não alteram
   headers (sem injeção de `Bcc:`/`X-Injected:`).
2. **Fetch compartilhado:** senders usam `media.FetchMedia` (não mais `outbound.FetchMedia`).
3. **Logs sanitizados:** fallbacks de upload nativo logam `media.ErrorReason(err)` (motivo
   limitado), nunca `err.Error()` bruto com URL.
4. **Remoção do duplicado:** `internal/outbound/fetch.go` e seu teste são removidos; nenhuma
   chamada qualificada `outbound.FetchMedia(` permanece no repositório.
5. **Regressão OpenRouter:** payload texto-only do OpenRouter permanece byte a byte igual mesmo
   com `service.Message.Attachments` presente no JSON de entrada (ignorado).

## Contratos-chave

```go
// internal/adapters/email/sender.go — buildOutboundEmail
data, name, err := mediafetch.FetchMedia(ctx, m.URL, m.Filename)
// name = mediafetch.SafeFilename(name); fallback "file"
// internal/adapters/{mattermost,slack}/sender.go — sendMedia/sendMediaGroup
// usam mediafetch.FetchMedia; logs: zap.String("reason", mediafetch.ErrorReason(err))
```

Consome de F0: `media.FetchMedia`, `media.SafeFilename`, `media.ErrorReason`.

## Critérios de aceite

- Filename malicioso explícito e derivado de URL não introduzem `\r`/`\n`/aspas/`/`/`\` nem
  injetam headers no MIME bruto do email.
- Mattermost e slack buscam mídia via `media.FetchMedia` e logam motivo sanitizado.
- `git grep -nE '\boutbound\.FetchMedia[[:space:]]*\(' -- '*.go'` retorna vazio;
  `internal/outbound/fetch.go` e `fetch_test.go` removidos.
- `go test ./internal/adapters/email/... ./internal/adapters/mattermost/... ./internal/adapters/
  slack/... ./internal/outbound/... ./internal/adapters/ai/openrouter/...` verdes; payload
  texto-only do OpenRouter idêntico.

## Testes

T14 (sanitização de filename no email), T44 (regressão OpenRouter) e os testes existentes dos
senders. Sem JetStream nem adapter de IA.