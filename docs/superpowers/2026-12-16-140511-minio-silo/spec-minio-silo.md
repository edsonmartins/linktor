# Spec: substituir a imagem minio/minio por pgsty/silo no docker-compose

## Contexto

O serviço `minio` do `docker-compose.yml` pin a imagem
`minio/minio:RELEASE.2025-04-22T22-12-26Z`. A MinIO encerrou a publicação das
imagens community em out/2025 e removeu o repositório `minio/minio` do Docker
Hub, portanto o pull retorna
`pull access denied for minio/minio, repository does not exist` e qualquer
`docker compose up` que recrie o serviço falha. Issue upstream registrada em
`edsonmartins/linktor#144`.

O stack local já roda `pgsty/silo:RELEASE.2026-12-07T07-00-00Z` com
`command`, `environment`, `ports`, `volumes` e `healthcheck` idênticos aos do
serviço no compose, em estado **healthy** — paridade de comportamento já
comprovada em execução.

## Decisão

1. Trocar `image:` do serviço `minio` para **`pgsty/silo:latest`** (escolha
   deliberada do operador; o tradeoff de reprodutibilidade fica documentado no
   comentário do arquivo).
2. Substituir o comentário NOTE obsoleto (que descreve a imagem morta como
   "last known-good pinned release") por uma nota curta: silo é a
   substituta MinIO-compatível após a MinIO encerrar as imagens community;
   `latest` foi a escolha do operador.
3. Nada mais muda: `command`, `environment`, `ports`, `volumes`
   (`minio_data`), `healthcheck` e `networks` permanecem idênticos.
4. **Sem seção de validação/testes**: a nova imagem já foi testada
   (instrução do operador).

## Critérios de aceite

- `docker compose config` renderiza `pgsty/silo:latest` para o serviço `minio`.
- A referência `minio/minio` não existe mais em `docker-compose.yml`.
- O restante do serviço `minio` (command/env/ports/volumes/healthcheck/networks)
  byte-idêntico ao atual.

## Riscos

- `latest` perde reprodutibilidade: um pull futuro pode alterar o comportamento
  sem pin. Mitigação: comentário no compose documenta a escolha; upgrade é
  deliberado (pull + recreate).
- Sem migração de dados: o volume `minio_data` é preservado e já contém dados
  gravados pelo silo.

## Fora de escopo

- Menções conceituais a MinIO no README/docs (o papel S3-compatível continua
  válido com silo).
- Qualquer outro serviço do compose.