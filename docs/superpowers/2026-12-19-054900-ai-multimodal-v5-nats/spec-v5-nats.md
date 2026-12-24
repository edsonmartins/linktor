# Spec V5 — Concorrência NATS `bot.response` com FIFO por conversa

Issue: https://github.com/LeonardoDiasRR/linktor/issues/17 · Fatia **V5** da decomposição
(`plano-orquestrador.md`). Branch: `feat/ai-multimodal-v5-nats`. **Onda 1** — pode começar assim
que o gate da F0 cair. Base do PR: branch da F0.

## Goal

Paralelizar o consumo de `bot.response` no JetStream (workers concorrentes, um pull unitário por
worker livre) **sem** perder a ordem das respostas da mesma conversa/tenant: a espera pelo slot é
FIFO por ordem de chegada. Análise e escalonamento seguem seriais.

## Escopo

**Dentro (tasks do monólito T83–T84):**
- **T83:** teste de rajada do consumidor NATS contra o `AckWait` (JetStream real) — 7 mensagens
  para 5 workers, prazo comum < `AckWait`, metadados/ACKs confirmados, ausência de redelivery por
  janela ≥ `AckWait`, saturação e cancelamento.
- **T84:** paralelizar apenas `ConsumerAIResponder` em `internal/infrastructure/nats/ai_consumer.go`
  (workers = `MaxAckPending`, pull unitário), com serialização FIFO por tenant+conversa; sucesso do
  handler sempre ACKado (mesmo em shutdown, pois o outbound já foi publicado); só trabalho
  interrompido em shutdown fica sem ACK para redelivery.

**Fora:** `SubscribeBotAnalysis`/`SubscribeBotEscalation` (mantêm o laço serial original); o
callback multimodal e o wiring (V7). Esta fatia toca `internal/infrastructure/nats/ai_consumer.go`.

## Dependências

- **F0** apenas pelo gate (T1). Não depende dos contratos `service.*` nem de `media` — pode
  evoluir em paralelo com as outras verticais assim que o gate estiver verde.

## Requisitos

1. **Só `bot.response` paraleliza:** análise e escalonamento mantêm o processamento serial
   original.
2. **Capacidade antes do pull:** no máximo `MaxAckPending` workers; excedente permanece no
   servidor. Um worker ocupado não faz novo pull.
3. **FIFO por conversa (achado 3):** exclusão mútua por tenant+conversa **não** garante ordem —
   cada `Fetch` tem assinatura/buffer próprios, e um worker que recebeu antes pode chegar a
   `acquire` depois, invertendo a ordem do laço serial anterior. A V5 deve **preservar a ordem na
   admissão por conversa** (fila FIFO por tenant+conversa) e testar duas entregas já pendentes
   antes da primeira aquisição.
4. **Prazo desde a entrega:** a espera pela conversa conta no prazo cancelável de 50 s desde a
   entrega (`AckWait` 60 s), para todos os provedores.
5. **ACK:** sucesso do handler é sempre ACKado (mesmo em shutdown); só entrega interrompida em
   shutdown fica sem ACK para redelivery. Erros seguem Ack/Nak/dead-letter normal.
6. **Sem lock distribuído:** a proteção vale na inscrição local, não entre réplicas nem para
   produtores externos ao consumer de resposta.

### Correção obrigatória (achado 3 da 5ª rejeição)

**FIFO de entrega:** o teste da T81 (V7) só publica a segunda mensagem depois de a primeira entrar
em `Update`, o que não exercita a inversão. A V5 deve testar **duas entregas já pendentes no
broker antes da primeira aquisição do slot**, provando que a ordem de chegada é preservada na
admissão por conversa.

## Contratos-chave

```go
// internal/infrastructure/nats/ai_consumer.go
type botResponseSlot struct{ /* mu, held, queue []chan struct{}, refs */ } // FIFO por conversa
type botResponseSlots struct{ /* mu, byConversation map[[2]string]*botResponseSlot */ }
func (s *botResponseSlots) acquire(ctx context.Context, key [2]string) (func(), error)
// SubscribeBotResponse: workers = max(1, MaxAckPending), Fetch(1), slot por [tenant,conversation]
```

Consome: `ConsumerConfig.MaxAckPending`, `deliveryExhausted`, `deadLetter` (existentes).

## Critérios de aceite

- Rajada (T83) com JetStream descartável: 5 handlers simultâneos, ACKs confirmados via `AckFloor`,
  sem redelivery na janela ≥ `AckWait`; saturação e cancelamento cobertos.
- Duas mensagens da mesma conversa, ambas pendentes antes da primeira aquisição, são processadas na
  ordem de chegada (achado 3).
- Conversas/tenants diferentes não bloqueiam entre si; análise e escalonamento permanecem seriais.
- `go test ./internal/infrastructure/nats/...` verde (com e sem `AI_MULTIMODAL_TEST_NATS_URL`).

## Testes

T83 (rajada contra JetStream real descartável) + teste de ordem FIFO com duas entregas pendentes.
Requer `nats-server` descartável; não depende de adapter/use case.