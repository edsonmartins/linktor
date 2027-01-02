# Plano — Trava: identidade de contato nunca vazia

**Spec:** `spec-contato-sem-telefone.md`, R1 a R3. A R4 em diante tem plano próprio, no ramo `feat/whatsapp-id-de-usuario`.

**Ramo:** `fix/contato-sem-identificador`

**Files:**
- Modify: `internal/application/usecase/receive_message.go` (`contactIdentifier`, `getOrCreateContact`), `CHANGELOG.md`
- Create: `internal/infrastructure/database/migrations/00025_contact_identity_not_empty.sql`
- Test: `receive_message_identity_test.go`, `migrations_00025_integration_test.go`

- [x] **Step 1:** só o teste, sobre a `main`. Falha com o mesmo contato e a mesma conversa para duas pessoas.

  `go test ./internal/application/usecase -run TestReceiveMessage_TwoSendersWithoutPhoneNeverShareAContact -v`
- [x] **Step 2:** chave = primeiro valor não vazio entre `phone`, `sender_id`, id externo e id interno; sem nenhum, erro de validação. Telefone só com espaço conta como vazio também na busca e no cadastro.
- [x] **Step 3:** migração com `CHECK ... NOT VALID`: recusa linha vazia nova e não toca nas antigas.
- [x] **Step 4:** `go vet ./... && go build ./... && make test` e `go test -tags=integration -count=1 ./internal/infrastructure/database/...`, com PostgreSQL local e pgvector.

## Publicação

A falha junta conversas de pessoas diferentes: a correção segue pelo aviso privado de segurança do GitHub, não por PR público. Sozinha, a trava impede a mistura, mas cada mensagem sem identificação abre uma conversa própria e não pode ser respondida.
