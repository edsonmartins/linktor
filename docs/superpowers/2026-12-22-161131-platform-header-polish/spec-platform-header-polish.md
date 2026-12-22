# Spec — Polish do header das páginas de plataforma (ícones verdes + alinhamento do botão)

## Contexto

- As páginas "Organizações" (`/tenants`) e "Observabilidade" (`/observability`) pertencem ao grupo de navegação `platform` (`web/admin/src/components/layout/nav-config.ts`).
- O ícone do header (`web/admin/src/components/layout/header.tsx`, classe `lk-page-icon`) herda o acento do grupo via `data-accent`; hoje o grupo `platform` usa `accent: 'blue'`, enquanto o sidebar exibe os mesmos ícones em verde (lime).
- O botão "+ Nova organização" está hoje no header (`<Header>` children), ao lado do título, em `web/admin/src/app/(dashboard)/tenants/page.tsx`.
- Protótipo visual aprovado pelo usuário: `prototype.html` (na raiz do repositório, propositalmente não commitado).

## Mudanças aprovadas

### 1. Botão na mesma linha da descrição, alinhado à direita

- Arquivo: `web/admin/src/app/(dashboard)/tenants/page.tsx`.
- Remover o `<Button>` ("Nova organização") dos children de `<Header>`.
- Embrulhar o parágrafo da descrição (`<p className="text-sm text-muted-foreground">{t('subtitle')}</p>`) e o `<Button>` num container `flex items-center justify-between gap-4`, de modo que o texto fique à esquerda e o botão à direita da mesma linha.

### 2. Ícones do header em verde nas duas páginas

- Arquivo: `web/admin/src/components/layout/nav-config.ts`.
- No grupo `platform`: trocar `accent: 'blue'` por `accent: 'lime'`.
- Nenhuma mudança de CSS: `[data-accent='lime']` já existe em `globals.css` (gradiente `#a3e635 → #4d9a06`, glifo branco — house style de todos os headers).
- Decisão registrada: o protótipo mostrava badge lime chapado com glifo escuro; o usuário aprovou a recomendação de manter o house style (badge em gradiente lime com glifo branco), mesma família verde do sidebar (`#a3e635` / `#bef264`).

## Escopo / Não-objetivos

- Sem mudanças de CSS, sem novos componentes, sem mudanças de i18n.
- Demais grupos de navegação (`service`, `automation`, `insights`, `admin`) permanecem inalterados.
- O grupo `platform` contém somente `/tenants` e `/observability`; portanto nenhum outro header é afetado.
- O protótipo `prototype.html` não entra na mudança (não commitar).

## Critérios de aceite

- Em `/tenants`: o botão "+ Nova organização" aparece na mesma linha do texto "Gerencie as organizações da plataforma e seus owners.", alinhado à direita; o header mostra apenas ícone + título.
- Em `/tenants` e `/observabilidade`: o ícone do header fica verde (acento lime), na mesma família de cor dos ícones do sidebar.
- Nenhuma mudança visual em outras páginas do admin.

## Verificação

- Conferência visual nas duas páginas (temas claro e escuro).
- Rodar os e2e existentes `web/admin/e2e/tenants.spec.ts` e `web/admin/e2e/observability.spec.ts`. Nenhum deles assera a posição do botão no header, portanto não há teste a atualizar.
- Mudança puramente de layout/CSS: sem lógica nova, sem testes unitários novos.
