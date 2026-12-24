# Plano Orquestrador — Inferência multimodal para todos os provedores (issue #46)

> Coordena a implementação da issue #46 decompondo-a em **7 specs**, executadas em ondas, cada uma
> na sua branch e com o ciclo completo de desenvolvimento: spec → plano → código → PR → revisão do
> PR → merge.
> Design aprovado pelo `revisor-senior` com ressalvas (proposta v2); as ressalvas m4/m5/m6/S3 foram
> incorporadas nas specs (ver seção "Ressalvas incorporadas").

**Goal:** bots com qualquer provider (OpenAI nativo, Anthropic, OpenRouter, Ollama, OpenCode Go/Zen)
enviam anexos de entrada (imagem/áudio/arquivo) inline na inferência, com a mesma política do
caminho custom: fetch por URL assinada, inline base64/data URL, degradação local com nota, retry
texto-only único em rejeição, tetos 64 MiB/mídia e agregado, admissão de memória, erros tipados sem
conteúdo upstream. Somente entrada.

**Issue:** https://github.com/LeonardoDiasRR/linktor/issues/46
**Branch de integração:** `feat/issue-46-multimodal-all-providers`
**Base da integração:** tip da branch `docs/issue-46-multimodal-all-providers-specs` (contém estas
specs e este plano), rebased sobre a `main` mais recente antes de criar a integração.

## Artifacts

| Spec | Pasta | Arquivo | Branch | Onda | Depende de |
|------|-------|---------|--------|------|------------|
| **F0** Fundação mídia | `2026-12-21-184923-ai-multimodal-all-f0-fundacao/` | `spec-f0-fundacao.md` | `feat/issue-46-f0-fundacao` | 0 | — |
| **P1** OpenAI nativo | `2026-12-21-184923-ai-multimodal-all-p1-openai/` | `spec-p1-openai.md` | `feat/issue-46-p1-openai` | 1 | F0 |
| **P2** OpenRouter | `2026-12-21-184923-ai-multimodal-all-p2-openrouter/` | `spec-p2-openrouter.md` | `feat/issue-46-p2-openrouter` | 1 | F0 |
| **P3** Anthropic | `2026-12-21-184923-ai-multimodal-all-p3-anthropic/` | `spec-p3-anthropic.md` | `feat/issue-46-p3-anthropic` | 1 | F0 |
| **P4** Ollama | `2026-12-21-184923-ai-multimodal-all-p4-ollama/` | `spec-p4-ollama.md` | `feat/issue-46-p4-ollama` | 1 | F0 |
| **P5** OpenCode | `2026-12-21-184923-ai-multimodal-all-p5-opencode/` | `spec-p5-opencode.md` | `feat/issue-46-p5-opencode` | 1 | F0 |
| **G** Gate | `2026-12-21-184923-ai-multimodal-all-g-gate/` | `spec-g-gate.md` | `feat/issue-46-g-gate` | 2 | F0 + P1–P5 |
| **Integração** | este arquivo | `plano-orquestrador.md` | `feat/issue-46-multimodal-all-providers` → `main` | 3 | F0–G |

Cada pasta de spec recebe também o seu `plano-<slug>.md` (implementation plan) na branch da spec,
antes de qualquer código.

## Por que decompor assim

O caminho custom (#17/#35) já validou fetch/inline/tetos/retry num único pacote; os nativos
descartam anexos em cinco adapters com três formatos de wire distintos (Chat Completions,
content blocks Anthropic, `messages[i].images` Ollama). A fundação extrai o que já existe como
fonte única (`mediamap`) e as verticais implementam apenas o wire de cada provider. G fica por
último para a branch de integração nunca ficar no estado "gate libera, adapter descarta" e para o
e2e provar o fluxo completo.

## Ondas (paralelismo real)

```
Onda 0:  F0  (extração + split + tipagem de erro + admissão + golden files; gate byte-a-byte)
Onda 1:  P1 ∥ P2 ∥ P3 ∥ P4 ∥ P5   (pacotes disjuntos pós-F0 → worktrees separados)
Onda 2:  G    (converge: gate + wiring de egress + e2e + escalonamento sem vazamento)
Onda 3:  PR final feat/issue-46-multimodal-all-providers → main
```

- **F0** não altera comportamento visível: wire custom byte-idêntico (golden files + suíte
  existente). É pré-requisito de todas as verticais (contrato de entrada, erros tipados, admissão).
- **P1–P5** rodam em paralelo: donos de arquivos disjuntos (matriz abaixo). A dependência P2→P1
  foi eliminada pelo split entrada/resposta concluído no F0 (OpenRouter consome o contrato, não o
  código da P1).
- **G** parte da integração já com P1–P5 mergeadas: substitui os testes de `not_forwarded`,
  faz o wiring dos seis builders de egress e fecha o e2e não-custom.

## Matriz de propriedade de arquivos

| Arquivo | F0 | P1 | P2 | P3 | P4 | P5 | G |
|---------|----|----|----|----|----|----|---|
| `internal/adapters/ai/mediamap/**` (novo) | cria | consome | consome | consome | consome | consome | — |
| `openai/{input_media,inline_media,custom_types,client,request_body,input_chat,input_responses}.go` | altera | — | — | — | — | — | — |
| `openai/client_test.go` | altera (m4) | — | — | — | — | — | — |
| `openai/{provider_test,custom_provider_test}.go` (fixtures de resposta, m2) + `openai/chat_contract_test.go` (novo) | altera/cria | — | — | — | — | — | — |
| `internal/api/handlers/bot.go` (decodifica resposta em `ChatResponseMessage`, m2; testes de probe/validação `bot_custom_style_probe_test.go`/`ai_validate_style_test.go` no gate) | altera | — | — | — | — | — | — |
| golden files (novos, `openai/`) | cria | — | — | — | — | — | — |
| `openai/provider.go` (caminho nativo) + `input_native*.go` (novos) | — | altera/cria | — | — | — | — | — |
| `openai/custom_wire_test.go:384` (m3) | — | altera | — | — | — | — | — |
| `openrouter/**` | — | — | altera | — | — | — | — |
| `upstreamerr/**` (campo de código estruturado) | — | — | altera | — | — | — | — |
| `anthropic/**` | — | — | — | altera | — | — | — |
| `ollama/**` | — | — | — | — | altera | — | — |
| `opencode/**` | — | — | — | — | — | altera | — |
| `usecase/multimodal_input.go` + testes | — | — | — | — | — | — | altera |
| `service/bot.go` + `bot_multimodal_test.go` | — | — | — | — | — | — | altera |
| `usecase/generate_ai_response_input_logs_test.go` | — | — | — | — | — | — | altera |
| `cmd/server/main.go` (seis builders) + e2e `cmd/server/` | — | — | — | — | — | — | altera |

Arquivos não listados (custom `retry.go`/`completion_slot.go`, envelope `customContent`,
Responses do custom, `internal/media`, UI admin) não são tocados. Os arquivos não rastreados
`web/admin/AGENTS.md`, `web/admin/CLAUDE.md` e `.tmp-genhash/` ficam fora do escopo e não entram em
nenhum commit.

## Fluxo de desenvolvimento por spec

Cada linha da tabela de specs percorre o ciclo abaixo, na sua branch, sem exceção.

### Etapa 1 — Preparação da branch

1. Atualizar `main`/branch de integração (`git fetch origin`).
2. Criar a branch da spec a partir de `feat/issue-46-multimodal-all-providers` no ponto definido
   pela onda (F0: ao criar a integração; P1–P5: após merge da F0; G: após merge de P1–P5).
3. Registrar o caminho da spec e o worktree/branch para todos os subagentes.
4. Antes de cada `git commit`, rodar `code-review-graph update` no repositório; se o grafo estiver
   de outra branch, rodar `code-review-graph build`.

### Etapa 2 — Plano de implementação (`writing-plans`)

1. Dispatch de `dev-pleno` para escrever `plano-<slug>.md` na mesma pasta da spec, seguindo a skill
   `writing-plans` e os requisitos/critérios da spec.
2. Dispatch de `revisor-senior` com: caminho do plano, caminho da spec de origem e branch/worktree.
   O revisor carrega `reviewing-plans` e devolve `APROVADO` ou `REJEITADO`.
3. Nenhuma task de código é despachada antes de `APROVADO`.
4. Em `REJEITADO`: dispatch de `dev-pleno` para corrigir os achados e reenviar ao mesmo
   `revisor-senior`. Segunda rejeição consecutiva: `dev-senior`. Terceira rejeição consecutiva:
   `dev-pleno` reescreve o plano dividindo em subtasks de responsabilidade única e o ciclo recomeça
   na etapa 2 (fallbacks de disponibilidade conforme `AGENTS.md`).
5. Commit do plano aprovado na branch da spec (mensagem `docs(plano): ... (#46)`).

### Etapa 3 — Código (`subagent-driven-development` + TDD)

1. Dispatch de `dev-junior` por task do plano aprovado; cada task escreve/testa apenas os arquivos
   sob propriedade da spec.
2. `revisor-pleno` revisa o código de cada task antes de considerá-la concluída. Em rejeição,
   aplicar o ciclo `dev-pleno` → `dev-senior` → reescrita de subtasks, como em `AGENTS.md`.
3. Rodar os comandos de verificação da spec (seção "Critérios de aceite" de cada spec) + lint.
4. Commits somente pelo controller, por task, com apenas os arquivos da task; atualizar o code
   graph antes de cada commit.

### Etapa 4 — Pull request (`github-cli`)

1. Push da branch da spec.
2. `gh pr create --base feat/issue-46-multimodal-all-providers --head <branch-da-spec>` com:
   link da spec e do plano aprovado; resumo do escopo e arquivos alterados; comandos de verificação
   executados e resultado.
3. Registrar o número/URL do PR para a etapa 5.

### Etapa 5 — Revisão do PR (`code-review` pelo `revisor-senior`)

1. Dispatch de `revisor-senior` com a URL/número do PR, a branch base e o caminho da spec.
2. `APROVADO` libera o merge. `REJEITADO` lista achados; dispatch do fixer do ciclo
   (`dev-pleno`, depois `dev-senior`, depois reescrita em subtasks) na mesma branch, push e
   reenvio ao mesmo `revisor-senior` até `APROVADO`.
3. Nenhum merge ocorre sem `APROVADO`.

### Etapa 6 — Merge na branch de integração

1. Confirmar verificações verdes conforme a etapa 3.
2. Merge do PR na branch `feat/issue-46-multimodal-all-providers` via GitHub (`gh pr merge`).
3. Remover a branch da spec (remota e worktree local) depois do merge.
4. Atualizar o code graph na branch de integração se necessário.

## Sequência de execução

1. **Criar integração:** rebase de `docs/issue-46-multimodal-all-providers-specs` sobre
   `origin/main`; criar `feat/issue-46-multimodal-all-providers` a partir dela.
2. **F0:** executar Etapas 1–6; gate byte-a-byte verde (golden files + suíte); merge na integração.
3. **P1–P5 em paralelo:** cinco worktrees a partir da integração pós-F0; executar Etapas 1–6 em
   cada branch; revisar/mergear na ordem P1 → P2 → P3 → P4 → P5 (ou qualquer ordem, arquivos
   disjuntos). Conflito inesperado: parar e reportar (não resolver silenciosamente fora da
   propriedade de arquivos).
4. **G:** criar worktree a partir da integração pós-P1–P5; executar Etapas 1–6; suítes de
   use case e `cmd/server` verdes antes do merge.
5. **Integração final:** com F0–G mergeadas:
   - rodar `go test ./... -count=1` e `golangci-lint run ./...` (ou o comando de CI equivalente);
   - atualizar o code graph;
   - abrir PR `feat/issue-46-multimodal-all-providers` → `main` com o resumo de todas as specs;
   - dispatch de `revisor-senior` para revisão final do PR (`code-review`); `APROVADO` → merge na
     `main`; `REJEITADO` → corrigir na integração pelo ciclo e reenviar.
6. **Encerramento:** remover branches temporárias das specs após o merge final na `main`; fechar a
   issue #46 referenciando o PR final.

## Gates globais

- **F0:** golden files Chat+Responses batem pós-extração; suíte existente do pacote openai verde
  byte-a-byte; teste de pico de memória (`peak_memory_test.go`, teto 640 MiB na completion de pior
  caso 64 MiB) verde antes do merge de P1–P5; testes de probe/validação verdes após a adaptação de
  `internal/api/handlers/bot.go` (único arquivo fora de openai/mediamap tocado pela F0 — consequência
  direta do split m2); nenhum comportamento novo fora do openai/mediamap + essa adaptação.
- **P1–P5:** testes focados da spec verdes; regressão texto-only na representação original do
  provider; retry só com anexos enviados; admissão sem deadlock entre conversas; erros sem texto
  upstream; lint limpo.
- **G:** `go test ./internal/application/... ./cmd/server/... -count=1` verde; nenhum
  `ai_attachment_not_forwarded_non_custom` restante; e2e não-custom verde.
- **Integração final:** suíte completa e lint verdes; PR final aprovado pelo `revisor-senior`;
  merge na `main`.

## Restrições globais

- Specs não passam por subagente revisor; o gate delas é o self-review do `brainstorming` + revisão
  do dono (a proposta foi revisada pelo `revisor-senior` a pedido do dono — veredito APROVADO COM
  RESSALVAS). Planos e PRs passam por `revisor-senior`; código por `revisor-pleno`.
- Admissão de mídia: primitiva da F0, processo-wide entre nativos, ctx-cancellable, adquirida antes
  do primeiro GET e mantida até o fim do retry; limite fixado no plano da F0 (`AdmissionLimit = 2`,
  teto conservador de 640 MiB/completion validado por `peak_memory_test` antes de P1–P5; m5);
  texto-only nunca adquire.
- Egress: fetch de mídia nativo consome política com default restritivo; P1–P5 implementam campo +
  consumo; **G é dona dos seis builders** em `cmd/server/main.go` (forward de `AllowLocalEndpoints`
  do snapshot `ai_credentials.go:53`).
- Vazamento: erros tipados sem texto upstream; POST sem redirect externo; escalonamento sem
  URL/credencial/mídia (inclusive retry falho) — critérios de aceite com testes negativos, não
  verificação futura.
- Limites preservados: 64 MiB por mídia e agregado por direção (bytes brutos); filename sempre
  sanitizado; logs nunca carregam URL, credencial, bytes ou ids não canônicos.
- Texto-only preserva a representação original de cada provider (OpenAI/OpenRouter/OpenCode/Ollama:
  content string; Anthropic: array de `ContentBlock` + system prompt intacto).
- Commits apenas pelo controller, com code graph atualizado antes de cada commit; um arquivo por
  task; nenhum arquivo não relacionado (incluindo `web/admin/` não rastreados) entra em commits.

## Ressalvas incorporadas (revisão v2 do `revisor-senior`)

| Ressalva | Onde |
|----------|------|
| m4 — testes de erro legados que exigiam conteúdo upstream | F0 req. 7 (`openai/client_test.go:204,644–655`); P3 req. 4 (`anthropic/client_test.go:170`); P4 req. 4 |
| m5 — admissão dimensionada pelo pico real de memória | F0 req. 8 (valor fixado no plano da F0 com buffers coexistentes + concorrência + margem) |
| m6 — `unsupported_media` só em P3/P4 | P3 req. 2 e P4 req. 2 (exigem o motivo); P1/P2/P5 testam os motivos de fetch aplicáveis |
| S3 — descrição dos marshalers | F0 req. 5 (apenas `text` no ChatPart; marshaler `input_text` de Responses intacto em openai) |

## Fora de escopo

- Saída multimodal de nativos (response attachments); multimodal em embeddings.
- Anexos do histórico (somente a mensagem atual); transcodificação/compressão/conversão de mídia.
- Files API (`/files`, `file_id`); estilo Responses do custom (inalterado); Responses API em nativos.
- Allowlist de capabilities por bot (política uniforme + degradação local por provider).
- Nota visível na resposta composta ao usuário (nota segue para o prompt, como no custom).
- Contagem local de limites externos do provider (ex.: páginas de PDF Anthropic) — rejeição → retry.