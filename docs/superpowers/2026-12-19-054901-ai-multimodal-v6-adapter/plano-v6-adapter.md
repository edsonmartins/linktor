# V6 — Adapter OpenAI multimodal custom (#17) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Enviar e receber mídia em Chat Completions e Responses exclusivamente em `Provider.Complete` custom, preservando os bytes da #16 sem anexos.

**Architecture:** O provider resolve defaults e desvia toda completion custom para um slot global antes de preparar a entrada. Mapeadores privados produzem mensagens reutilizáveis no retry; o client limita o JSON e faz scan antes do decode. Chat extrai por item; Responses usa uma única validação/extração da V3.

**Tech Stack:** Go 1.26.0 (`go.mod`), `encoding/json`, `net/http/httptest`, `testify`, `pkg/logger`/zap, `internal/media`, `internal/egress`, `custombody`; sem dependências novas ou JetStream.

## Global Constraints

- Autoridade: [spec V6](spec-v6-adapter.md), §§ Requisitos, Contratos-chave, Critérios de aceite e Testes; [orquestrador](../2026-12-19-054854-ai-multimodal-orchestrator/plano-orquestrador.md), onda 2, T53–T77. IDs abaixo são locais ao plano inteiro, não ao monólito superado.
- Branch `feat/ai-multimodal-v6-adapter`, PR para `feat/ai-multimodal-f0-fundacao`, não `main`. Só executar após APROVADO do plano pelo `revisor-senior`.
- R1: só `CustomEndpoint == true`; OpenAI nativo e OpenRouter inalterados. Só a mensagem atual recebe anexos, sem reconstruir anexos do histórico.
- R2: não alterar `ChatMessage`, `ChatCompletionRequest`, `ChatCompletionResponse`, `ResponsesRequest`; tipos wire multimodais privados.
- R3: JSON texto-only byte a byte idêntico à #16; `content` string, inclusive vazio. Não enviar IDs locais.
- R4: texto/notas antes das partes em ordem; imagem URL, áudio inline, PDF inline no Chat, documento URL em Responses; degradar com nota e `ai_attachment_degraded`. 64 MiB binários por mídia e agregado inline por direção; `audio_url` Responses ≤ 50 MiB **codificados**, prefixo incluso.
- R5: só 4xx com parte realmente enviada permite um retry texto-only; preservar histórico/notas, acrescentar uma nota por parte retirada e logar `ai_multimodal_retry_text_only`.
- R6: extrair por MIME em ordem, `media.SafeFilename`, MIME detectável para bytes, descartes individuais, sem citações/anotações; `output_text.text` estrito.
- R7: um slot por processo, espera cancelável, liberação em toda saída, inclusive erros e retry.
- R8: 88 MiB por corpo JSON completo em cada direção só em completion custom, mesmo sem anexos; `ScanCompletionJSON` com 32.768 tokens JSON. Demais leituras custom 4 MiB, OpenRouter 8 MiB, nativo `io.ReadAll`.
- R9: `*APIStatusError` via `errors.As`, somente status. Nenhum log com URL, credencial, bytes, conteúdo, MIME bruto ou erro de transporte bruto.
- **Revisão 2 — IDs em logs (R9):** em degradação e retry só permitir `message_id` UUID canônico minúsculo; omitir o campo se inválido. Nunca emitir `conversation_id` nem `attachment_id`. Matriz de teste dos dois eventos: controle com três UUIDs válidos e, em cada campo `req.MessageID`, `req.ConversationID`, `Att.ID` separadamente, URL assinada e credencial `Bearer` com sentinelas distintas. Verificar chaves no JSON e ausência das sentinelas em toda a saída.
- Sem transcodificação, Files API, `file_id`, vídeo de entrada ou alteração de concorrência NATS. Só o controller faz commits individuais na execução; nenhuma tarefa escreve segundo arquivo.

---

## Baseline, limites e aceite

PowerShell, Windows/amd64, HEAD `16ff844`, Go 1.27.4: `go test ./internal/adapters/ai/openai/... ./internal/adapters/ai/openrouter/...` → **177 testes passaram em 2 pacotes** antes do plano.

**Revisão 4 — lint A5.** `.golangci.yml` v1 habilita `unused` sem exceções nesses pacotes, mas golangci-lint v1.64.8 saiu 1 (export data v5, máximo v2). Executar diretamente o analisador `unused` do Staticcheck (`U1000`, inclusive testes), sem carregar/migrar o YAML v1. `go run` com versão fixa não altera o módulo. Baseline real em `ef37398`, na raiz, após download:

```powershell
go version
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -checks=U1000 ./internal/adapters/ai/openai/... ./internal/adapters/ai/openrouter/...
"exit=$LASTEXITCODE"
```

```text
go version go1.27.4 windows/amd64
exit=0
```

| Aceite da spec | Prova |
|---|---|
| A1 — matriz, nota/log, bytes #16, isolamento | R1–R4; testes 1, 4–7, 11–13; integração 30 |
| A2 — um único retry e negativos | R5/R9; testes 2, 8, 11–13, 15 |
| A3 — extração mista, ordem, descartes e MIME | R6; testes 9, 10, 12, 13, 16 |
| A4 — exclusão, cancelamento, orçamento seletivo | R7/R8; testes 2, 3, 14, 16; integração pública 30 |
| A5 — pacotes verdes e sem `unused` | R1/R2, achado 7; 21 e 30 + gate final |

**Handoffs (somente leitura):**

- F0 `internal/application/service/ai_provider.go`: `CompletionRequest.Messages []service.Message`, `Message.Attachments []service.MediaAttachment` (`ID, Type, MimeType, Filename, URL string`, `Data []byte`, `SizeBytes int64`); saída `CompletionResponse.Attachments` e `AttachmentIssues []service.OutputAttachmentIssue{Index int, Reason string}` (índice de mídia começa em 1). `MessageID`/`ConversationID` para correlação, não payload.
- F0 `internal/media/{fetch,mime,dataurl,filename}.go`: reutilizar os limites, normalização, detecção, decode limitado e política de download. `internal/egress` mantém proteção de endpoint e redirects.
- V3 `internal/adapters/ai/custombody/{custombody,media}.go` já integrada. Não modificar scanner, aliases, validador ou sonda. `ValidateResponsesAndMedia(*ResponsesResponse,string) ([]OutputMedia,[]MediaDiscard,error)` entrega inclusive descartes em erro de resposta inválida.
- V4 `internal/application/usecase/multimodal_input.go` prepara a última mensagem, garante escopo das URLs e trata não-custom (`ai_attachment_not_forwarded_non_custom`). V4 recebe issues para notas/log, busca URLs de saída com `egress.Policy`/mesmo `AllowLocal`, valida MIME antes de upload e controla storage/auditoria. Não baixar saídas no adapter. V7 cuida de `cmd/server` e integração. Nenhuma edição nesses pacotes, nos outros providers ou no OpenRouter.

## Arquivos e execução

Todos em `internal/adapters/ai/openai/`. Dos sete arquivos existentes, modificar só `client.go` (HTTP e política) e `provider.go` (roteamento). Criar `custom_types.go` (wire e mensagem intermediária), `input_media.go` (download/degradação), `input_chat.go` e `input_responses.go` (matrizes), `request_body.go` (serialização), `retry.go` (tentativas), `extract_media.go` (candidatos e conversão), `extract_chat.go` (decoder), `completion_slot.go` (slot), `complete_chat.go` e `complete_responses.go` (execução por estilo), `complete_dispatch.go` (escopo do slot). Os 16 arquivos de teste das tasks 1–16 são independentes e especificam cada fronteira antes da produção.

**Revisão 1 — Verify isolado.** No despacho o controller fornece `$base` (SHA completo do commit aprovado contendo as dependências, sem pendências de revisão). Fixar o mesmo SHA para RED/GREEN. Carregar a função na raiz em PowerShell, sem salvar script. Cada chamada extrai um snapshot privado, sem consultar índice ou fontes do worktree salvo o único arquivo de `Files:`: teste se não houver `$add`, fonte caso contrário (ausente antes de criar). `go test -run` também compila outros testes; até 29 selecionar só o teste indicado. Em 30 todas as fontes e testes anteriores já estão integrados.

```powershell
function V6($test,$add='') {
  $ErrorActionPreference='Stop'
  $d='internal/adapters/ai/openai'
  $file=if ($add) { "$d/$add.go" } else { "$d/${test}_test.go" }
  $tmp=Join-Path "$env:TEMP/opencode" ([guid]::NewGuid().ToString())
  New-Item -ItemType Directory -Path $tmp | Out-Null
  try {
    git archive --format=tar "--output=$tmp/base.tar" $base -- go.mod go.sum internal pkg
    if ($LASTEXITCODE) { throw 'git archive' }
    tar -xf "$tmp/base.tar" -C $tmp
    if ($LASTEXITCODE) { throw 'tar' }
    if (Test-Path $file) { Copy-Item $file "$tmp/$file" -Force }
    Push-Location $tmp
    try {
      if ($test -eq 'integration') {
        go test -count=1 "./$d" -run '^TestV6(Wire|URLSize|PublicRetry|Budget|PublicSlot|Dispatch)$'
      } else {
        $f=@(Get-ChildItem "$d/*.go" -Exclude '*_test.go' -Name | ForEach-Object { "./$d/$_" })
        go test -count=1 @f "./$d/${test}_test.go"
      }
      "exit=$LASTEXITCODE"
    } finally { Pop-Location }
  } finally { Remove-Item $tmp -Recurse -Force }
}
```

**Protocolo obrigatório por task:** executar o `Verify` indicado; nos testes registrar o RED específico (símbolo novo ausente ou asserção de comportamento, nunca erro incidental) e identificar a task GREEN. Em produção repetir o RED antes da edição, executar os passos e repetir o mesmo comando para PASS. Formatar só o arquivo da task; registrar comando, saída e deixar sem stage/commit. Controller: atualizar `code-review-graph update` (se branch divergente, `code-review-graph build`), commit serial só desse arquivo e revisão de especificação/qualidade por `revisor-pleno` com fallback `revisor-senior`. Liberar dependentes apenas após aprovação e commit. Um RED contratual é a entrega do teste, não aprovação do produto.

**Fixtures comuns, sem dependência entre testes:** `package openai`, cada arquivo autocontido com subtestes/closures locais; `httptest.NewServer`, `BaseURL` terminado em `/v1/`, `CustomEndpoint` e `AllowLocalEndpoints` verdadeiros salvo negativo, rate alto, contexto com prazo. Capturar método/path/body/contagens por canal ou mutex; asserts fatais só na goroutine do teste. Sem rede real, sleeps ou paralelismo para limites grandes. PNG reconhecível: assinatura hexadecimal `89504e470d0a1a0a` seguida de IHDR e padding para o tamanho; confirmar `media.DetectMIME` antes da asserção. Para logs usar subprocesso do próprio teste com `logger.Init("warn","json")` como `internal/application/usecase/generate_ai_response_output_logs_test.go`, verificando JSON e ausência de sentinelas. Cada `Verify` inclui todos os testes do arquivo.

**Notação das interfaces:** `Req` = `*service.CompletionRequest`, `Resp` = `*service.CompletionResponse`, `Att` = `service.MediaAttachment`, `Issue` = `service.OutputAttachmentIssue`, `Ctx` = `context.Context`, `Raw` = `json.RawMessage`. São abreviações do plano, não aliases a criar. Prefixo `p.` indica receiver `*Provider`, `c.` indica `*Client`. Assinatura **C** = `(ctx context.Context, req *service.CompletionRequest, model string, maxTokens int, temperature float64, startTime time.Time) (*service.CompletionResponse, error)`; **M** = `(context.Context, *service.CompletionRequest, service.MediaAttachment, int) (any, int, string)` → parte, bytes aceitos, motivo fechado; último argumento é saldo disponível.

## Phase 1: Contratos RED

> **Execution:** non-blocking — nível 1, 16 tasks, um subagente independente por task assim que disponível, sem barreira de fase.

### Task 1: Fixar representação privada (R2/R3 → A1)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/custom_types_test.go`

**Interfaces:** especifica `textContent(string) customContent`, `chatPartsContent([]customChatPart) customContent`, `responsesPartsContent([]customResponsesPart) customContent`.

- [ ] Em `TestV6Content`, comparar `json.Marshal` dos conteúdos com o marshal da própria string (`""`, aspas, `<>&`, quebras e Unicode) ou do slice com um elemento `Type`/`Text` (`text` e `input_text`). Exigir array real sem base64, campos alheios ou duplo escape.
- [ ] **Verify:** `V6 custom_types` → RED `undefined: textContent` e construtores; GREEN 17.

### Task 2: Fixar fronteira HTTP custom (R8/R9 → A2/A4)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/custom_http_test.go`

**Interfaces:** `c.postCompletion(Ctx,string,[]byte,any,bool) error`, `c.allowLocal bool`, `*APIStatusError`, `c.postCustom` e `c.postCustomWithScan` existentes.

- [ ] `TestV6HTTP`: para 401/422/503 com segredo no corpo, verificar `errors.As` após wrapping, `StatusCode`, mensagem exata `API error (401)` no caso 401 e ausência de segredo também nas rotas legadas. Conferir `allowLocal` para ambos os valores.
- [ ] Enviar JSON válido preenchido com espaços até 88 MiB e +1; limite passa e excesso não chega ao servidor. Responder com JSON de mesmos tamanhos; rejeitar excesso inclusive sem Content-Length. Helper legado aceita 4 MiB e rejeita +1 na leitura. Usar streams e casos sequenciais.
- [ ] Para resposta de 200 sem Content-Length, usar `RoundTripper` local com `Body` contador de 89 MiB; exigir erro após exatamente `(88<<20)+1` bytes lidos. Testar `logMessageIDField(string) []zap.Field`: UUID canônico passa, vazio, maiúsculo e URL não geram campo.
- [ ] Para ambos os valores de strict, array de 32.766 zeros + delimitadores passa, mais um falha antes do decode (destino `Raw`); duplicata tokenless passa em Chat, falha em Responses; chave refletida falha nos dois com token.
- [ ] **Verify:** `V6 custom_http` → RED método/tipo/campo ausentes; GREEN 18.

### Task 3: Fixar semântica do slot (R7 → A4)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/completion_slot_test.go`

**Interfaces:** `acquireCustomCompletionSlot(Ctx) (func(),error)`.

- [ ] `TestV6Slot`: adquirir; com slot ocupado, segundo contexto expira e retorna `context.DeadlineExceeded`, release nil. Liberar e readquirir. Contexto previamente cancelado mesmo livre dá `context.Canceled`; próxima aquisição funciona. Garantir cleanup em falha e prazo em toda espera.
- [ ] **Verify:** `V6 completion_slot` → RED função ausente; GREEN 19.

### Task 4: Fixar download e notas seguros (R4 → A1)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/input_media_test.go`

**Interfaces:** `p.fetchAttachmentMedia(Ctx,Att,int) ([]byte,string)`, `attachmentNote(Att,string) string`, `combineTextNotes(string,[]string) string`, `logAttachmentDegraded(Req,Att,string)`.

- [ ] `TestV6Fetch`: URL com usuário/senha, host ausente, fragmento ou esquema inválido → `invalid_url`, zero GET. Loopback negado com AllowLocal false; com true GET sem Authorization, 404 → `fetch_failed`, zero bytes → `empty_download`, bytes acima do saldo declarado ou efetivo → `too_large`; sucesso com saldo exato.
- [ ] `TestV6Notes`: conteúdo preservado sem trim, junção com LF sem linha inicial vazia, nome `a/b.pdf` vira `a_b.pdf`. Aplicar matriz da revisão 2 a `logAttachmentDegraded` (`ai_attachment_degraded`), type e reason fechados, sem query assinada, token, bytes, MIME ou tipo hostil.
- [ ] **Verify:** `V6 input_media` → RED helpers ausentes; GREEN 21.

### Task 5: Especificar entrada Chat (R4 → A1)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/input_chat_test.go`

**Interfaces:** `p.mapChatAttachment` com assinatura M; verificar parte via JSON, sem depender do tipo Go concreto.

- [ ] `TestV6ChatInput`: imagem → `type=image_url`, `image_url.url` igual à URL original, sem GET. WAV/x-wav → `input_audio.format=wav`, MPEG/mp3 → `mp3`, `input_audio.data` base64 puro igual aos bytes do GET. PDF → `type=file`, `file.file_data` com prefixo `data:application/pdf;base64,`, `file.filename` sanitizado.
- [ ] Comparar bytes debitados (URL zero, inline tamanho real), parte nil e débito zero para vídeo, tipo desconhecido, Ogg, não PDF, URL inválida, download vazio ou acima do saldo. Nenhum GET para tipo/MIME não suportado.
- [ ] **Verify:** `V6 input_chat` → RED método ausente; GREEN 24.

### Task 6: Especificar entrada Responses (R4 → A1)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/input_responses_test.go`

**Interfaces:** `p.mapResponsesAttachment` com assinatura M.

- [ ] `TestV6ResponsesInput`: verificar `input_image` com `image_url` string e `input_file` com `file_url` e `filename` seguro, sem GET, inclusive documento não PDF. Para `audio/wav`, `audio/mpeg`, `audio/mp4`, `audio/webm`, `audio/ogg`, exigir `input_audio`, `format.type` canônico e `audio_url` data URL decodificando para o GET; testar aliases e parâmetros.
- [ ] Para prefixo `data:audio/wav;base64,`, maior tamanho bruto que cabe = `3*floor((50 MiB-len(prefixo))/4)`; passa, +1 degrada mesmo com tamanho desconhecido. Vídeo, MIME não aceito e download vazio não debitam saldo nem produzem parte.
- [ ] **Verify:** `V6 input_responses` → RED método ausente; GREEN 25.

### Task 7: Congelar bytes e teto das URLs públicas (R1–R4 → A1/A5)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/custom_wire_test.go`

**Interfaces:** `p.Complete(Ctx,Req) (Resp,error)` existente; oráculos #16 `ChatCompletionRequest` e `ResponsesRequest`.

- [ ] `TestV6Wire`: comparar bytes capturados sem reserializar com `json.Marshal` dos structs #16 preenchidos independentemente: system, histórico user/assistant, texto vazio e escapado, sem mensagens (`[]`), defaults, `MaxTokens=3`, temperatura custom, IDs locais. Responses `store:false`, mínimo 16 e sem temperatura. Nativo mesmo com estilo Responses e anexo mantém Chat textual, sem GET.
- [ ] `TestV6URLSize`: imagem nos dois estilos e documento Responses com `SizeBytes` 0, 64 MiB e +1: URL enviada nos dois primeiros, nota de tamanho no último; zero downloads em todos. Fornecer resposta textual válida por rota.
- [ ] **Verify:** `V6 custom_wire` → bytes/nativo já verdes; RED ausência de partes/notas; GREEN 30.

### Task 8: Especificar retry por status (R5/R9 → A2)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/retry_test.go`

**Interfaces:** `c.postWithRetry(Ctx,Req,string,[]byte,func() ([]byte,error),int,any,bool) error`; argumentos após path: corpo, reconstrução, contagem, destino, strict.

- [ ] `TestV6Retry`: servidor devolve 400 ou 499 e depois sucesso; obter duas chamadas e uma reconstrução. Segundo 422 encerra com erro do segundo status. Reconstrução falha → nenhum segundo POST. 399 sem redirect, 500, zero partes ou contexto cancelado não reconstroem.
- [ ] Aplicar matriz da revisão 2 com `Att` na última mensagem de `req`. Verificar `ai_multimodal_retry_text_only` uma vez por retry com status, número de partes, sem URL/token/base64. Não depender de `APIStatusError` no teste: comparar a mensagem externa.
- [ ] **Verify:** `V6 retry` → RED método ausente; GREEN 22.

### Task 9: Especificar candidatos de mídia (R6/R8 → A3)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/extract_media_test.go`

**Interfaces:** `resolveChatMedia(custombody.OutputMedia,[]string,[]string,int) (custombody.OutputMedia,string)`, `outputAttachment(custombody.OutputMedia,int) Att`.

- [ ] `TestV6Media`: userinfo, fragmento e base64 inválido na primeira alternativa não mascaram outra URL HTTP(S) ou PNG data URL válido; testar alternativa em data após URL inválida. Sem candidato → `invalid_media`; bytes genéricos (confirmar `DetectMIME` falso) mesmo com MIME declarado → `undetectable_mime`.
- [ ] PNG com saldo exato passa, saldo menor falha; conferir `Type` pelo MIME mesmo contra hint, fallback pelo hint sem MIME em URL, nome sanitizado/`image-2.png`, tamanho e exclusividade URL/Data.
- [ ] **Verify:** `V6 extract_media` → RED funções ausentes; GREEN 20.

### Task 10: Especificar decoder Chat por item (R6 → A3)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/extract_chat_test.go`

**Interfaces:** `extractChat(Raw,string) (Resp,error)` recebe envelope e chave normalizada.

- [ ] `TestV6ExtractChat`: `choices[0]` com texto em string ou partes A/B, `image_url`, `audio`/`input_audio`/`output_audio`, `file`/`input_file`/`output_file`, `video`/`video_url`/`output_video`, genérica `mime_type`+`url`; depois `message.audio` e `message.images`. Verificar texto `AB`, ordem e metadados, alternativas aninhadas, sem segunda choice nem `annotations`, `url_citation` ou `file_citation` mesmo com MIME.
- [ ] Intercalar campo de tipo errado, inválido e MIME indetectável entre válidos; confirmar issues 1-based `invalid_part`, `invalid_media`, `undetectable_mime`, preservando irmãos inclusive se audio ou uma imagem vier malformada. Só mídia válida passa; sem choices, vazio sem mídia ou chave dividida entre textos falham. Conferir log sanitizado de descarte se resposta inteira inválida.
- [ ] **Verify:** `V6 extract_chat` → RED função ausente; GREEN 23.

### Task 11: Especificar montagem e reconstrução (R2–R5 → A1/A2)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/request_body_test.go`

**Interfaces:** `p.mapMessages(Ctx,Req,bool) ([]mappedMessage,int,error)` e `requestBody([]mappedMessage,string,int,float64,bool,bool) ([]byte,error)`; flags Responses e texto-only.

- [ ] `TestV6Bodies`: system, histórico com anexo que não deve sair, última user com texto, imagem, vídeo e áudio WAV. Para ambos estilos, contar duas partes enviáveis; exigir primeiro texto com nota de vídeo, depois imagem e áudio nessa ordem; retry com três notas uma vez cada, strings em todas as mensagens, mesmo modelo/histórico, um único GET total; request original intacto.
- [ ] Testar só mídia sem texto (sem parte de texto vazia, retry não vazio), tudo degradado (string com notas, count zero), cancelamento e dois downloads com soma >64 MiB (só primeiro cabe). Verificar um log por degradação, não duplicado no retry.
- [ ] **Verify:** `V6 request_body` → RED mapeamento/builder ausentes; GREEN 26.

### Task 12: Especificar completion Chat (R3–R6/R9 → A1–A3)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/complete_chat_test.go`

**Interfaces:** `p.completeCustomChat` assinatura C.

- [ ] `TestV6CompleteChat`: capturar POST `/v1/chat/completions`, `max_tokens=3`, temperatura, imagem e texto; 415 seguido de 200 com string e `message.images`; exigir segundo body textual com nota, resposta com imagem, modelo retornado, usage 3/2/5, finish_reason e latência não negativa.
- [ ] 200 com conteúdo vazio sem mídia → erro sem novo POST. Com texto-only na entrada, 200 com array misto e descarte → preservar texto, mídia e issue. Erro HTTP final com prefixo `OpenAI completion failed: ` sem eco.
- [ ] **Verify:** `V6 complete_chat` → RED método ausente; GREEN 27.

### Task 13: Especificar completion Responses (R3–R6/R9 → A1–A3)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/complete_responses_test.go`

**Interfaces:** `p.completeCustomResponses` assinatura C.

- [ ] `TestV6CompleteResponses`: POST `/v1/responses`, 422 e depois 200; exigir `store:false`, clamp 3→16, sem temperatura e retry string com nota. Resposta `incomplete` com `output_text`, annotations, `output_file`, `video_url` objeto, mídia inválida, `image_generation_call` completed PNG e `output_audio`; conferir ordem, índice do descarte, nome seguro, `length`, modelo e total fallback 3+2. `failed`/`in_progress` de geração não criam issue.
- [ ] Com entrada textual testar resposta só mídia, alternativa válida após inválida e item de tipo errado entre válidos. Sem texto nem mídia válida → erro com log de descartes. `output_text.text` ausente/null/número, status global failed, error e segredo concatenado falham sem retry; string vazia explícita passa.
- [ ] **Verify:** `V6 complete_responses` → RED método ausente; GREEN 28.

### Task 14: Especificar exclusão entre providers (R1/R7 → A4)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/complete_dispatch_test.go`

**Interfaces:** `p.completeCustomMultimodal` assinatura C.

- [ ] `TestV6Dispatch`: bloquear primeiro Chat em GET com canal, depois em POST de retry; em cada ponto outro provider Responses com prazo curto deve expirar sem GET/POST. Usar canais de entrada/liberação e prazos de segurança, nunca sleep. Nativo via `Complete` continua durante o bloqueio.
- [ ] Confirmar aquisição seguinte com sucesso após sucesso, cancelamento durante HTTP, 5xx, erro de validação e falha no segundo POST. Exercitar vazio/`chat_completions` e `responses` inclusive sem anexos.
- [ ] **Verify:** `V6 complete_dispatch` → RED método ausente; GREEN 29, repetir em 30.

### Task 15: Fixar retry público e negativos (R1/R5/R9 → A2)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/custom_retry_test.go`

**Interfaces:** `p.Complete(Ctx,Req) (Resp,error)`.

- [ ] `TestV6PublicRetry`: ambos estilos, 400 → 200 e 429 → 401 com histórico, vídeo e duas imagens. Exigir dois POSTs, três notas no segundo, nenhuma mídia/URL, mesmo histórico e opções; erro final sanitizado. Apenas mídia gera retry não vazio.
- [ ] Repetir 400 → 200 com a matriz de IDs da revisão 2 em `Complete`, inclusive `ID` da imagem enviada; validar o JSON do evento de retry e a ausência de segredos também no evento de degradação do vídeo.
- [ ] Uma chamada para 4xx textual, tudo degradado, 5xx, JSON inválido em 200 e falha de transporte (RoundTripper local que conta e retorna erro com URL sentinela). Nenhum log de retry nos negativos; nativo 400 com anexos não repete.
- [ ] **Verify:** `V6 custom_retry` → RED uma chamada em vez de duas nos positivos; GREEN 30.

### Task 16: Fixar limites no caminho público (R7/R8 → A4/A5)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/custom_budget_test.go`

**Interfaces:** `p.Complete(Ctx,Req) (Resp,error)`, `c.CreateEmbedding`, `c.CreateChatCompletion` existentes.

- [ ] `TestV6Budget`: em ambos estilos, texto-only >4 MiB deve aceitar resposta com PNG inline >4 MiB; validar bytes/tamanho e detectar PNG. Corpo JSON de entrada >88 MiB não chega à rede; resposta >88 MiB ou >32.768 tokens dá erro, e próxima completion curta passa. Usar padding por streaming para excesso de resposta.
- [ ] Mesmo servidor com envelope válido e espaços >4 MiB falha em embeddings e Chat direto custom; nativo com texto >8 MiB mantém sucesso. Usar instâncias separadas, não editar OpenRouter.
- [ ] **Revisão 3 — `TestV6PublicSlot`:** dois providers custom distintos, somente via `p.Complete`. Bloquear por canal o primeiro POST Chat com imagem por URL, aguardar entrada no handler. Em outro servidor, Responses **sem anexos** com prazo curto deve retornar erro `errors.Is(err, context.DeadlineExceeded)` e zero GET/POST. Liberar o primeiro, aguardar sucesso, repetir a segunda requisição com contexto novo: sucesso, zero GET e um POST. Inverter os estilos. Usar contadores sincronizados, prazos de segurança e cleanup que desbloqueia mesmo em falha, sem sleep.
- [ ] **Verify:** `V6 custom_budget` → RED leitura limitada a 4 MiB em completion custom e segundo POST concorrente indevido; GREEN 30.

## Phase 2: Fronteiras independentes

> **Execution:** non-blocking — nível 2, 4 tasks, um subagente independente por task assim que disponível, sem barreira de fase.

### Task 17: Definir wire privado e mensagem intermediária (R2/R3 → A1)

**Depends on:** [1]

**Files:**
- Create: `internal/adapters/ai/openai/custom_types.go`

**Interfaces:** produz os três construtores de 1, `customContent{raw json.RawMessage}`, `MarshalJSON() ([]byte,error)`, `mappedMessage{role,text string; notes,retryNotes []string; parts []any}`, `customMessage{Role string; Content customContent}`.

- [ ] RED 1. Definir `customChatPart` com `Type,Text`, opcionais `ImageURL` (url), `InputAudio` (data,format), `File` (file_data,filename); `customResponsesPart` com `Type,Text,ImageURL,AudioURL,FileURL,Filename` e `Format` opcional (type). Tags snake_case, omitir campos inaplicáveis.
- [ ] Definir `customChatRequest` na ordem Model/Messages/MaxTokens/Temperature e `customResponsesRequest` Model/Input/MaxOutputTokens/Store com tags #16, slices de `customMessage`, `store` obrigatório. Encapsular marshal só dos valores fechados string/slices sem interfaces arbitrárias, sem silenciar falha ou emitir `null`; `role` antes de `content`.
- [ ] **Verify:** `V6 custom_types custom_types` → GREEN 1.

### Task 18: Separar transporte de completion do legado (R8/R9 → A2/A4)

**Depends on:** [2]

**Files:**
- Modify: `internal/adapters/ai/openai/client.go` — `Client`, `NewClient`, `postCustomWithScan` e transporte adjacente.

**Interfaces:** `Client.allowLocal bool`, `APIStatusError{StatusCode int}`, `(*APIStatusError).Error() string`, `c.postCompletion(Ctx,string,[]byte,any,bool) error`; manter assinaturas de `postCustom` e `postCustomWithScan`.

- [ ] RED 2. Copiar `AllowLocalEndpoints`; compartilhar construção via `egress.BuildEndpoint`, headers, HTTP, fechamento, `egress.ReadLimited` e decode entre helper legado e completion, sem decidir pelo path. Não mudar `readResponseBody` nem requests/responses legados.
- [ ] Disponibilizar `logMessageIDField(raw string) []zap.Field` para 21 e 22, conforme guarda privada da V4: `id, err := uuid.Parse(raw)`; se `err != nil || id.String() != raw` retornar nil, senão `[]zap.Field{zap.String("message_id", raw)}`. Usar `github.com/google/uuid` já no módulo.
- [ ] Toda resposta custom não 200 → ponteiro tipado com mensagem #16 sem ler/refletir corpo. Preservar mensagens sanitizadas de transporte, leitura e JSON. Legado mantém `egress.MaxResponseBytes` e `ScanJSON` strict ou `ScanLegacyJSON` só com chave.
- [ ] Só `postCompletion`: conferir `len(body)` ≤ `88<<20` antes de POST, limitar leitura a esse valor e sempre chamar `custombody.ScanCompletionJSON([]byte,string,bool) error` antes de unmarshal, strict apenas Responses, inclusive tokenless. Rate limit pertence a cada tentativa em 22.
- [ ] **Verify:** `V6 custom_http client` → GREEN 2; `V6 client client` → PASS legado.

### Task 19: Implementar slot global (R7 → A4)

**Depends on:** [3]

**Files:**
- Create: `internal/adapters/ai/openai/completion_slot.go`

**Interfaces:** `acquireCustomCompletionSlot(context.Context) (func(),error)`.

- [ ] RED 3. Canal de capacidade um no pacote, não por provider. Verificar cancelamento antes da disputa e após aquisição concorrente com cancelamento; nessa corrida devolver a vaga. Selecionar entre aquisição e `ctx.Done()`, devolver `ctx.Err()` sem release em falha.
- [ ] **Verify:** `V6 completion_slot completion_slot` → GREEN 3.

### Task 20: Resolver candidatos e converter saída comum (R6/R8 → A3)

**Depends on:** [9]

**Files:**
- Create: `internal/adapters/ai/openai/extract_media.go`

**Interfaces:** produz as funções de 9 e `logOutputIssues([]Issue)` para rejeição total. Consome `custombody.OutputMedia{Kind,URL,MIME,Format,Filename string; Data []byte}`.

- [ ] RED 9. No Chat tentar URLs, inclusive data URLs, depois dados inline até primeiro sucesso. HTTP(S) com hostname, sem userinfo/fragmento; não baixar. Usar `media.ParseBase64DataURL`/`DecodeBase64` com saldo antes de alocar, `ResolveInlineMIME` com MIME declarado/data URL, sem inventar MIME a partir de extensão ou hint. Guardar motivo de bytes indetectáveis se não houver alternativa.
- [ ] Converter mídia resolvida de qualquer estilo sem redecodificar: MIME válido normalizado (formato de áudio conhecido como fallback de metadado quando aplicável), `media.TypeForMIME` ou hint para URL, nome `SafeFilename` ou `<tipo>-<índice><ExtensionForMIME>`, `SizeBytes=int64(len(Data))`. Logs de descarte total `ai_output_attachment_skipped` só índice/motivo fechado; em sucesso retornar issues à V4.
- [ ] **Verify:** `V6 extract_media extract_media` → GREEN 9.

## Phase 3: Regras compartilhadas e decoder Chat

> **Execution:** non-blocking — nível 3, 3 tasks, um subagente independente por task assim que disponível, sem barreira de fase.

### Task 21: Aplicar política de entrada e eliminar helper órfão (R4/R1 → A1/A5)

**Depends on:** [4, 18]

**Files:**
- Create: `internal/adapters/ai/openai/input_media.go`

**Interfaces:** funções de 4, `validMediaURL(string) bool`, `inputKind(Att) string`; usa `p.client.allowLocal` de 18.

- [ ] RED 4. Normalizar tipo canônico e MIME com F0, preservar tipo explicitamente desconhecido como não suportado. Validar a URL efetivamente usada (HTTP(S), hostname, sem credenciais, espaços periféricos ou fragmento). Checar `SizeBytes` conhecido e saldo antes do GET, `media.FetchMediaWithPolicy(ctx,url,filename,egress.Policy{AllowLocal: p.client.allowLocal})`, `media.ErrorReason`, vazio e tamanho real após download.
- [ ] Notas por motivo fechado (`unsupported_type`, `unsupported_mime`, `invalid_url`, `too_large`, `empty_download`, `fetch_failed`, `provider_rejected`), tipo seguro e filename sanitizado, sem URL; juntar por LF ignorando texto vazio. `logAttachmentDegraded`: emitir `ai_attachment_degraded` somente com `type` e `reason` fechados e campos de `logMessageIDField(req.MessageID)` de 18; omitir os demais IDs.
- [ ] **Achado 7:** excluir `requestHasAttachments` do desenho antigo; não criá-lo nem condicionar dispatch a anexos. Contagem real de partes de 26 controla retry.
- [ ] **Verify:** `V6 input_media input_media` → GREEN 4; `rg -n 'requestHasAttachments' internal/adapters/ai/openai` → exit 1, nenhuma ocorrência.

### Task 22: Centralizar decisão e execução do retry (R5/R9 → A2)

**Depends on:** [8, 18]

**Files:**
- Create: `internal/adapters/ai/openai/retry.go`

**Interfaces:** `c.postWithRetry(Ctx,Req,string,[]byte,func() ([]byte,error),int,any,bool) error` consome `c.postCompletion` e `*APIStatusError`.

- [ ] RED 8. Para cada tentativa esperar `c.rateLimiter.Wait(ctx)` e chamar transporte com mesmo path, strict e contexto. Sem recursão. Só reconstruir se `errors.As` encontrar status 400–499, count positivo e contexto ativo. Erro anterior a 200 não preenche destino.
- [ ] Se reconstrução falhar, retornar erro. Emitir um `logger.Warn` de retry só com status, `attachment_count` e campos de `logMessageIDField(req.MessageID)` de 18; executar uma segunda tentativa e propagar resultado final. Sem rebaixar downloads, repetir validação de 200 ou expor corpo.
- [ ] **Verify:** `V6 retry retry` → GREEN 8.

### Task 23: Decodificar primeira choice por item (R2/R6 → A3)

**Depends on:** [10, 20]

**Files:**
- Create: `internal/adapters/ai/openai/extract_chat.go`

**Interfaces:** `extractChat(json.RawMessage,string) (*service.CompletionResponse,error)` consome `resolveChatMedia`, `outputAttachment`, `logOutputIssues`.

- [ ] RED 10. Envelope privado com model, `Usage`, finish_reason e campos raw da primeira mensagem. Texto string ou concatenação sem separador das partes text; rejeitar chave normalizada no texto concatenado. Não ativar semântica de erros in-band do OpenRouter.
- [ ] Percorrer `content` por `Raw`, depois `audio`, `images` por item. Aceitar aliases de 10, campos diretos e objetos aninhados (`url`, `image_url`, `audio_url`, `video_url`, `file_url`, `data`, `file_data`, `filename`, `format`, `mime_type`), alternativas em ordem sem percorrer annotations/citações. Genérica só com MIME e fonte de mídia, não URL arbitrária.
- [ ] Contar só candidatos de mídia, inclusive descartados. Usar saldo `media.MaxMediaBytes` diminuído só por bytes aceitos. Registrar issues locais sem invalidar irmãos; preencher `Content`, `Model`, tokens, `FinishReason`, `Attachments`, `AttachmentIssues`. Sem conteúdo utilizável logar descartes antes de `custombody.ErrInvalidResponse`.
- [ ] **Verify:** `V6 extract_chat extract_chat` → GREEN 10.

## Phase 4: Matrizes de entrada

> **Execution:** non-blocking — nível 4, 2 tasks, um subagente independente por task assim que disponível, sem barreira de fase.

### Task 24: Mapear parte Chat (R2/R4 → A1)

**Depends on:** [5, 17, 21]

**Files:**
- Create: `internal/adapters/ai/openai/input_chat.go`

**Interfaces:** `p.mapChatAttachment` assinatura M, parte concreta `customChatPart`; usa `inputKind`, `validMediaURL`, `p.fetchAttachmentMedia`.

- [ ] RED 5. Imagem válida por URL sem GET, recusar `SizeBytes > media.MaxMediaBytes`, aceitar zero. WAV/MPEG normalizados para `wav`/`mp3` com base64 padrão puro; apenas PDF para file, data URL prefixada e `media.SafeFilename` com fallback `document.pdf`.
- [ ] Recusar vídeo/tipo/MIME incompatível antes de GET, devolver motivo de download sem log duplicado. Retornar custo real só para partes inline aceitas.
- [ ] **Verify:** `V6 input_chat input_chat` → GREEN 5.

### Task 25: Mapear parte Responses (R2/R4 → A1)

**Depends on:** [6, 17, 21]

**Files:**
- Create: `internal/adapters/ai/openai/input_responses.go`

**Interfaces:** `p.mapResponsesAttachment` assinatura M, parte concreta `customResponsesPart`; usa `inputKind`, `validMediaURL`, `p.fetchAttachmentMedia`.

- [ ] RED 6. Imagem e documento via URL validada com `SizeBytes` conhecido ≤64 MiB ou zero, sem GET; documento com nome seguro e fallback por extensão F0. Vídeo/tipo inválido → motivo sem parte.
- [ ] Áudio limitado à lista de 6 normalizada. Verificar prefixo + `base64.StdEncoding.EncodedLen` incluindo padding contra `media.ResponsesAudioMaxBytes` antes de codificar (metadata conhecida dentro de 64 MiB e depois comprimento real). Emitir `audio_url` e objeto `format.type`; excesso não consome saldo.
- [ ] **Verify:** `V6 input_responses input_responses` → GREEN 6.

## Phase 5: Corpo reutilizável

> **Execution:** non-blocking — nível 5, 1 task, um subagente independente assim que disponível, sem barreira de fase.

### Task 26: Montar corpos sem refazer downloads (R2–R5 → A1/A2)

**Depends on:** [11, 24, 25]

**Files:**
- Create: `internal/adapters/ai/openai/request_body.go`

**Interfaces:** `p.mapMessages(Ctx,Req,bool) ([]mappedMessage,int,error)`, `requestBody([]mappedMessage,string,int,float64,bool,bool) ([]byte,error)` e `p.completionBodies(Ctx,Req,string,int,float64,bool) ([]byte,func() ([]byte,error),int,error)`; consome M dos dois estilos e tipos de 17.

- [ ] RED 11. Começar com slice vazio não nil, system opcional, preservar roles e conteúdo do histórico. Processar somente anexos da mensagem user atual (última) na ordem recebida; saldo inicial `media.MaxMediaBytes`, verificar contexto inclusive após GET. Falha local acrescenta nota e um log. Sucesso registra parte e respectiva retryNote, incrementa count e debita custo.
- [ ] Sem parte ou no retry, `textContent` do texto + notes e, só no retry, retryNotes, sem alterar slices originais. Com partes, prefixar `text`/`input_text` só se houver texto/notas; construir slice tipado do estilo, sem type assertion que possa causar panic em dado inválido. Preservar opções #16, clamp `custombody.ResponsesMinOutputTokens` só em Responses e `store:false` explícito.
- [ ] `completionBodies` mapeia uma vez, gera primeiro JSON e entrega closure de reconstrução só textual a partir das mesmas mensagens, sem novo GET/log. Propagar falha de marshal, não enviar body parcial.
- [ ] **Verify:** `V6 request_body request_body` → GREEN 11.

## Phase 6: Completions por estilo

> **Execution:** non-blocking — nível 6, 2 tasks, um subagente independente por task assim que disponível, sem barreira de fase.

### Task 27: Completar Chat custom (R2–R6/R8/R9 → A1–A4)

**Depends on:** [12, 22, 23, 26]

**Files:**
- Create: `internal/adapters/ai/openai/complete_chat.go`

**Interfaces:** `p.completeCustomChat` assinatura C; `p.completionBodies`, `c.postWithRetry`, `extractChat`.

- [ ] RED 12. Preparar corpos Chat, executar `/chat/completions` com strict false e destino `*json.RawMessage`. Após sucesso, extrair uma vez com chave normalizada do client, sem retry de decode/validação.
- [ ] Propagar erros com `OpenAI completion failed: %w` uma vez, preservando `errors.As`. Completar `LatencyMs` desde `startTime`, incluindo espera/download/retry.
- [ ] **Verify:** `V6 complete_chat complete_chat` → GREEN 12.

### Task 28: Completar Responses via V3 (R2–R6/R8/R9 → A1–A4)

**Depends on:** [13, 20, 22, 26]

**Files:**
- Create: `internal/adapters/ai/openai/complete_responses.go`

**Interfaces:** `p.completeCustomResponses` assinatura C; `p.completionBodies`, `c.postWithRetry`, `custombody.ValidateResponsesAndMedia`, `outputAttachment`, `logOutputIssues`.

- [ ] RED 13. Preparar Responses, POST `/responses`, strict true, destino `*custombody.ResponsesResponse`. Após 200 validado pelo scanner chamar `ValidateResponsesAndMedia` uma vez; não passar por `CreateResponse`, `ValidateResponses` ou novo decode.
- [ ] Converter `MediaDiscard.Index/Reason` em issues. Em erro logar descartes antes de retornar `OpenAI completion failed: %w` (mesmo prefixo único para HTTP). Em sucesso percorrer `OutputMedia` na ordem, pulando índices descartados na numeração de nomes. Não criar issues extras para status ignorados pela V3.
- [ ] `Text()`, modelo retornado, `InputTokens`/`OutputTokens`, total informado ou soma se zero, `incomplete` → `length`, demais válidos → `stop`, latência desde início, anexos e issues.
- [ ] **Verify:** `V6 complete_responses complete_responses` → GREEN 13.

## Phase 7: Exclusão por processo

> **Execution:** non-blocking — nível 7, 1 task, um subagente independente assim que disponível, sem barreira de fase.

### Task 29: Abranger toda a completion com o slot (R1/R7 → A4)

**Depends on:** [14, 19, 27, 28]

**Files:**
- Create: `internal/adapters/ai/openai/complete_dispatch.go`

**Interfaces:** `p.completeCustomMultimodal` assinatura C; `acquireCustomCompletionSlot`, `p.completeCustomChat`, `p.completeCustomResponses`.

- [ ] RED 14. Adquirir antes de qualquer preparação, propagar erro de contexto identificável e registrar release com defer imediatamente após sucesso. Não readquirir no retry.
- [ ] Selecionar Responses apenas para `entity.CustomAPIStyleResponses`; vazio e padrão seguem Chat. Não inspecionar presença de anexos nem alterar defaults.
- [ ] **Verify:** `V6 complete_dispatch complete_dispatch` → GREEN 14.

## Phase 8: Roteamento público

> **Execution:** non-blocking — nível 8, 1 task, um subagente independente assim que disponível, sem barreira de fase.

### Task 30: Conectar `Provider.Complete` e fechar regressões (R1–R9 → A1–A5)

**Depends on:** [7, 15, 16, 29]

**Files:**
- Modify: `internal/adapters/ai/openai/provider.go:143-248` — `Complete` e import de `custombody` tornado órfão.

**Interfaces:** mantém `p.Complete(context.Context,*service.CompletionRequest) (*service.CompletionResponse,error)`; consome `p.completeCustomMultimodal` assinatura C.

- [ ] **RED:** `V6 integration provider` → faltam partes, retry, orçamento e contenção pública em `Complete` (`TestV6PublicSlot` envia o segundo POST); bytes legados e dispatch privado passam.
- [ ] Resolver `startTime`, modelo default, `maxTokens=1024` e `temperature=0.7` quando zero antes de construir mensagens legadas. Substituir ramo antigo de Responses por retorno direto ao dispatch em **todo** `p.client.customEndpoint`, inclusive sem anexos. Não duplicar wrapping. Remover import órfão. Não introduzir `requestHasAttachments`.
- [ ] Preservar caminho nativo com `ChatMessage` string sem anexos, chamadas de análise/intenção/embedding e APIs públicas do client sem mudança de contrato.
- [ ] **Verify:** `V6 integration provider` → GREEN 7/15/16, inclusive `TestV6PublicSlot` da revisão 3 e regressão privada `TestV6Dispatch`. Controller roda o gate abaixo após commit e aprovação de 30.

## Gate e entrega pelo controller

- [ ] `go test ./internal/adapters/ai/openai/... ./internal/adapters/ai/openrouter/...` → ambos verdes, incluindo testes #16 e novos; sem JetStream. `go test -count=10 ./internal/adapters/ai/openai -run '^TestV6(Slot|Dispatch|PublicSlot)$'` → sem bloqueio/vazamento.
- [ ] `rg -n 'requestHasAttachments' internal/adapters/ai/openai` → nenhuma ocorrência (exit 1). Com Go 1.27.4, `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -checks=U1000 ./internal/adapters/ai/openai/... ./internal/adapters/ai/openrouter/...` → exigir exit 0 sem erro de carregamento/análise nem diagnóstico `unused` (revisão 4). Busca textual não substitui lint.
- [ ] `git diff --check feat/ai-multimodal-f0-fundacao...HEAD` e `git diff --name-only feat/ai-multimodal-f0-fundacao...HEAD` → sem erros e somente plano V6 e arquivos previstos. Revisão do diff por `revisor-pleno`, PR via `gh pr create --base feat/ai-multimodal-f0-fundacao`, revisão `revisor-senior` antes de merge na F0. Entregar a V7 os resultados e contratos públicos inalterados.
