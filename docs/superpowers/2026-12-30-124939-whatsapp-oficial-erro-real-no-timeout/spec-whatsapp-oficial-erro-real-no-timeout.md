# Spec — Erro real da Meta quando o prazo acaba durante a repetição

**Origem:** relato de timeout no Testar Conexão em produção. A causa daquele caso ainda não está confirmada; esta spec corrige um defeito encontrado na investigação, que faz uma recusa da Meta aparecer como timeout.
**Branch:** `fix/whatsapp-oficial-erro-real-no-timeout` (a partir de `main`).

## Contexto

- `Client.doRequest` (`internal/adapters/whatsapp_official/client.go`) repete erros 5xx e de limite de requisições até 5 vezes, com esperas de 1, 2, 4 e 8 s.
- O Testar Conexão dá 10 s ao todo (`liveChannelCheck`, `internal/api/handlers/channel.go`). O prazo acaba durante a última espera, e `doRequest` devolve só `ctx.Err()`: a tela mostra `context deadline exceeded` e o erro da Meta se perde.
- O mesmo ocorre se o prazo acabar no meio de uma nova tentativa: o erro de transporte substitui o da Meta.

## Requisitos

- **R1** — Quando o contexto termina depois de a Meta já ter respondido com erro repetível, na espera ou no meio de uma tentativa, o erro devolvido traz a última resposta da Meta e a causa do contexto.
- **R2** — `errors.As` encontra `*APIRequestError` e `errors.Is` encontra `context.DeadlineExceeded` ou `context.Canceled`. O envio continua classificando esse erro como transitório (`classifyError`).
- **R3** — Sem resposta anterior da Meta (a primeira chamada estoura o prazo), o erro continua igual.

## Fora de escopo

- Número de tentativas, esperas e o prazo de 10 s.
- Facebook e Instagram, que não repetem chamadas.
- Problemas de rede da VPS.
