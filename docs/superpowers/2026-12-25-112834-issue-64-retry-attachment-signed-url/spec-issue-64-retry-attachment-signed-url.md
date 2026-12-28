# Spec — URL assinada do anexo na nota do retry text-only (#64)

## Contexto

Quando o provedor de IA recusa uma parte de mídia inline (ex.: `input_file`/documento
ou `input_audio` no endpoint de outro agente, com HTTP 4xx), o Linktor faz um retry
**somente texto**. Cada anexo enviado vira uma nota gerada em
`mediamap.RetryAttachmentNote` (`internal/adapters/ai/mediamap/prepare.go`):

```
[Anexo document "arquivo.pdf" retirado nesta tentativa somente texto.]
```

A nota carrega apenas tipo e nome. O anexo existe no MinIO e já chega aos adaptadores
com a URL assinada em `MediaAttachment.URL`: as duas entradas de inferência assinam
antes de montar o `CompletionRequest` — `prepareInputMessages`
(`internal/application/usecase/multimodal_input.go`) e `processAIMessage`
(`internal/application/service/bot.go`), ambas via `media.ScopedInputURL` +
`mediaSigner.SignURL`. Essa URL não é incluída no texto do retry.

## Problema

Sem a URL, o agente que recebe o retry text-only não tem como baixar o arquivo e
responde que o anexo não chegou. Caso real: áudio e PDF de um canal WhatsApp para a
API Server do Hermes foram recusados (400) e o agente recebeu somente a nota acima,
sem caminho nem URL para ler a mídia.

## Decisão

Centralizar a mudança em `mediamap.RetryAttachmentNote` (abordagem A, aprovada): um
único ponto de alteração, herdado pelos seis callers — `openai/request_body.go`
(custom Chat/Responses), `openai/input_native.go` (native Chat), `anthropic/provider.go`,
`openrouter/provider.go`, `opencode/provider.go` e `ollama/provider.go`. Sem injeção
de signer nos providers e sem novo campo em `MediaAttachment`: a URL assinada já está
em `att.URL` quando o adaptador monta a nota.

## Comportamento

- Com `att.URL` assinada (ver Validação), a nota passa a ser:

  ```
  [Anexo document "arquivo.pdf" retirado nesta tentativa somente texto. Disponível para download em: <url assinada>]
  ```

  Mantêm-se kind (`InputKind`) e nome sanitizado (`media.SafeFilename`), com os
  fallbacks atuais (`desconhecido` / `anexo`). Sem `exp`/`sig`, a nota é exatamente a
  atual, sem URL.
- A nota permanece **uma linha** e vai **apenas** ao texto do retry enviado ao modelo.
  `AttachmentNote` e `LogAttachmentDegraded` (degradação local e logs) não mudam.
- O gatilho do retry (HTTP 4xx, uma única tentativa, sem novo download) não muda.
- As mensagens de auditoria continuam com a URL durável não assinada
  (`prepareInputMessages` mantém a cópia `audit` separada).

## Validação

A URL só entra na nota quando é URL assinada do media proxy. Helper novo em
`internal/media` (nome proposto: `IsSignedProxyURL`), sobre `storage.MediaKeyFromURL`:

1. a chave do objeto é válida (`storage.MediaKeyFromURL` ok);
2. a query contém `exp` e `sig` não vazios.

URLs duráveis sem assinatura (signer desabilitado — secret vazio, `SignURL` é no-op),
URLs de CDN/externas, `data:`, vazias ou com query parcial são omitidas. Isso impede
expor URL durável/capability quando o signer está desligado e preserva a garantia de
que nenhuma URL não-autorizada vaza para o modelo.

## Revisão da R9

`RetryAttachmentNote` documenta hoje "no URL, id or byte count (R9)". A regra é
revista por decisão explícita de produto: a **URL assinada do próprio anexo** deixa
de ser proibida na nota do retry; **id e byte count continuam proibidos**, e a URL
continua proibida em logs. Testes que garantiam a ausência de URL em qualquer nota
devem ser atualizados para a nova regra (URL assinada presente; demais formas
ausentes).

## Escopo (arquivos esperados)

- `internal/adapters/ai/mediamap/prepare.go` — `RetryAttachmentNote` + docstring.
- `internal/media/urls.go` (+ `internal/media/urls_test.go`) — helper de validação.
- Testes: `internal/adapters/ai/mediamap/prepare_test.go` e fluxos de retry de
  Chat Completions (`openai/input_native_test.go` ou `request_body_test.go`) e
  Responses (`openai/request_body_test.go` / `input_responses_test.go`).
- Nenhum caller de `RetryAttachmentNote` muda; nenhum builder/factory de provider muda.

## Critérios de aceite

- Em um retry somente-texto após 4xx de mídia, cada anexo retirado aparece com sua
  URL assinada do MinIO no texto enviado ao modelo, identificando que está disponível
  para download.
- A URL mantém o escopo do anexo (assinatura válida apenas para o objeto do
  tenant/canal), sem expor credenciais, e só é incluída quando assinada.
- Testes unitários para `RetryAttachmentNote` e para o fluxo de retry em Chat
  Completions e Responses cobrindo a presença da URL; regressão de que notas de
  log/degradação local continuam sem URL.

## Não-objetivos

- Assinar a URL no adaptador, injetar signer nos providers ou alterar
  `mediaSigner.SignURL`, `ScopedInputURL` ou a validade (TTL) das assinaturas.
- Incluir URL em notas de degradação local, em logs ou na tentativa inicial.
- Alterar o comportamento de retry (status, número de tentativas, ordem de anexos).
