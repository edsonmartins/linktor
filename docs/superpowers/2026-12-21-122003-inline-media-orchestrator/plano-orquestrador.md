# Plano Orquestrador — Envio inline de todas as mídias (issue #35)

> Coordena a implementação da issue #35 decompondo-a em **4 specs** pequenas, executadas em ondas,
> cada uma na sua branch e com o ciclo completo de desenvolvimento: spec → plano → código → PR →
> revisão do PR → merge.

**Goal:** enviar todas as mídias inline (base64/data URL) nos provedores `custom` OpenAI, estilos
Chat Completions e Responses, sem recusa local por tipo/MIME, mantendo limites, sanitização e
egress, com a suíte de contrato atualizada.

**Issue:** https://github.com/LeonardoDiasRR/linktor/issues/35
**Branch de integração:** `feat/issue-35-inline-media`
**Base da integração:** tip da branch `docs/issue-35-inline-media-specs` (que contém estas specs e
este plano), rebased sobre a `main` mais recente antes de criar a integração.

## Artifacts

| Spec | Pasta | Arquivo | Branch | Onda | Depende de |
|------|-------|---------|--------|------|------------|
| **E0** Fundação | `docs/superpowers/2026-12-21-122004-ai-inline-media-e0-fundacao/` | `spec-e0-fundacao.md` | `feat/issue-35-e0-fundacao-inline` | 0 | — |
| **E1** Chat inline | `docs/superpowers/2026-12-21-122004-ai-inline-media-e1-chat/` | `spec-e1-chat.md` | `feat/issue-35-e1-chat-inline` | 1 | E0 |
| **E2** Responses inline | `docs/superpowers/2026-12-21-122004-ai-inline-media-e2-responses/` | `spec-e2-responses.md` | `feat/issue-35-e2-responses-inline` | 1 | E0 |
| **E3** Convergência | `docs/superpowers/2026-12-21-122004-ai-inline-media-e3-convergencia/` | `spec-e3-convergencia.md` | `feat/issue-35-e3-convergencia-inline` | 2 | E1 + E2 |
| **Integração** | este arquivo | `plano-orquestrador.md` | `feat/issue-35-inline-media` → `main` | 3 | E0–E3 |

Cada pasta de spec recebe também o seu `plano-<slug>.md` (implementation plan) na branch da spec,
antes de qualquer código.

## Ondas (paralelismo real)

```
Onda 0:  E0  (helpers inline aditivos, verde isolada)
Onda 1:  E1  ||  E2  (Chat e Responses em branches/worktrees separados, arquivos disjuntos)
Onda 2:  E3  (converge testes compartilhados, remove unsupported_* e atualiza comentários)
Onda 3:  PR final feat/issue-35-inline-media -> main
```

- **E0** não altera comportamento nem arquivos existentes; pode ir direto para revisão/merge.
- **E1 e E2** rodam em paralelo após o merge da E0. Donos de arquivos disjuntos:
  - E1: `input_chat.go`, `input_chat_test.go`, `complete_chat_test.go`.
  - E2: `input_responses.go`, `input_responses_test.go`, `complete_responses_test.go`,
    `custom_types.go`.
  - Nenhuma das duas toca `input_media.go` nem a suíte compartilhada (`request_body_test.go`,
    `custom_wire_test.go`, `custom_retry_test.go`). O gate de cada uma é o teste focado indicado
    na spec; a suíte completa do pacote pode ficar vermelha nas duas branches e na integração
    entre E1 e E3, por desenho desta decomposição.
- **E3** parte da integração já com E1+E2 mergeadas, atualiza a suíte compartilhada, remove o
  vocabulário `unsupported_*` e fecha `go test ./internal/adapters/ai/openai/... -count=1` verde.
- **Integração final**: PR da branch de integração para `main` com todas as specs, docs e suíte
  completa verdes.

## Matriz de propriedade de arquivos

| Arquivo | E0 | E1 | E2 | E3 |
|---------|----|----|----|----|
| `internal/adapters/ai/openai/inline_media.go` (novo) | cria | — | — | — |
| `internal/adapters/ai/openai/inline_media_test.go` (novo) | cria | — | — | — |
| `internal/adapters/ai/openai/input_chat.go` | — | altera | — | — |
| `internal/adapters/ai/openai/input_chat_test.go` | — | altera | — | — |
| `internal/adapters/ai/openai/complete_chat_test.go` | — | altera | — | — |
| `internal/adapters/ai/openai/input_responses.go` | — | — | altera | — |
| `internal/adapters/ai/openai/input_responses_test.go` | — | — | altera | — |
| `internal/adapters/ai/openai/complete_responses_test.go` | — | — | altera | — |
| `internal/adapters/ai/openai/custom_types.go` | — | — | altera | — |
| `internal/adapters/ai/openai/input_media.go` | — | — | — | altera |
| `internal/adapters/ai/openai/input_media_test.go` | — | — | — | altera |
| `internal/adapters/ai/openai/request_body_test.go` | — | — | — | altera |
| `internal/adapters/ai/openai/custom_wire_test.go` | — | — | — | altera |
| `internal/adapters/ai/openai/custom_retry_test.go` | — | — | — | altera |
| `request_body.go`, `complete_chat.go`, `complete_responses.go`, `complete_dispatch.go` | — | — | — | comentários |

Arquivos não listados (nativos, OpenRouter, `internal/media`, use case, wiring, UI) não são
tocados. Os arquivos não rastreados `web/admin/AGENTS.md` e `web/admin/CLAUDE.md` ficam fora do
escopo e não entram em nenhum commit.

## Fluxo de desenvolvimento por spec

Cada linha da tabela de specs percorre o ciclo abaixo, na sua branch, sem exceção.

### Etapa 1 — Preparação da branch

1. Atualizar `main`/branch de integração (`git fetch origin`).
2. Criar a branch da spec a partir de `feat/issue-35-inline-media` no ponto definido pela onda
   (E0: após criar a integração; E1/E2: após merge da E0; E3: após merge de E1 e E2).
3. Registrar o caminho da spec e o worktree/branch para todos os subagentes.
4. Antes de cada `git commit`, rodar `code-review-graph update` no repositório; se o grafo estiver
   de outra branch, rodar `code-review-graph build`.

### Etapa 2 — Plano de implementação (`writing-plans`)

1. Dispatch de `dev-pleno` para escrever `plano-<slug>.md` na mesma pasta da spec, seguindo a
   skill `writing-plans` e os requisitos/critérios da spec.
2. Dispatch de `revisor-senior` com: caminho do plano, caminho da spec de origem e branch/worktree.
   O revisor carrega `reviewing-plans` e devolve `APROVADO` ou `REJEITADO`.
3. Nenhuma task de código é despachada antes de `APROVADO`.
4. Em `REJEITADO`: dispatch de `dev-pleno` para corrigir os achados e reenviar ao mesmo
   `revisor-senior`. Segunda rejeição consecutiva: `dev-senior`. Terceira rejeição consecutiva:
   `dev-pleno` reescreve o plano dividindo em subtasks de responsabilidade única e o ciclo recomeça
   na etapa 2 (fallbacks de disponibilidade conforme `AGENTS.md`).
5. Commit do plano aprovado na branch da spec (mensagem `docs(plano): ... (#35)`).

### Etapa 3 — Código (`subagent-driven-development` + TDD)

1. Dispatch de `dev-junior` por task do plano aprovado; cada task escreve/testa apenas os arquivos
   sob propriedade da spec.
2. `revisor-pleno` revisa o código de cada task antes de considerar a task concluída. Em rejeição,
   aplicar o ciclo `dev-pleno` → `dev-senior` → reescrita de subtasks, como em `AGENTS.md`.
3. Rodar os comandos de verificação da spec:
   - E0: `go test ./internal/adapters/ai/openai -run '^TestInlineMedia(MIME|DataURL|AudioFormat|Filename)$' -count=1` e lint.
   - E1: `go test ./internal/adapters/ai/openai -run '^(TestV6ChatInput|TestV6CompleteChat)$' -count=1`
     e lint.
   - E2: `go test ./internal/adapters/ai/openai -run '^(TestV6ResponsesInput|TestV6CompleteResponses)$' -count=1`
     e lint.
   - E3: `go test ./internal/adapters/ai/openai/... -count=1`, `rg` dos critérios da spec e lint.
4. Commits somente pelo controller, por task, com apenas os arquivos da task; atualizar o code
   graph antes de cada commit.

### Etapa 4 — Pull request (`github-cli`)

1. Push da branch da spec.
2. `gh pr create --base feat/issue-35-inline-media --head <branch-da-spec>` com:
   - link da spec e do plano aprovado;
   - resumo do escopo e arquivos alterados;
   - comandos de verificação executados e resultado;
   - para E1/E2, a nota explícita de que a suíte compartilhada fecha na E3 e quais testes focados
     passaram.
3. Registrar o número/URL do PR para a etapa 5.

### Etapa 5 — Revisão do PR (`code-review` pelo `revisor-senior`)

1. Dispatch de `revisor-senior` com a URL/número do PR, a branch base e o caminho da spec.
2. `APROVADO` libera o merge. `REJEITADO` lista achados; dispatch do fixer do ciclo
   (`dev-pleno`, depois `dev-senior`, depois reescrita em subtasks) na mesma branch, push e
   reenvio ao mesmo `revisor-senior` até `APROVADO`.
3. Nenhum merge ocorre sem `APROVADO`.

### Etapa 6 — Merge na branch de integração

1. Confirmar checks/verificações verdes conforme a etapa 3 (para E1/E2: testes focados verdes e
   ausência de alteração nos arquivos compartilhados).
2. Merge do PR na branch `feat/issue-35-inline-media` via GitHub (`gh pr merge`), preservando a
   revisão aprovada.
3. Remover a branch da spec (remota e worktree local) depois do merge.
4. Atualizar o code graph na branch de integração se necessário.

## Sequência de execução

1. **Criar integração:** rebase de `docs/issue-35-inline-media-specs` sobre `origin/main`; criar
   `feat/issue-35-inline-media` a partir dela.
2. **E0:** executar Etapas 1–6; gate verde; merge na integração.
3. **E1 e E2 em paralelo:** criar dois worktrees a partir da integração pós-E0; executar Etapas
   1–6 em cada branch; revisar/mergear na ordem E1 → E2 (ou E2 → E1), sem tocar nos arquivos da
   outra spec. Se houver conflito inesperado, parar e reportar (não resolver silenciosamente fora
   da propriedade de arquivos).
4. **E3:** criar worktree a partir da integração pós-E1+E2; executar Etapas 1–6; a suíte completa
   do pacote deve ficar verde e o lint limpo antes do merge.
5. **Integração final:** com E0–E3 mergeadas na branch de integração:
   - rodar `go test ./... -count=1` e `golangci-lint run ./...` (ou o comando de CI equivalente);
   - atualizar o code graph;
   - abrir PR `feat/issue-35-inline-media` → `main` com o resumo de todas as specs;
   - dispatch de `revisor-senior` para revisão final do PR (`code-review`); `APROVADO` → merge na
     `main`; `REJEITADO` → corrigir na integração pelo ciclo e reenviar.
6. **Encerramento:** remover branches temporárias das specs após o merge final na `main`.

## Gates globais

- **E0:** testes dos helpers verdes; nenhum arquivo existente alterado.
- **E1/E2:** testes focados verdes; arquivos compartilhados intactos.
- **E3:** `go test ./internal/adapters/ai/openai/... -count=1` verde; lint do pacote limpo; sem
  `unsupported_type`/`unsupported_mime`; nenhum corpo enviado com URL do Linktor.
- **Integração final:** suíte completa e lint verdes; PR final aprovado pelo `revisor-senior`;
  merge na `main`.

## Restrições globais

- Specs não passam por subagente revisor; o gate delas é o self-review do `brainstorming` + revisão
  do dono. Planos e PRs passam por `revisor-senior`; código por `revisor-pleno`.
- Nenhuma alteração em provedores nativos/OpenRouter, `internal/media`, use case ou wiring.
- Limites preservados: 64 MiB por mídia e agregado inline; 50 MiB para data URL de áudio em
  Responses (prefixo incluso); 88 MiB de corpo JSON inalterado; filename sempre sanitizado.
- Egresso preservado: todo download usa `media.FetchMediaWithPolicy` com o `AllowLocal` do endpoint.
- Logs nunca carregam URL, credencial, bytes, MIME bruto, `conversation_id` ou `attachment_id`.
- Commits apenas pelo controller, com code graph atualizado antes de cada commit.
- Nenhum arquivo não relacionado (incluindo os não rastreados de `web/admin/`) entra em commits.

## Fora de escopo

- Provedores não-custom (OpenAI nativo, OpenRouter, Anthropic, Ollama, Opencode).
- Mudanças em `internal/media`, `custombody`, extração/validação de resposta, use case, NATS,
  wiring ou UI admin.
- Remoção de `MEDIA_PUBLIC_BASE_URL`/assinatura de URL; os anexos continuam chegando ao adapter
  por URL assinada e são baixados por ele.
- Transcodificação/compressão/conversão de mídia; files API (`/files`, `file_id`).
