# Remoção do apelido do modelo customizado

## Objetivo

Na branch `feat/bot-custom-model`, remover o campo de apelido do modelo antes de integrar a funcionalidade. O modelo continua a ser identificado por `model`, que contém o ID selecionado.

## Backend e compatibilidade

- Remover `CustomModelAlias` de `entity.BotConfig`, dos inputs do serviço e dos contratos dos handlers de criação, atualização de bot e atualização de configuração. Remover atribuições, mesclagens e a validação exclusiva do apelido.
- A API não exige, usa ou retorna `custom_model_alias`. Se um cliente antigo enviar essa chave, ela segue o tratamento existente de campos JSON desconhecidos, sem lógica especial de compatibilidade.
- Sem migração: o JSONB existente é lido pelo mesmo decodificador, que ignora a chave antiga. Ela deixa de ser gravada quando `bots.config` é reserializado por uma atualização bem-sucedida; registros não regravados podem mantê-la no banco.
- Preservar a exigência de URL válida e ID de modelo para o provider `custom`, a descoberta via **Ver modelos** e as regras existentes de configuração, preservação, limpeza, criptografia e redação do token.

## Admin

- Remover o campo dos formulários de criação e edição, inclusive na conversão para `custom`. Remover estado, valores iniciais, validações e montagem de payload exclusivos do apelido.
- Remover a chave dos tipos TypeScript de configuração e requests e excluir `bots.customAlias` e `bots.detail.customAlias` dos catálogos `en`, `pt-BR` e `es`.

## Verificação

- Ajustar fixtures e asserções da entidade, serviço, handlers e testes de segredos do bot. Quando um teste usava o apelido como marcador de alteração, usar um campo persistido equivalente que mantenha a finalidade da asserção.
- Cobrir criação, edição e conversão para `custom` sem apelido, ausência do campo na resposta e leitura de JSONB legado seguida de regravação sem a chave. Manter a cobertura de URL, modelo, descoberta e token.
- Executar os testes Go afetados, incluindo a integração com PostgreSQL para o JSONB legado, e a checagem de tipos do admin. Verificar no admin a criação e a edição/conversão usando **Ver modelos**, sem campo de apelido.
- Conferir o diff acumulado contra a base do PR: nenhum campo, validação, payload, estado, chave i18n ou fixture obsoleta do apelido deve restar. Menções ao nome antigo ficam restritas à documentação da remoção e aos testes explícitos de compatibilidade ou ausência. Alinhar a spec e o plano originais para que seus requisitos, exemplos e verificações não descrevam o apelido como parte da funcionalidade.
