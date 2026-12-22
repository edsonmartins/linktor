# Mudança incompatível: `message.received` usa `content.attachments[]`

Data: 2026-12-17
Contrato: `linktor-channel-v1`

## O que mudou

`data.message.content.media` (objeto único) foi **removido**. No lugar, eventos
com anexos trazem `data.message.content.attachments[]`, uma lista ordenada pela
ordem persistida (`position`):

```json
{
  "content": {
    "text": "segue os arquivos",
    "attachments": [
      {"url": "https://cdn/1.jpg", "type": "image", "mimeType": "image/jpeg", "filename": "1.jpg", "size": 1024},
      {"url": "https://cdn/2.pdf", "type": "document", "mimeType": "application/pdf", "filename": "2.pdf", "size": 2048}
    ]
  }
}
```

- `url` é sempre presente; `type`, `mimeType`, `filename`, `size` são opcionais (`omitempty`).
- Sem anexos, o campo `attachments` é omitido (e `media` não existe mais).
- A ordem do array é a do `position` persistido.

## Migração para consumidores (VendaX/DeskLenz e integrações)

1. Trocar a leitura de `data.message.content.media` por
   `data.message.content.attachments[]` (array).
2. Tratar o array vazio/ausente como "sem anexo" e usar `content.text` para o texto.
3. Persistir/encaminhar todos os itens na ordem recebida, sem assumir um único anexo.

A API REST (`attachments[]` no request/resposta `entity.Message.Attachments`
com `position`/`delivery_*`) e o SDK Go foram atualizados junto; consumidores
externos do webhook precisam migrar no mesmo deploy.
