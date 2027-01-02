# Spec — Cliente do WhatsApp oficial sem telefone

**Origem:** leitura do código em 01/01/2027, confirmada por teste: duas pessoas sem telefone caem no mesmo contato e na mesma conversa.
**Branches:** `fix/contato-sem-identificador` (R1 a R3) e `feat/whatsapp-id-de-usuario` (R4 a R11), a partir de `main`.

## Contexto

- `processWhatsAppMessage` (`internal/api/handlers/webhook.go`) copia `messages[].from` para `phone` e `sender_id`, mesmo vazio. `parseMessage` (`internal/adapters/whatsapp_official/webhook.go`) faz igual.
- `getOrCreateContact` (`internal/application/usecase/receive_message.go`) usa a chave porque ela existe, sem ver que está vazia: procura e grava `identifier = ''`.
- `uq_contact_identities_tenant_channel_identifier` (migração 00007) trata `''` como qualquer valor. A segunda pessoa encontra a identidade da primeira.
- `FindOpenByContactAndChannel` devolve então a conversa aberta da primeira pessoa.

## O que a Meta documenta

| Ponto | Fonte |
|---|---|
| `contacts[].user_id` e `messages[].from_user_id` trazem o BSUID e vêm sempre | referência do webhook `messages`, 04/11/2026 |
| `contacts[].wa_id` e `messages[].from` são **omitidos** quando a pessoa usa nome de usuário e o telefone não está disponível | idem |
| `contacts[].profile.username` só vem para quem tem nome de usuário | idem |
| Formato: país em duas letras, ponto, até 128 alfanuméricos. O do portfólio pai tem `ENT.` depois do país | página de BSUID |
| O BSUID vale por portfólio de empresas e muda quando a pessoa troca de número | idem |
| Envio: o BSUID vai em `recipient`; se `to` também for, `to` vence | idem |
| Modelo de autenticação não aceita BSUID: erro 131062 | changelog, 04/11/2026 |
| A troca chega como mensagem `system`, tipo `user_changed_user_id` ou `user_changed_number`, com `system.user_id` e `system.previous_user_id`, e sem `contacts` | changelog, 11/08/2026, e referência de `system` |
| `user_id_update` **não** é um campo que se assina, embora a página de BSUID ainda o descreva | changelog, 11/08/2026 |

Páginas, em `https://developers.facebook.com/documentation/business-messaging/whatsapp/`: `business-scoped-user-ids/`, `changelog`, `webhooks/reference/messages`, `webhooks/reference/messages/system`.

**Conferido em 02/01/2027, no texto das páginas:** os nomes de campo acima; `recipient` sem `to`, e `to` vence quando os dois vão; erro 131062; `system.user_id` e `system.previous_user_id`; `user_id_update` não é assinável; o BSUID muda com a troca de número.

**Não confirmado:**
- Nenhum aviso real sem telefone foi visto.
- Se `from_user_id` vem nas mensagens `system`: os exemplos não trazem. A correção não depende disso.
- Versão mínima da Graph API para `recipient`: a página não cita nenhuma. O padrão do Linktor é `v23.0`.
- O envio por BSUID estava previsto para julho de 2026; não há anúncio separado.
- Em `user_changed_number`, `from` parece ser o número antigo e `system.wa_id` o novo, pelo exemplo da página. O Linktor usa `wa_id` como número novo e `from` só para achar o contato.

## Requisitos

- **R1** — A chave do contato é o primeiro valor não vazio entre `phone`, `sender_id`, id externo da mensagem e id interno. Sem nenhum, erro de validação.
- **R2** — Duas mensagens sem identificação de pessoas diferentes nunca compartilham contato nem conversa, e as duas ficam gravadas.
- **R3** — O banco recusa identidade vazia nova e não altera nem apaga as que já existem.
- **R4** — Com BSUID, a pessoa é reconhecida por ele. `Contact.Phone` nunca recebe um BSUID.
- **R5** — Telefone e BSUID da mesma mensagem ficam no mesmo contato, salvo a R7.
- **R6** — O aviso de troca leva ao contato que já existe, por `previous_user_id` ou, sem ele, pelo número antigo (`from`), nunca pelo número novo. O número antigo nunca vira endereço de resposta, com ou sem `system.user_id` no aviso. Exceção: sem `user_id`, e com o número antigo desconhecido ou em disputa, o aviso fica no contato que já tem o número novo, por falta de outra chave, e esse número entra em disputa.
- **R7** — BSUID que já tem contato leva sempre a ele, mesmo que o telefone seja de outro. Contatos não são unidos; o log avisa só com ids de contato (INV-002). BSUID novo entra no contato do telefone, menos se esse contato tem outro BSUID ou se o telefone está em disputa: aí nasce um contato só com o BSUID. Telefone em disputa é o que chegou com o BSUID de outro contato ou o que um aviso de troca disse que a pessoa deixou; ele não leva mais ninguém sem BSUID conhecido ao contato antigo.
- **R8** — A resposta sai para o endereço da última mensagem recebida na conversa, salvo: (a) se o contato tem BSUID mais novo que o da mensagem, mesmo que ela seja um aviso de troca, vale a identidade atual; (b) se o telefone está em disputa, a resposta sai pelo BSUID. Sem BSUID nesse caso, o telefone só serve se a mensagem chegou por ele desde a disputa; senão o envio é recusado por falta de endereço seguro.
- **R9** — No envio, BSUID vai em `recipient`, sem `to`.
- **R10** — `message.received` leva `metadata.waUserId` e `metadata.waUsername`. Sem telefone, `senderId` é o BSUID, nunca vazio. Mudança aditiva no `linktor-channel-v1`.
- **R11** — Canais que não mandam BSUID seguem exatamente como hoje, fora a R1. `wa_user_id` só vale no canal oficial: o webhook genérico repassa metadata de quem chama.

## Outros canais

A R1 vale para todos, porque a chave é decidida num lugar só. Pela leitura, estes também gravariam identidade vazia se o provedor mandasse o remetente em branco: SMS, voz, e-mail, Direto, Slack, Teams, Facebook e Instagram. Não há caso conhecido. O mais provável é voz com número oculto: cada evento da chamada passa a ter o próprio contato, em vez de todos os ocultos dividirem um. RCS já se protegia. O WhatsApp não oficial usa o LID quando não há número.

## Fora de escopo

- Conta sem BSUID habilitado na Meta: quem herda o número antigo de um cliente ainda cai no contato dele, porque não há chave que separe os dois. A resposta ao cliente que trocou sai para o número novo.
- Quem escreve primeiro com o telefone escondido fica num contato separado do histórico que já tinha pelo telefone.
- Dois avisos de troca entregues em ordem invertida e, em conta sem BSUID, mensagem antiga reentregue depois do aviso: o webhook grava a hora da chegada, não a da Meta.
- Em conta sem BSUID, mensagem do número novo processada antes do aviso de troca, ou conversa parada de quem foi e voltou de número: a resposta ali é recusada até a pessoa escrever de novo.
- `POST /contacts/{id}/identities` grava a identidade sem `tenant_id`, fora da regra única: o mesmo telefone posto à mão em dois contatos continua possível. Já era assim.
- Unir ou separar contatos já gravados.
- Número que passou para outra pessoa, quando nem o contato antigo tem BSUID gravado nem a pessoa nova já era conhecida por outro endereço: nada mostra a troca, e o telefone continua levando ao contato antigo.
- Número que mudou de dono sem aviso e cujo dono novo ainda não escreveu: nada mostra a troca.
- Envio iniciado pela empresa a um número que mudou de dono: o número ainda leva ao contato antigo.
- O BSUID vale por portfólio. Organização com canais em portfólios diferentes vê a mesma pessoa com dois BSUIDs, e ela fica em dois contatos. Separar é preferível a misturar.
- Pedir o telefone ao cliente (`REQUEST_CONTACT_INFO`). Próximo passo natural, a desenhar.
- Canal de teste: a allowlist é por telefone e continua recusando envio a BSUID, como deve. Para homologar a resposta por BSUID é preciso decidir como autorizar.
- Campanhas, chamadas, bloqueio, pedidos, pagamentos e fluxos, que endereçam por telefone. Não foram analisados.
- Mensagem `system` continua entrando como texto do contato, agora com o texto da Meta em vez de vazia. Ela pode acionar o robô do canal, como hoje.
- Achado à parte, não corrigido: `importContact` (`internal/application/service/history_import.go`) chama `FindByPhone(ctx, phone, tenantID)`, e a assinatura é `(ctx, tenantID, phone)`. Pela leitura, a importação nunca encontra o contato existente.
