# Spec E3 — Convergência da suíte compartilhada e limpeza do contrato (issue #35)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/35
Onda: 2 (após merge de E1 e E2 na integração). Depende de: E1 e E2.

## Goal

Fechar a suíte de contrato dos dois estilos no envio inline, remover o vocabulário de recusa
local (`unsupported_type`, `unsupported_mime`) e atualizar comentários/documentação do contrato.

## Escopo

**Dentro:**
- `internal/adapters/ai/openai/input_media.go`
- `internal/adapters/ai/openai/input_media_test.go`
- `internal/adapters/ai/openai/request_body_test.go`
- `internal/adapters/ai/openai/custom_wire_test.go`
- `internal/adapters/ai/openai/custom_retry_test.go`
- Comentários de contrato em `request_body.go`, `complete_chat.go`, `complete_responses.go` e
  `complete_dispatch.go` (sem mudança funcional).

**Fora:**
- Reimplementar E1/E2; alterar `input_chat.go`/`input_responses.go` (já mesclados) salvo ajuste
  estritamente necessário descoberto por teste, que deve ser reportado no plano da E3.
- Alterar histórico de specs em `docs/superpowers/2026-12-18-*`/`2026-12-19-*`.

## Requisitos

1. `input_media.go`: remover `degradeUnsupportedType` e `degradeUnsupportedMIME` e seus ramos em
   `degradeReasonDetail` e `isClosedDegradeReason`. O vocabulário fechado fica com os motivos de
   falha reais (`invalid_url`, `too_large`, `empty_download`, `fetch_failed`,
   `provider_rejected`). Motivo fora do vocabulário continua caindo no detalhe genérico e sendo
   omitido do log.
2. `input_media_test.go`: atualizar o teste de nota sem tipo hostil para um motivo ainda válido
   (`too_large`) e provar que `unsupported_type`/`unsupported_mime` não são aceitos como motivo
   fechado nem geram detalhe específico; manter sanitização de filename, LF e log.
3. `request_body_test.go` (matriz dos dois estilos):
   - fixtures de `/foto.png`, `/clip.mp4` e `/audio.wav` servidas pelo servidor;
   - `v6rbRequest`: 3 partes enviadas (imagem, vídeo como arquivo, áudio), sem nota de degradação,
     3 `retryNotes`; ordem texto + partes na ordem recebida; retry texto-only com texto + 3 notas
     (4 linhas), sem mídia; 3 GETs totais, histórico não baixado, requisição intacta;
   - `v6rbMediaOnly`: imagem inline baixada uma vez, sem parte de texto vazia, retry não vazio;
   - caso "tudo degradado" substituído por falha de fetch (URLs 404): 0 partes, 2 notas
     `fetch_failed`, 2 GETs, content string com texto + notas, sem retry;
   - orçamento agregado de 64 MiB mantido (dois áudios: só o primeiro cabe e é inline);
   - log de degradação por `fetch_failed` (404): um evento por anexo com falha, sem duplicar no
     retry, sem IDs proibidos.
4. `custom_wire_test.go`:
   - `TestV6Wire`: texto congelado e nativo inalterados; `sem_ids_locais` passa a servir bytes e
     provar 1 GET e ausência de URL/IDs no corpo;
   - `TestV6URLSize` substituído por `TestV6InlineSize`, sem alocar 64 MiB: casos `SizeBytes`
     0 e até 64 MiB com payload pequeno servido → parte inline (data URL decodifica para o
     payload) e zero URL do Linktor; `SizeBytes` 64 MiB+1 → `too_large` sem GET, nota de tamanho
     e texto preservado; cobrir Chat e Responses (imagem e arquivo);
5. `custom_retry_test.go`:
   - servidor de teste passa a servir os anexos do fixture e a contabilizar GETs separadamente
     dos POSTs; asserções de chamadas contam POSTs;
   - `v6prRequest` (vídeo + 2 imagens, todas inline): primeiro body com texto + 3 partes (arquivo
     do vídeo, 2 imagens) e sem nota; 3 GETs, 2 POSTs; retry com texto + 3 notas de retirada
     (4 linhas), sem `data:`/partes/URL;
   - `429→401` e `somente mídia` atualizados ao contrato inline;
   - negativos: "tudo degradado" usa anexos 404 (`fetch_failed`, 0 partes, sem retry, content
     string com notas); 5xx, JSON inválido, transporte e nativo sem retry mantidos;
   - `log_matriz`: sem evento de degradação no fixture atual (vídeo não degrada mais); retry loga
     `attachment_count: 3` e mantém a matriz de IDs/segredos; `log_negativos` mantém ausência de
     log de retry e segredos.
6. Comentários de `request_body.go`, `complete_chat.go`, `complete_responses.go` e
   `complete_dispatch.go` atualizados para "toda mídia inline, sem recusa local por tipo/MIME;
   falha de fetch/limite degrada; rejeição do provedor segue retry texto-only". Comentários que
   citam URL de imagem/documento, PDF-only ou `unsupported_*` devem ser corrigidos.
7. Nenhum código de produção fora de `input_media.go` e comentários muda.

## Critérios de aceite

- `rg -n "unsupported_type|unsupported_mime" internal/adapters/ai/openai` não encontra ocorrências
  em produção nem em testes (exceto, se houver, asserção negativa explícita de que não são
  aceitos).
- `rg -n "image_url|file_url|audio_url" internal/adapters/ai/openai/request_body_test.go internal/adapters/ai/openai/custom_wire_test.go internal/adapters/ai/openai/custom_retry_test.go`
  só encontra usos de `input_image`/`input_file`/`input_audio` inline ou proibições; nenhum corpo
  enviado contém URL do Linktor.
- `go test ./internal/adapters/ai/openai/... -count=1` verde (suíte completa do pacote).
- `golangci-lint run ./internal/adapters/ai/openai/...` sem novos avisos.
- Comentários do contrato atualizados e coerentes com o wire inline.
