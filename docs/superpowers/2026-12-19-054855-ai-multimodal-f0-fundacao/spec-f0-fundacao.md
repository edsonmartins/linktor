# Spec F0 — Fundação multimodal (gate #16 + contratos `service.*` + `internal/media`)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/17 · Fatia **F0** da decomposição
(`plano-orquestrador.md` na pasta orquestradora). Branch: `feat/ai-multimodal-f0-fundacao`.
**Onda 0** — pré-requisito de todas as outras specs.

## Goal

Estabelecer a base compartilhada da inferência multimodal: o gate da issue #16, os contratos
canônicos de anexo em `service` e o pacote `internal/media` (parse/limite de base64, MIME,
filename seguro, escopo de URL e fetch). Nenhuma regra de negócio de entrada/saída ainda — só os
primitivos que as verticais consomem.

## Escopo

**Dentro (tasks do monólito T1–T13):**
- **Gate #16 (T1):** verificar merge de `feat/bot-custom-api-style` em `origin/main`, rebasear,
  revalidar os contratos da #16 no `HEAD` (`EffectiveCustomAPIStyle`, `CreateResponse`,
  `ResponsesResponse`, `ValidateResponses`, `postCustomWithScan`, `customAPIStyle`,
  `ResponsesMinOutputTokens`, `ScanJSON`, `ScanLegacyJSON`), `go build ./...` e `go test ./...`.
- **Contratos `service` (T2/T3):** `MediaAttachment`, `OutputAttachmentIssue`,
  `Message.Attachments`, `CompletionResponse.Attachments`/`AttachmentIssues`,
  `CompletionRequest.MessageID`.
- **Pacote `internal/media`:**
  - `dataurl` (T4/T5): `MaxMediaBytes`, `ResponsesAudioMaxBytes`, `FitsBase64`, `DecodeBase64`,
    `ParseBase64DataURL`.
  - `mime` (T6/T7): `NormalizeMIME`, `ExtensionForMIME`, `DetectMIME`, `ResolveInlineMIME`,
    `TypeForMIME`, `CanonicalType`, `ValidateOutputMedia`.
  - `filename` (T8/T9): `SafeFilename`.
  - `urls` (T10/T11): `ProxyURL`, `ScopedInputURL`.
  - `fetch` (T12/T13): `FetchMedia`, `FetchMediaWithPolicy`, `ErrorReason`, `ErrTooLarge`,
    `ErrInvalidURL`.

**Fora:** qualquer mapeamento de entrada/saída no adapter, processamento no use case, senders,
wiring — pertencem às verticais.

## Dependências

Nenhuma spec precede a F0. A F0 é a fundação; V1–V7 dependem dela.

## Requisitos

1. **Gate #16:** nada é implementado antes de o merge da #16 estar em `origin/main` e os contratos
   revalidados no `HEAD` pós-rebase. Sem stub nem duplicação de contratos da #16.
2. **Contrato canônico aditivo:** campos novos com `omitempty`; mensagens sem anexos produzem
   payloads byte a byte iguais aos atuais. `Data` de saída não é serializado (`json:"-"`).
3. **Tipo canônico derivado do MIME/`Type`:** `image/*`→`image`, `audio/*`→`audio`, `video/*`→
   `video`, demais→`document`; tipos já canônicos são preservados.
4. **Tetos:** `MaxMediaBytes = 64 MiB`; `ResponsesAudioMaxBytes = 50 MiB`. `FitsBase64` confere o
   tamanho decodificado (padding incluído) antes de alocar; `ParseBase64DataURL` lê metadados por
   busca direta (sem `strings.Split` proporcional a separadores) e checa o teto antes do decode.
5. **MIME de saída:** `ValidateOutputMedia` exige MIME concreto detectável (`mimetype.Detect`
   diferente de genérico/desconhecido), valida MIME declarado vs detectado e aplica allowlist não
   ativa (PNG/JPEG/GIF/WebP; WAV/MP3/MP4/OGG/WebM áudio; MP4/WebM/QuickTime vídeo; texto puro),
   rejeitando HTML/SVG/PDF/desconhecido.
6. **Filename seguro:** `SafeFilename` substitui controles C0/C1, CR/LF, aspas, `;`, `/` e `\` por
   `_`, limita a 120 runas e devolve `""` quando não sobra nome utilizável.
7. **Escopo de URL de entrada:** `ScopedInputURL` autoriza só a origem configurada ou path local,
   canonicaliza `/uploads/media/`→`/api/v1/media/`, rejeita `..`, `//`, userinfo, host estranho e
   chave fora de `attachments/<tenant>/...` ou `inbound/<tipo>/<canal>/...`.
8. **Fetch:** `FetchMedia` (cliente legado, teto 64 MiB) e `FetchMediaWithPolicy` (egresso da IA,
   honra `ctx`); `ErrorReason` devolve motivo limitado (`too_large`/`invalid_url`/`fetch_failed`)
   sem URL/credencial.

### Correção obrigatória (achado 5 da 5ª rejeição)

**WebM áudio vs vídeo:** o `mimetype` v1.4.2 detecta o contêiner WebM como `video/webm`;
`audio/webm` é apenas um alias e o detector não inspeciona trilhas. A comparação exata de MIME
declarado rejeitaria áudio WebM válido e, sem declaração, a classificação o enviaria como vídeo.
A F0 deve planejar uma **distinção verificável entre áudio e vídeo WebM** (ex.: tratar WebM como
áudio quando o `Type`/MIME declarado do anexo de saída for áudio, ou inspecionar a trilha quando
possível) e cobrir áudio e vídeo WebM com fixtures reais, conforme a spec-mãe (seção de MIME).

## Contratos-chave

```go
// internal/application/service/ai_provider.go
type MediaAttachment struct {
    ID        string   `json:"id,omitempty"`
    Type      string   `json:"type"`               // image | video | audio | document
    MimeType  string   `json:"mime_type,omitempty"`
    Filename  string   `json:"filename,omitempty"`
    URL       string   `json:"url,omitempty"`
    Data      []byte   `json:"-"`                   // só saída (inline)
    SizeBytes int64    `json:"size_bytes,omitempty"`
}
type OutputAttachmentIssue struct{ Index int; Reason string } // json:"-" no response

type Message struct {
    Role        string            `json:"role"`
    Content     string            `json:"content"`
    Attachments []MediaAttachment `json:"attachments,omitempty"`
}
// CompletionRequest.MessageID string `json:"-"`
// CompletionResponse.Attachments []MediaAttachment `json:"attachments,omitempty"`
// CompletionResponse.AttachmentIssues []OutputAttachmentIssue `json:"-"`
```

```go
// internal/media (assinaturas públicas)
const MaxMediaBytes = 64 << 20
const ResponsesAudioMaxBytes = 50 << 20
func FitsBase64(raw string, limit int) bool
func DecodeBase64(raw string, limit int) ([]byte, bool)
func ParseBase64DataURL(raw string, limit int) (declared string, data []byte, ok bool)
func NormalizeMIME(m string) string
func ExtensionForMIME(mimeType string) string
func DetectMIME(data []byte) (string, bool)
func ResolveInlineMIME(declared string, data []byte) (string, bool)
func TypeForMIME(mime, hint string) string
func CanonicalType(mimeType string) string
func ValidateOutputMedia(declared string, data []byte) (string, bool)
func SafeFilename(name string) string
func ProxyURL(base, key string) string
func ScopedInputURL(raw, base, tenant, channelType, channelID string) (string, bool)
func FetchMedia(ctx context.Context, mediaURL, fallbackName string) ([]byte, string, error)
func FetchMediaWithPolicy(ctx context.Context, mediaURL, fallbackName string, policy egress.Policy) ([]byte, string, error)
func ErrorReason(err error) string
```

## Critérios de aceite

- Gate #16 registrado: `$sha16`/`$base`, contratos encontrados no `HEAD`, build e suíte verdes.
- `internal/media` com testes unitários determinísticos para cada função pública (limite antes do
  decode, canonicalidade, separadores sem alocação proporcional, escopo de URL, sanitização de
  filename, `ValidateOutputMedia` rejeitando ativo/divergente/sem MIME).
- Contratos `service` com teste de tags JSON: sem anexos o campo não aparece; `Data` nunca
  serializa; `MessageID`/`AttachmentIssues` não serializam.
- Áudio e vídeo WebM distinguíveis por fixture real (achado 5).
- `go test ./internal/media/... ./internal/application/service/...` verde; payload texto-only
  inalterado.

## Testes

Unitários no pacote `media` (dataurl, mime, filename, urls, fetch) e no `service` (contratos). O
gate #16 é verificação de build/suíte, não teste unitário. Sem JetStream nem adapter nesta fatia.