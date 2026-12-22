# Spec 03 — Bloqueio de tenant inativo (login, webhooks e envios)

**Issue-mãe:** #13 — feat(admin): perfil de super administrador e gestão de tenants.
**Onda:** 2 (paralela a 02 e 04; não depende de migrations nem de rotas de gestão).
**Branch sugerido:** `feat/issue-13-tenant-inactive-enforcement`.

## Contexto

- `entity.Tenant.IsActive()` retorna `t.Status == entity.TenantStatusActive`. Status usados: `active`; inativo = `suspended` (decisão aprovada; `cancelled` também não é `active`).
- `AuthService` (`internal/application/service/auth.go`) só recebe `userRepo`; `Login` e `RefreshToken` não consultam o tenant.
- Webhooks (`cmd/server/main.go`, grupo `/webhooks`) resolvem o canal via `channelRepo.FindByID` em cada handler (`internal/api/handlers/webhook.go`, além de handlers de payments/calling/ctwa referenciados no grupo). O handler compartilhado Teams (`POST /webhooks/teams`) resolve o canal pelo token/AAD.
- Envios: `MessageService.Send` e `SendDirect` persistem a mensagem e publicam no NATS; o `outbound.Worker` (`internal/outbound/worker.go`) consome e chama o sender do canal (também cobre campanhas/bots/integrações).
- Nenhum desses caminhos verifica o status do tenant hoje.

## Objetivo

Tenant com status diferente de `active` não autentica novos usuários, não processa webhooks e não envia mensagens — sem apagar nenhum dado — e volta ao normal ao reativar.

## Requisitos

### R1 — Login e refresh

- `AuthService` passa a depender de `repository.TenantRepository` (ajustar `NewAuthService` em `main.go` e testes).
- `Login`: após validar e-mail/senha do usuário ativo (mesma ordem atual, sem enumeração), se `user.TenantID != ""` carregar o tenant e, se `!tenant.IsActive()`, retornar **403 `FORBIDDEN` `"Tenant is inactive"`** sem emitir tokens. Falha ao carregar tenant → mesmo 403 (não vaza detalhes) ou 500? Definir: tenant inexistente/inativo → 403.
- `RefreshToken`: mesma checagem pelo `user.TenantID`; tenant inativo → `401 TOKEN_INVALID` (contrato atual do refresh) e cookies limpos pelo handler.
- Usuário sem tenant (`super_admin`, `TenantID == ""`) ignora a checagem (não quebra login de plataforma da spec 01).
- Token de acesso já emitido continua válido até expirar para leitura; o bloqueio de envios (R3) cobre novas mensagens. Revogação de token fica fora do escopo.

### R2 — Webhooks

- Middleware novo em `internal/api/middleware` (ex.: `RequireActiveTenant(channelRepo, tenantRepo)`), aplicado ao grupo `/webhooks` antes dos handlers:
  - obtém `channelId` (`c.Param("channelId")`); se vazio (rota `/webhooks/teams` compartilhada) apenas segue;
  - carrega o canal; se não encontrado, deixa o handler responder como hoje (404/erro atual);
  - carrega o tenant `channel.TenantID`; se não encontrado ou `!IsActive()`, aborta com **403** JSON `{"error":"tenant inactive"}` sem chamar o handler (nenhuma persistência, nenhum publish, sem ack de negócio).
- `TeamsWebhookShared` (sem `channelId` na rota): após resolver o canal pelo token/AAD, aplicar a mesma checagem (helper compartilhado com o middleware); tenant inativo → **403** e nenhum processamento.
- Cobrir todos os webhooks do grupo: whatsapp, direto, telegram, teams, slack, twilio/sms, facebook/messenger, instagram, rcs, voice, email (incl. variantes sendgrid/mailgun/ses/postmark), generic, status, payments, calls, ctwa.
- Erro inesperado de banco na consulta do canal/tenant → 500 (não processa). Webhook de canal inexistente mantém comportamento atual.
- O middleware roda antes do handler e não lê nem valida o corpo; assinatura/segredo do provedor continua sendo validado pelo handler quando o tenant está ativo. Resultado exigido: tenant inativo nunca chega ao handler, em nenhuma rota do grupo. Testes de handler que chamam o método diretamente não exercitam o middleware; a cobertura das rotas deve montar o router com o middleware (e o caso `/teams` compartilhado testa o handler com o canal resolvido).

### R3 — Envios

Duas camadas (defesa em profundidade):

1. **Entrada (API/serviço)**: `MessageService.Send` e `MessageService.SendDirect` (e o envio de grupo que reutiliza o mesmo fluxo, se aplicável) carregam o tenant antes de persistir/publicar; se `!IsActive()` → **403 `FORBIDDEN` `"Tenant is inactive"`** sem criar mensagem nem publicar no NATS. Injetar `TenantRepository`/checker no `MessageService` (ajustar construtor, `main.go` e mocks). `MessageService` deve continuar funcionando em testes existentes via parametrização/mocks atualizados.
2. **Worker de saída**: `outbound.Worker` recebe um `TenantActiveChecker` opcional (interface pequena: `IsTenantActive(ctx, tenantID) (bool, error)`, implementada por `TenantRepository`/wrapper; `SetTenantChecker` análogo a `SetChannelLogger`; nil mantém comportamento atual em testes legados). No `handle`, antes de chamar o sender:
   - tenant inativo → não chama sender; registra `logBlocked` com reason `"tenant_inactive"`; finaliza a mensagem como falha permanente (`publishStatus` `"failed"` com motivo) e **ack** (retorna nil, sem retry);
   - tenant inexistente → mesmo bloqueio permanente;
   - erro de consulta → retorna erro (NAK/retry conforme política atual).
   Isso cobre mensagens já enfileiradas (inclusive campanhas/bots) quando o tenant é suspenso.
- Endpoints de teste de conexão de canal e sincronização de templates não são "envios de mensagem" e ficam fora do escopo.
- Webhook de entrada já bloqueado em R2; envios de bot/webchat/API key passam pelas mesmas camadas.

### R4 — Reativação e dados

- Reativar (`status = active`) restaura login, refresh, webhooks e envios sem migração/restauração de dados.
- Nenhum dado é apagado ou alterado por esta spec.

## Erros

- Login em tenant inativo: 403 `FORBIDDEN` `"Tenant is inactive"` (após credenciais válidas; credenciais inválidas continuam 401 `INVALID_CREDENTIALS`).
- Refresh em tenant inativo: 401 `TOKEN_INVALID`.
- Webhook de tenant inativo: 403 `{"error":"tenant inactive"}`; sem processamento.
- Envio por API em tenant inativo: 403 `FORBIDDEN` `"Tenant is inactive"`; sem persistir mensagem.
- Worker com tenant inativo: mensagem marcada `failed`, ack, sender não chamado.
- `super_admin` não é afetado pelo bloqueio de login/refresh.

## Testes

- AuthService: login bloqueado (403) com tenant `suspended`/`cancelled`; login OK com `active`; refresh bloqueado (401); `super_admin` (tenant vazio) ignora checagem; senha inválida continua 401 mesmo com tenant suspenso (não vaza estado).
- Middleware de webhook: canal de tenant suspenso → 403 e handler não executado; canal de tenant ativo → segue; canal inexistente → comportamento atual; rota `/webhooks/teams` compartilhada coberta no handler (canal suspenso → 403).
- Cobertura representativa de webhooks de tipos diferentes (WhatsApp, um de email, um de payments/calling) via router de teste com middleware.
- MessageService: `Send`/`SendDirect` com tenant suspenso → 403 e nenhuma publicação/persistência; ativo → comportamento atual; `api` key (tenant) também bloqueado.
- Worker: tenant inativo → sender não chamado, status `failed` com `blocked_by=tenant_inactive`, retorno nil (ack); checker nil → comportamento atual; erro do checker → retorno de erro (retry); mensagem de tenant ativo → entregue.
- Reativação: mesmo cenário passa após status `active`.

## Critérios de aceite

- Tenant inativo bloqueia login, refresh, todos os webhooks e envios (API e fila de saída), mantendo dados intactos.
- Reativar restaura o funcionamento.
- `super_admin` não é afetado.
- Testes unitários/integração da área verdes; `go vet ./...`, `go build ./...`, `make test` passam.

## Fora do escopo

- Revogar JWTs já emitidos; bloquear leitura de dados por sessões existentes.
- Alterar status via API (spec 02) ou UI (spec 06).
- Testes de conexão de canal, templates e envios que não são mensagens.
- Cache de status de tenant.
