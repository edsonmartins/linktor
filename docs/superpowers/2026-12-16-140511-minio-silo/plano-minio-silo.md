# Substituição da imagem MinIO por pgsty/silo — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Trocar a imagem do serviço `minio` do `docker-compose.yml` de `minio/minio:RELEASE.2025-04-22T22-12-26Z` (removida do Docker Hub) para `pgsty/silo:latest` e atualizar o comentário NOTE obsoleto, sem alterar mais nada no serviço.

**Architecture:** Uma edição textual em `docker-compose.yml`: a linha `image:` do serviço `minio` passa a apontar para `pgsty/silo:latest` e o comentário NOTE acima do serviço é substituído por uma nota curta documentando que silo é a substituta MinIO-compatível e que `latest` foi a escolha do operador. `command`, `environment`, `ports`, `volumes` (`minio_data`), `healthcheck` e `networks` permanecem byte-idênticos.

**Tech Stack:** Docker Compose (`docker-compose.yml`), imagem `pgsty/silo:latest`.

## Global Constraints

- Trocar `image:` do serviço `minio` para **`pgsty/silo:latest`** (escolha deliberada do operador; o tradeoff de reprodutibilidade fica documentado no comentário do arquivo).
- Substituir o comentário NOTE obsoleto (que descreve a imagem morta como "last known-good pinned release") por uma nota curta: silo é a substituta MinIO-compatível após a MinIO encerrar as imagens community; `latest` foi a escolha do operador.
- Nada mais muda: `command`, `environment`, `ports`, `volumes` (`minio_data`), `healthcheck` e `networks` permanecem idênticos.
- **Sem seção de validação/testes**: a nova imagem já foi testada (instrução do operador).
- O checkpoint de testes do fluxo padrão **não se aplica** a esta tarefa: é uma edição de configuração com a imagem já testada; nenhuma task deste plano tem etapa obrigatória de verificação/validação.
- Critérios de aceite (declarativos): `docker compose config` renderiza `pgsty/silo:latest` para o serviço `minio`; a referência `minio/minio` não existe mais em `docker-compose.yml`; o restante do serviço `minio` (command/env/ports/volumes/healthcheck/networks) byte-idêntico ao atual.
- Fora de escopo (não tocar): menções conceituais a MinIO no README/docs, qualquer outro serviço do compose e outros arquivos do repositório (ex.: `deploy/docker-compose.prod.yml`).
- Cada task escreve **exatamente um arquivo**; só o controller commita (apenas o arquivo da task, após o implementador reportar).

---

## Phase 1: Trocar a imagem e o comentário do serviço minio

> **Execution:** non-blocking — level 1 of the dependency graph. Cada task aqui começa assim que seu `Depends on:` estiver aprovado e commitado e seu arquivo estiver livre; não espera a fase anterior terminar nem as colegas de fase. 1 task, um subagente, despachada assim que ficar disponível.

### Task 1: docker-compose — imagem `pgsty/silo:latest` e comentário NOTE

**Depends on:** []

**Files:**
- Modify: `docker-compose.yml:67-72`

**Commit (controller only):** O implementador deixa as mudanças não commitadas. O controller commita somente o arquivo em `Files:` depois do report, antes da revisão.

**Interfaces:**
- Consumes: nada.
- Produces: serviço `minio` do `docker-compose.yml` com `image: pgsty/silo:latest` e comentário NOTE atualizado; restante do serviço inalterado.

- [ ] **Step 1: Substituir o comentário NOTE e a linha `image:`**

Em `docker-compose.yml`, no bloco do serviço `minio`, substituir:

```yaml
  # MinIO - S3 Compatible Storage for Media
  # NOTE: MinIO ended community Docker image publishing in Oct/2025; this is the
  # last known-good pinned release. Migrating to an actively-maintained image
  # (bitnami/minio, chainguard) is tracked as a follow-up decision.
  minio:
    image: minio/minio:RELEASE.2025-04-22T22-12-26Z
```

por:

```yaml
  # MinIO - S3 Compatible Storage for Media
  # NOTE: silo is the MinIO-compatible replacement after MinIO ended community
  # Docker image publishing in Oct/2025. `latest` is the operator's choice;
  # upgrades are deliberate (pull + recreate).
  minio:
    image: pgsty/silo:latest
```
