# Plano — Cliente do WhatsApp oficial reconhecido pelo id da Meta

**Spec:** `spec-contato-sem-telefone.md`, R4 a R11. Reescrito depois de três reprovações: uma responsabilidade por tarefa.

**Ramo:** `feat/whatsapp-id-de-usuario`, a partir de `fix/contato-sem-identificador`

**Prioridade:** nunca pôr duas pessoas no mesmo contato nem responder à pessoa errada. Separar uma pessoa em dois contatos é aceitável.

Cada tarefa começa pelo teste que falha.

- [ ] **Task 1 — Formato (R4).** `entity.IsWhatsAppUserID`, em `internal/domain/entity/whatsapp_user_id.go`.
- [ ] **Task 2 — Leitura do webhook (R4, R6, R10).** `whatsapp_official.Sender`, usado pelos dois leitores: grava só o que veio. `ApplyChange`: no aviso de troca, `wa_id` é o endereço e `from` só serve para achar o contato, com ou sem `user_id`.
- [ ] **Task 3 — Envio (R9).** `Client.SendMessage` põe BSUID em `recipient`, sem `to`.
- [ ] **Task 4 — Telefone em disputa (R7).** `ContactRepository.MarkPhoneShared` marca a identidade com a data. `AddIdentity` não apaga a marca. Teste no PostgreSQL.
- [ ] **Task 5 — Escolha do contato (R5 a R7).** `findWhatsAppUser`, nesta ordem: BSUID; BSUID anterior; telefone anterior; telefone, que não é consultado em aviso de troca. `belongsToSomeoneElse` recusa contato com outro BSUID ou telefone em disputa, também para quem perde a corrida da criação e para o aviso de troca sem BSUID.
- [ ] **Task 6 — Ligação das identidades (R5 a R7).** `linkWhatsAppUser` grava o que veio, marca o telefone de outro contato e o que a pessoa deixou. Falha aqui não impede a entrada da mensagem.
- [ ] **Task 7 — Endereço da resposta (R8).** `service.ReplyRecipient`, nos dois caminhos de envio e na reação. `GetIdentityByChannel` é a escolha sem mensagem guardada.
- [ ] **Task 8 — Contrato (R10, R11).** `waUserId` e `waUsername` em `message.received`. `wa_user_id` só vale no canal oficial.
- [ ] **Task 9 — Verificação.** `go vet ./... && go build ./... && make test`, `go test -race` nos pacotes alterados e `go test -tags=integration -count=1 ./internal/infrastructure/database/...`.

## Cenários que os testes cobrem

Telefone escondido e depois visível, e o contrário; troca de número com e sem telefone, com e sem BSUID no aviso; duas trocas seguidas; conversa de outro canal parada antes da troca; número herdado por uma e por duas pessoas; número que era de contato antigo sem BSUID; conta sem BSUID em que a pessoa volta ao número antigo ou herda o de outra; a mesma pessoa em dois contatos antes de o número mudar de dono; corrida na criação; banco indisponível ao conferir o dono.
