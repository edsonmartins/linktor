# Spec — Ordem dos campos do formulário de bot (criar + configuração)

Issue/origem: pedido direto do operador (pós-PR #12), com protótipo HTML aprovado em 2026-12-18.

## Contexto

Após o PR #12 (credenciais dos provedores de IA), o modal de criação de bot (`web/admin/src/app/(dashboard)/bots/page.tsx`) e a página de configuração do bot (`web/admin/src/app/(dashboard)/bots/[id]/page.tsx`) exibem os campos assim:

1. Nome do Bot
2. Tipo do Bot
3. Provedor de IA **e** Modelo lado a lado (grid de duas colunas)
4. Token do provedor + [Validar] dentro de um bloco com borda

## Requisito (aprovado pelo operador)

Em **ambas** as telas, os campos devem seguir a ordem abaixo, **cada um em uma linha** (largura total, sem grid de duas colunas para provedor+modelo):

1. Nome do bot
2. Tipo do bot
3. Provedor de IA
4. Token do provedor + botão [Validar]
5. Modelo

Detalhes de layout validados no protótipo aprovado (`proto-bot-form.html` nesta pasta):

- O bloco do token **não tem borda** — o campo (label + input password + [Validar] à direita) tem o mesmo visual das demais linhas.
- Com provedor **Custom**, o campo de URL permanece na linha imediatamente acima do token (comportamento existente do PR #12 preservado).
- Na tela de edição, o status do token salvo ("Token próprio salvo" + "Remover token do bot" + "Usar credencial global") permanece sob o campo de token.
- O combobox de modelos permanece autocomplete pesquisável (comportamento existente do PR #12 preservado); passa a ocupar linha própria.
- Sem numeração/annotações visuais no produto final (os números eram só anotação do protótipo).

## Comportamento NÃO muda

- Toda a lógica do PR #12 permanece: validação de token ([Validar]), precedência de credencial, gating de salvar/testar, tokenless em Custom, limpeza ao trocar provedor, modelo salvo selecionável na edição.
- Nenhuma chave i18n nova; nenhum backend.

## Fora de escopo

- Alterar ordem de outros campos do formulário (ex.: campos de conversa/escalation).
- Refatorar componentes `ProviderTokenField`/`ModelCombobox` (apenas a composição/ordem nas duas páginas muda).
- Temas/cores além do já existente no admin.

## Critérios de aceite

- [ ] Modal de criação: ordem Nome → Tipo → Provedor → Token+Validar → Modelo, cada um em uma linha (largura total).
- [ ] Página de configuração: mesma ordem, cada um em uma linha; status do token salvo sob o campo de token.
- [ ] Bloco do token sem borda nas duas telas.
- [ ] Custom: campo de URL na linha acima do token (inalterado).
- [ ] Type-check do admin (`tsc --noEmit`) verde; comportamento funcional idêntico ao atual (verificação manual: validar token, salvar, trocar provedor).

## Protótipo aprovado

`proto-bot-form.html` (cópia do HTML único apresentado e aprovado; screenshots de referência na sessão de aprovação).