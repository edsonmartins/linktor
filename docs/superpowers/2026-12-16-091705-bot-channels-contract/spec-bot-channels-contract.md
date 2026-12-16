# Spec: alinhar contrato de canais do bot no admin (`channels`)

## Problema

O backend serializa os canais de um bot como `channels` ([]string):

- `internal/domain/entity/bot.go:133` — `Channels []string \`json:"channels"\``
- Não existe `channel_ids` em nenhum ponto do backend (grep sem resultados em `internal/`).

O admin declara o tipo oposto e lê o campo errado:

- `web/admin/src/types/index.ts:655-670` — `Bot.channel_ids: string[]` + `channels?: Channel[]`
- Consumidores leem `bot.channel_ids`:
  - `web/admin/src/app/(dashboard)/bots/[id]/page.tsx:321` — `setSelectedChannels(bot.channel_ids || [])`
  - `web/admin/src/app/(dashboard)/bots/[id]/page.tsx:900` — `bot.channel_ids?.includes(channel.id)`
  - `web/admin/src/app/(dashboard)/bots/page.tsx:214` — `bot.channel_ids?.length || 0`

Consequência: a API nunca envia `channel_ids`, então a UI sempre mostra "0 canais"
na lista de bots e a detecção de canal já atribuído no detalhe do bot nunca funciona.

## Objetivo

Alinhar tipos e consumidores do admin ao contrato real do backend: `channels: string[]`.

## Escopo

- `web/admin/src/types/index.ts`: substituir `channel_ids: string[]` + `channels?: Channel[]`
  pela forma que casa com a resposta real da API (`channels` como array de ids; backend
  serializa slice nil como `null`, então `channels?: string[]` com optional chaining nos
  consumidores é o mínimo aceito — confirmar contra a resposta real antes de fechar o tipo).
- Atualizar os 3 consumidores listados acima.
- Sem mudanças no backend. Sem mudanças fora de `web/admin`.

## Critérios de aceitação

1. Nenhum `channel_ids` restante em `web/admin/src` (grep).
2. Nenhum código tratando `Bot.channels` como `Channel[]` (objeto expandido).
3. Type-check/build do `web/admin` passa (`npx tsc --noEmit` e/ou `npm run build`).
4. Lista de bots exibe a contagem real de canais; página de detalhe marca canais já
   atribuídos (verificação manual contra a stack docker local, se disponível).

## Referência

`stash@{2}` do repositório principal contém um WIP antigo (baseado em branch obsoleta
`feat/bot-custom-model`) — serve apenas como referência; reimplementar sobre `main`.