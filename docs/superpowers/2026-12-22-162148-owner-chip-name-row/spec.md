# Spec — chip de status do owner na linha do nome

Data: 2026-12-22
Origem: pedido direto do usuário, com protótipo aprovado.

## Contexto

No modal "Editar organização" do super admin (página `/tenants`), a seção Owner
(`web/admin/src/app/(dashboard)/tenants/components/owner-section.tsx`, card com
nome/e-mail do owner) exibe o chip de status (`Ativo`/`Inativo`) misturado na
linha dos botões de ação (Editar, Redefinir senha, Desativar/Reativar).

O usuário pediu para mover o chip para a mesma linha do nome do owner,
alinhado à direita. Protótipo HTML único aprovado pelo usuário em
`E:\projetos\linktor\prototipo-owner-chip.html` (fora do repositório; não
commitar).

## Mudança

Somente layout do card do owner em `owner-section.tsx`:

1. O `<Badge>` de status sai do grupo de botões e passa a compartilhar a linha
   do nome (`<p className="font-medium">{owner.name}</p>`), alinhado à direita.
2. O e-mail permanece logo abaixo do nome.
3. Os botões de ação (Editar, Redefinir senha, Desativar/Reativar) formam o
   grupo abaixo, sem alteração de comportamento.

## Critérios de aceite

1. Chip `Ativo`/`Inativo` na mesma linha do nome do owner, alinhado à direita.
2. Variantes do badge (`success` quando ativo, `secondary` quando inativo) e os
   toggles Desativar/Reativar permanecem idênticos em comportamento.
3. Nenhum outro elemento do modal ou da página é alterado.
4. `npx tsc --noEmit` em `web/admin` sem erros.
5. `npx playwright test e2e/tenants-owner.spec.ts` passa (as asserções são por
   role/texto, não por layout).

## Fora de escopo

- Alterar comportamento, textos, i18n ou rotas.
- Demais seções do modal e outras páginas.
- Commitar o protótipo HTML.