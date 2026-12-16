# Spec — Contrato de status do bot (`fix/bot-status-contract`)

## Problema

A UI exibe todo bot como "Inativo" e a ação disponível como "Ativar". Clicar em
"Ativar" tem efeito no backend, mas a ação e o badge continuam idênticos depois
do refetch. O Dashboard não exibe a contagem de bots ativos.

## Causa raiz

O tipo `Bot` do frontend foi declarado contra um contrato que o backend nunca
implementou:

- `web/admin/src/types/index.ts` declara `is_active: boolean` no `Bot`. O backend
  serializa `status` (`internal/domain/entity/bot.go`: `BotStatus` =
  `active | inactive | training`); nenhum handler de bot emite `is_active`.
- Leituras afetadas: `web/admin/src/app/(dashboard)/bots/page.tsx` (badge do
  card, ícone e item de menu Ativar/Desativar),
  `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` (badge e botão de ação) e
  `web/admin/src/app/(dashboard)/dashboard/page.tsx` (envia `is_active=true` em
  `GET /bots`).
- `GET /bots` não tem nenhum filtro de status
  (`internal/api/handlers/bot.go`, `BotHandler.List`): o parâmetro `is_active`
  enviado pelo Dashboard é ignorado e a contagem `activeBots` é calculada mas
  não renderizada.
- Os endpoints `POST /bots/:id/activate` e `POST /bots/:id/deactivate` funcionam;
  apenas a reflexão na UI está quebrada.
- Flows usam `is_active` legitimamente (coluna no banco) — fora do escopo.

## Escopo

Abordagem aprovada: contrato único em `status` + filtro `?status=` no backend.

Fora do escopo: flows, canais e demais entidades; suíte Playwright (verificação
de frontend feita com agent-browser contra o stack em execução).

## Design

### 1. Contrato

- Verdade única: `Bot.status` (`active | inactive | training`).
- `GET /bots` aceita `?status=` opcional: ausente/vazio = todos (equivalente a
  não enviar o filtro); `active`, `inactive` e `training` retornam somente bots
  daquele status; valor fora do conjunto = `400` com erro de validação, no
  padrão de erros do handler.

### 2. Backend (Go)

- `BotHandler.List`: parse de `c.Query("status")`, validação contra os valores de
  `BotStatus` e repasse em `repository.ListParams.Status`.
- Repositório de bots: `AND status = $n` no `WHERE` do List apenas quando o
  filtro não for vazio.
- Testes Go: unit test do repositório (ativo, inativo, training, sem filtro e
  `status=` vazio equivalente a sem filtro) e do handler (`400` para valor
  inválido, `200` com filtro válido incluindo `training` e `status=` vazio
  equivalente a sem filtro), nos padrões existentes de teste de handlers e
  repositório.

### 3. Frontend (admin)

- `types/index.ts`: `Bot` perde `is_active` e ganha `status: BotStatus`
  (`'active' | 'inactive' | 'training'`).
- Leituras derivam `isActive = bot.status === 'active'` em cada ponto:
  `bots/page.tsx` (badge, ícone e menu Ativar/Desativar) e
  `bots/[id]/page.tsx` (badge e botão de ação).
- `dashboard/page.tsx` envia `status=active` em `GET /bots` e exibe a contagem
  de bots ativos no `StatCard` "Bots Ativos" (chave i18n existente
  `bots.activeBots`), usando `pagination.total`.
- `training` conta como não-ativo: badge "Inativo" e ação "Ativar".
- `StatusBadge` e chaves i18n inalterados (recebem booleano / chaves existentes).

### 4. Erros e testes

- `?status=` inválido no backend responde `400`; o frontend só envia `active`.
- Falha em activate/deactivate mantém o caminho de erro existente do api client.
- Go: testes unitários da seção 2, incluindo `status=training` retornando só
  bots em treinamento e `status=` equivalente a sem filtro.
- Frontend: gate de tipos via `next build`; validação de fluxo com agent-browser
  contra o stack real (critérios de aceite abaixo).

### 5. Entrega

- Branch `fix/bot-status-contract` criada do `main` mais recente; esta spec é
  commitada nela.
- Implementação via skill `writing-plans` e ciclo dev/review conforme AGENTS.md.

## Critérios de aceite

1. Bot com `status=active` exibe badge "Ativo" e ação "Desativar" na lista e no
   detalhe.
2. Clicar "Ativar" em bot inativo troca a UI para "Ativo"/"Desativar" após o
   refetch.
3. Clicar "Desativar" reverte para "Inativo"/"Ativar".
4. O card "Bots Ativos" do Dashboard exibe a contagem de bots com
   `status=active` (`GET /bots?status=active` via `pagination.total`); bots
   `inactive` e `training` não entram na contagem.
5. `GET /bots?status=abc` responde `400`; `GET /bots?status=active` e
   `GET /bots?status=training` filtram no servidor (cada um retorna só o
   respectivo status, com paginação correta); `GET /bots?status=` retorna o
   mesmo conjunto de `GET /bots` sem filtro.
6. Testes Go passam e `next build` termina sem erro de tipo.