# Plano Orquestrador — Inferência de IA multimodal (issue #17)

> Coordena a implementação da issue #17 decompondo-a em **8 specs**. Cada spec é implementada na
> sua própria branch, com o seu próprio plano, seguindo o ciclo completo de desenvolvimento.
> **A spec/plan monolíticos** (`docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/`)
> ficam **superados** por esta decomposição.

**Goal:** entregar inferência de IA multimodal (anexos de entrada e saída para bots `custom`, nos
estilos Chat Completions e Responses) orquestrando 8 specs focais.

**Issue:** https://github.com/LeonardoDiasRR/linktor/issues/17
**Dependência externa:** issue #16 (`feat/bot-custom-api-style`) — já mergeada em `origin/main`
(merge `52d4a65`, PR #18). O gate da F0 ainda verifica o merge e revalida os contratos no `HEAD`.

## Por que decompor

O monólito tinha 84 tasks / 23 fases num fluxo serial único. Decompor em **uma fundação +
verticais paralelas** permite implementação paralela respeitando as dependências reais (estrutura
mapeada e confirmada na revisão do plano).

## As 8 specs

| Spec | Pasta | Escopo (tasks do monólito) | Branch | Depende de | Onda |
|------|-------|---------------------------|--------|-----------|------|
| **F0** Fundação | `2026-12-19-054855-ai-multimodal-f0-fundacao/` | T1–T13: gate #16, contratos `service.*`, pacote `internal/media` | `feat/ai-multimodal-f0-fundacao` | — | 0 |
| **V1** Caminho legado | `2026-12-19-054856-ai-multimodal-v1-legado/` | T36–T37: `BotServiceImpl.processAIMessage` | `feat/ai-multimodal-v1-legado` | F0 | 1 |
| **V2** Senders/outbound | `2026-12-19-054857-ai-multimodal-v2-senders/` | T14, T38–T44: fetch compartilhado + sanitização | `feat/ai-multimodal-v2-senders` | F0 | 1 |
| **V3** custombody | `2026-12-19-054858-ai-multimodal-v3-custombody/` | T45–T52: validação/extração Responses + scan | `feat/ai-multimodal-v3-custombody` | F0 | 1 |
| **V4** Use case | `2026-12-19-054859-ai-multimodal-v4-use-case/` | T15–T35: entrada, saída, slots, auditoria, HTTP | `feat/ai-multimodal-v4-use-case` | F0 | 1 |
| **V5** Concorrência NATS | `2026-12-19-054900-ai-multimodal-v5-nats/` | T83–T84: `bot.response` concorrente + FIFO | `feat/ai-multimodal-v5-nats` | F0 (gate) | 1 |
| **V6** Adapter OpenAI | `2026-12-19-054901-ai-multimodal-v6-adapter/` | T53–T77: adapter multimodal custom | `feat/ai-multimodal-v6-adapter` | F0 + V3 | 2 |
| **V7** Wiring/integração | `2026-12-19-054902-ai-multimodal-v7-wiring/` | T78–T82: `cmd/server`, integração, gate final | `feat/ai-multimodal-v7-wiring` | V1–V6 | 3 |

Cada pasta contém a `spec-*.md` (requisitos + contratos-chave) e, quando a spec for implementada,
o seu `plano-*.md` (task-a-task, escrito no ramo da spec).

## Ondas (paralelismo real)

```
Onda 0:  F0  (gate → media ∥ contratos, paralelizáveis internamente)
Onda 1:  V1 ∥ V2 ∥ V3 ∥ V4 ∥ V5        ← 5 specs em paralelo
Onda 2:  V6  (adapter OpenAI, só após V3/custombody)
Onda 3:  V7  (wiring/integração — converge V1–V6)
```

O paralelismo máximo é a onda 1. `V6` espera `V3` (o adapter delega a
`custombody.ValidateResponsesAndMedia`); `V7` é o ponto de convergência. São dependências reais.

## Ciclo de desenvolvimento por spec

Cada spec executa o ciclo completo, na sua branch:

1. **spec** — o arquivo `spec-*.md` nesta pasta (já escrito; self-review do `brainstorming` +
   gate do dono da spec; spec não passa por subagente).
2. **plano** — plano de implementação (`writing-plans`) na branch da spec; revisado pelo
   `revisor-senior` **antes** de codificar (`APROVADO` obrigatório).
3. **código** — implementação (`subagent-driven-development`), um subagente por task; review de
   código durante a execução (`revisor-pleno`).
4. **PR** — abertura do pull request da branch (`gh pr create`). Verticais: **base = branch da F0**.
5. **revisão do PR** — `revisor-senior` (`code-review`); na aprovação, a vertical é **mergeada na
   branch da F0**.

## Estratégia de branch e merge

1. Criar a branch da **F0** a partir do `origin/main` mais recente. Implementar F0 (seu ciclo).
   A branch da F0 é a **branch de integração**.
2. Criar as branches **V1–V7** a partir da branch da F0 (após F0 commitada), para já nascerem
   sobre a fundação.
3. Implementar as verticais em paralelo, respeitando as ondas (V6 só após V3; V7 por último).
4. PR de cada vertical: **base = branch da F0**. Após aprovação do `revisor-senior`, **merge na
   branch da F0** (não na `main`).
5. Após todas as verticais mergeadas na F0, a branch da F0 (completa) → PR para `main` →
   `revisor-senior` → merge. A `main` só recebe a F0 no passo final.

## Distribuição das 7 correções pendentes (5ª rejeição do revisor)

| Achado | Spec |
|--------|------|
| 5 — WebM áudio vs vídeo (`mimetype` detecta `video/webm`) | **F0** (`media/mime`) |
| 6 — `failed`/`in_progress` viram nota indevida | **V3** (custombody) |
| 7 — `requestHasAttachments` sem consumidor | **V6** (adapter) |
| 4 — arquivo parcial em timeout | **V4** (use case/output_upload) |
| 2 — prazo HTTP (WriteTimeout 15s vs 45s de geração) | **V4** + **V7** |
| 1 — rota `/ai/generate` inexistente | **V7** (wiring) + **V4** (teste HTTP) |
| 3 — FIFO em `bot.response` | **V5** (NATS) |

Cada spec incumbida deve tratar o seu achado **no plano** dessa spec (não adiar para depois).

## Restrições globais (valem para todas as specs)

- Somente bots `Provider == "custom"` encaminham anexos; demais provedores logam
  `ai_attachment_not_forwarded_non_custom` e seguem texto-only.
- Payload texto-only (sem anexos) permanece **byte a byte idêntico** nos dois estilos custom e nos
  provedores nativos (OpenAI nativo/OpenRouter).
- Tetos: 64 MiB binários por mídia e agregado por direção; 50 MiB para `audio_url` no Responses;
  88 MiB de corpo JSON agregado só nas completions de conversa custom. Go 1.26 (`go.mod`).
- Segurança: `filename` do provedor sanitizado (`media.SafeFilename`); URL externa devolvida pela
  IA buscada com a política de egresso (`egress.Policy`, mesmo `AllowLocal` da #16); logs nunca
  incluem credenciais, bytes binários nem URLs.
- **Um arquivo por task**; commits somente pelo controller, apenas com o arquivo da task.
- Só `bot.response` usa workers concorrentes; análise e escalonamento seguem seriais.

## Fora de escopo

- Multimodal em provedores não-custom (OpenAI nativo, Anthropic, Ollama, OpenRouter, OpenCode).
- Consolidação de grupos de mídia inbound (sub-spec 2 da issue #9).
- Transcodificação, compressão, conversão ou redimensionamento de mídia.
- Files API (`/files`, `file_id`) e `input_video_reference`/execução client para vídeo.
- Anexos de mensagens do histórico (só a mensagem atual).