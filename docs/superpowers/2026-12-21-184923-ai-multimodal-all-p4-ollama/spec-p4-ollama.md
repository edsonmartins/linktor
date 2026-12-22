# Spec P4 — Ollama: inferência multimodal (issue #46)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/46
Onda: 1 (paralela a P1–P3/P5). Depende de: F0 (mergeada na integração).

## Goal

O adapter Ollama preenche o campo `messages[i].images` (base64 **sem** prefixo `data:`, já existe
em `client.go:95` mas nunca é preenchido) com as imagens dos anexos, degradando localmente os tipos
sem slot, com admissão, retry texto-only único e erros tipados sem corpo upstream.

## Escopo

**Dentro:**
- `internal/adapters/ai/ollama/`: `client.go` (erros tipados + redirect), `provider.go`
  (mapeamento), testes.

**Fora:**
- pacote openai/mediamap (consumidos); use case/wiring; demais adapters.

## Requisitos

1. **Wire** — schema `/api/chat` (`client.go:162`): imagens vão em `messages[i].images`
   (**por mensagem**, não na raiz — `client.go:84–95,162`), strings base64 **sem prefixo `data:`**;
   texto permanece em `messages[i].content`.
2. **Matriz de capacidade (m6)** — predicado `Supports`: apenas `kind == "image"` tem slot;
   áudio, vídeo, document e outros → **degradação local + nota** com motivo fechado
   `unsupported_media` (prompt + log); sem GET para tipo não suportado. MIME de imagem fora dos
   suportados pelo modelo é decisão do provider (rejeição → retry único), não há whitelist local
   além do kind.
3. **Admissão** — `mediamap.DefaultAdmission.Acquire(ctx)` antes do primeiro GET quando há anexos;
   `Release` defer até o fim do retry; texto-only não adquire.
4. **Erros tipados (M4 + m4)** — `client.go:176–182` formata `API error (%d): %s` com corpo bruto:
   tipificar com status HTTP **sem corpo upstream**; atualizar os testes correspondentes.
5. **Redirect de POST** — `client.go:59–61` usa `http.Client` padrão: proteger o POST contra
   redirect para host diferente do endpoint configurado.
6. **Representação texto-only preservada** — sem anexos: `content` string e `images` omitido
   (`omitempty`) — corpo byte-idêntico ao atual.

## Testes obrigatórios

- `images` preenchido: uma e várias imagens por mensagem (ordem preservada); base64 decodifica para
  os bytes do GET; sem prefixo `data:`; GET único por anexo; débito do tamanho real.
- Matriz de degradação: áudio, vídeo, `document`, tipo desconhecido → nota `unsupported_media` +
  log com motivo registrado; sem GET.
- Regressão texto-only: corpo byte-idêntico (`images` ausente).
- Matriz de retry: 4xx com anexos → 1 retry texto-only (log); 4xx sem anexos/5xx → sem retry;
  ctx cancelado → sem retry; GETs não repetidos.
- Admissão: limite, cancelamento via ctx, texto-only intocado.
- Respostas hostis ecoando mídia e redirects 307/308 externos: sem vazamento de host/corpo.

## Critérios de aceite

- `go test ./internal/adapters/ai/ollama/... -count=1` verde.
- `golangci-lint run ./internal/adapters/ai/ollama/...` limpo nos arquivos da spec.
- Nenhum erro resultante carrega corpo upstream.