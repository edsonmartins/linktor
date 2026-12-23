# Plano — PR 3: Envio inline de todas as mídias nos provedores custom OpenAI

Branch: `feat/ai-inline-media-upstream` (posição 3) · Issue upstream: **#162** · Origem: pick único do fork `a4a5dc4a -m 1` (29 arquivos = feature inteira, PRs #36–#41 do fork; SHA apenas como ID histórico)

## Por quê
No caminho de inferência dos provedores `custom` OpenAI-compatible, mídia por URL exigia que o
serviço de inferência alcançasse o backend Linktor; provedores que só aceitam data URL rejeitavam
(HTTP 400) e o anexo se perdia no fallback text-only. Além disso o Linktor recusava tipos/MIME
antes do envio, decidindo pelo lugar da IA de inferência.

## O que muda
1. **Helpers de mídia inline**: download do anexo (mantendo limites de tamanho + política de
   egresso) e montagem de data URL/base64.
2. **Chat Completions**: imagem, áudio e arquivo sempre inline (`image_url` data URL, `input_audio`,
   `file.file_data` + `filename`).
3. **Responses**: idem (`input_image` data URL, `input_audio` data URL, `input_file` com `file_data`).
4. **Decisão com a IA de inferência**: remoção das recusas preventivas `unsupported_type` /
   `unsupported_mime` no caminho de envio; rejeição do provedor vira erro de inferência com
   fallback/nota existente.

## Critérios de aceite da issue #162 (mapeamento explícito)
- [ ] `chat_completions` e `responses` **nunca** enviam URL do Linktor ao provedor; todo anexo
      encaminhado vai **inline**.
- [ ] **Nenhuma recusa local** por tipo de arquivo ou MIME no caminho de envio.
- [ ] **Mantidos** limites de tamanho, **sanitização de filename** e **política de egresso**.
- [ ] Testes de `input_chat`, `input_responses`, `request_body` e **retry** atualizados para o
      contrato inline (specs E0–E3 do fork).
- [ ] `go vet ./...`, `go build ./...` limpos e suíte de testes verde (ver Verificação).

## Adaptações e resoluções de conflito
Nenhuma — pick limpo (squash/merge do fork). Sem revert de #146/#160/#161.

## Verificação (específica)
- `go test ./internal/adapters/ai/openai/... -count=1` — cobre Chat Completions, Responses,
  request body, wire/golden e retry sob o contrato inline (specs E0–E3).
- `go vet ./...` e `go build ./...` limpos.
- `go test ./...` da suíte: verde **com as 3 exclusões pré-existentes de Windows**
  (`TestDescarteSaiNoLog`, `TestInferMimeType`, `TestLocalClient_Upload_InvalidDirectory` —
  confirmadas na baseline `upstream/main`).
- **Suíte integral**: roda no CI (job `backend`: `go test -race -count=1 ./...`, Linux, sem o filtro
  dos 3 testes de Windows) —
  **não** é `make test` (`Makefile:31` = `go test -v ./...`, execução local apenas). Confirmação
  pendente até a execução no PR; checklist do body mantém esse item desmarcado.
- Evidência da issue (simulação local): imagem inline → HTTP 200; imagem por URL → HTTP 400.

## Dependências (alinhadas ao body pr-03.md:14)
**Depende de PR 2 — inferência multimodal custom (issue #165; branch
`feat/ai-multimodal-custom-upstream`) e PR 1 — núcleo de anexos (issue #163; branch
`feat/multi-attachments-upstream`)** — mergeados antes (stack da cadeia). O inline media opera
sobre os anexos encaminhados pelo PR 1/PR 2.

## Pendente
- Pass de docs: commitar este plano em
  `docs/superpowers/2026-12-21-122003-inline-media-orchestrator/plano-port-ai-inline-media.md`
  (mesma pasta do orquestrador do fork, nome distinto preservando os originais) e criação do PR (F4).
- Backend puro — **sem print** (não visual).

## PR
Body: `pr-bodies/pr-03.md` (checklist corrigido para registrar resultado real de testes) ·
Spec de origem: fork em `docs/superpowers/` no branch (specs E0–E3) · Spec do fluxo:
`C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md` (cópia acessível).