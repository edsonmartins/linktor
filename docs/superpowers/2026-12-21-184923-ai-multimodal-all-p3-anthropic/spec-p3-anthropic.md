# Spec P3 — Anthropic: inferência multimodal (issue #46)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/46
Onda: 1 (paralela a P1/P2/P4/P5). Depende de: F0 (mergeada na integração).

## Goal

O adapter Anthropic passa a enviar imagem (blocos `image` base64) e PDF (bloco `document`) com
degradação local dos tipos sem slot, admissão de mídia, retry texto-only único e erros tipados sem
conteúdo upstream.

## Escopo

**Dentro:**
- `internal/adapters/ai/anthropic/`: `client.go` (blocos + erros tipados + redirect),
  `provider.go` (mapeamento), testes; `client_test.go:170` (atualização m4).

**Fora:**
- pacote openai/mediamap (consumidos); use case/wiring; demais adapters.

## Requisitos

1. **Blocos** — estender `ContentBlock` (`client.go:89–93`, hoje só `Type`/`Text` com comentário
   "Image content would go here for multimodal"):
   - imagem: `{"type":"image","source":{"type":"base64","media_type":<MIME>,"data":<base64 puro>}}`;
   - PDF: `{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":<base64 puro>}}`.
2. **Matriz de capacidade (M6 + m6)** — predicado `Supports`:
   - `image` ∧ MIME ∈ {jpeg, png, gif, webp} → bloco `image`;
   - `document` ∧ `application/pdf` → bloco `document`;
   - demais MIMEs de imagem, áudio, vídeo e outros arquivos → **degradação local + nota** com motivo
     fechado `unsupported_media` (prompt + log); sem GET para tipo não suportado.
   Limites externos do provider (imagem codificada, páginas de PDF) **não** são contados localmente:
   excedente vira rejeição do provider → retry único.
3. **Admissão** — `mediamap.DefaultAdmission.Acquire(ctx)` antes do primeiro GET quando há anexos;
   `Release` defer até o fim do retry; texto-only não adquire.
4. **Erros tipados (M4 + m4)** — `client.go:155–165` formata erro com `apiErr.Error.Message`/corpo
   bruto: tipificar com status HTTP + tipo de erro, **sem texto/corpo upstream**; atualizar
   `client_test.go:170` para status tipado e ausência de conteúdo upstream.
5. **Redirect de POST** — `client.go:59–61` usa `http.Client` padrão (segue redirects): proteger o
   POST multimodal contra redirect para host diferente do endpoint configurado.
6. **Representação texto-only preservada (M6)** — sem anexos, content permanece **array de
   `ContentBlock`** (como hoje — a Anthropic não usa string); tratamento do system prompt de
   `provider.go:150–167` intacto.

## Testes obrigatórios

- Blocos por tipo: imagem JPEG/PNG/GIF/WebP (source base64 decodifica para os bytes do GET);
  PDF → `document`; MIME declarado normalizado; filename/MIME resolvido via mediamap.
- Matriz de degradação: `image/bmp` e demais MIMEs de imagem fora da whitelist, áudio, vídeo,
  `application/zip` → nota `unsupported_media` + log com motivo registrado; **sem GET**.
- Regressão texto-only: array de blocos idêntico ao atual; system prompt intacto.
- Matriz de retry: 4xx com anexos → 1 retry texto-only (log); 4xx sem anexos/5xx/código ambíguo →
  sem retry; ctx cancelado → sem retry; GETs não repetidos.
- Admissão: limite, cancelamento via ctx, texto-only intocado.
- Respostas hostis ecoando mídia e redirects 307/308 externos: sem vazamento de host/corpo.
- `client_test.go:170` atualizado (m4).

## Critérios de aceite

- `go test ./internal/adapters/ai/anthropic/... -count=1` verde.
- `golangci-lint run ./internal/adapters/ai/anthropic/...` limpo nos arquivos da spec.
- Nenhum erro resultante carrega texto/corpo upstream; nenhum `unsupported_media` fora do log/nota.