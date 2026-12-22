# Spec — Mensagem detalhada de erro do endpoint custom na listagem de modelos

**Origem:** relato do usuário (token errado ou vazio em provedor custom com token → toast genérico "custom endpoint returned an unexpected response").
**Branch:** `fix/custom-endpoint-error-detail` (a partir de `main`).

## Contexto

- `POST /api/v1/ai/custom-models` (`BotHandler.CustomModels`) e o branch `custom` de `POST /api/v1/ai/providers/:provider/validate` (`AIHandler.ValidateProviderModels`) chamam `fetchCustomModels` (`internal/api/handlers/bot.go`).
- Quando `GET {base_url}/models` responde qualquer status diferente de 200, `fetchCustomModels` descarta o corpo e retorna 502 com a mensagem fixa `custom endpoint returned an unexpected response`. O admin exibe `error.message` no toast de erro de **[Ver modelos]** (`use-bot-model-discovery.ts`), então a mensagem genérica chega ao usuário.
- Exemplo observado: endpoint `http://10.95.7.27:8000/v1` responde 401 com `{"error":{"message":"Invalid API key provided.","type":"invalid_request_error","param":null,"code":"invalid_api_key"}}` para token vazio ou errado.

## Objetivo

Exibir na UI o problema exato retornado pelo endpoint upstream quando a listagem de modelos do provedor `custom` falha por status HTTP não-200, sem nunca expor o token.

## Requisitos

### R1 — Diagnóstico sanitizado do status HTTP do endpoint custom

- Em `fetchCustomModels`, quando `resp.StatusCode != http.StatusOK`, ler no máximo `upstreamerr.MaxErrorBodyBytes` (8 KiB) do corpo da resposta e compor a mensagem pública do erro 502:
  - começa com `custom endpoint returned HTTP <status>` (ex.: `custom endpoint returned HTTP 401`);
  - quando o corpo traz uma mensagem, acrescentar `: <mensagem>`:
    - corpo JSON: extrair `error.message` (envelope OpenAI), `error` quando string, `message` ou `detail`;
    - corpo não-JSON ou JSON sem esses campos: usar o corpo cru (trim);
  - o texto extraído DEVE ser sanitizado com `upstreamerr.New(statusCode, detail, apiKey).Body`, que redige o token efetivo (formas crua, JSON-escaped e URL-encoded) e trunca em 512 runas; após sanitizar, se o token efetivo ainda for detectado (`upstreamerr.ContainsKey`, inclusive após decodificar escapes Unicode `\uXXXX`), o detalhe é omitido (fail-closed);
  - corpo vazio, ilegível, ou que atinge o limite de leitura de `upstreamerr.MaxErrorBodyBytes` (possivelmente truncado) → apenas `custom endpoint returned HTTP <status>`.
- O status HTTP continua 502 com código `BAD_GATEWAY`; o token efetivo nunca pode aparecer na resposta.
- Respostas 200 (inclusive erros in-band do probe), falhas de transporte, demais mensagens e o caminho de probe ficam inalterados.

### R2 — Cobertura de testes

- Atualizar `TestBotHandler_CustomModels_UpstreamErrorDoesNotReflectToken` (`internal/api/handlers/bot_custom_models_test.go`) para o novo contrato: a resposta 502 mostra `HTTP 401` e a mensagem do upstream com o token redigido (`[redacted]`), sem o token em claro.
- Adicionar casos em `bot_custom_models_test.go`: mensagem `Invalid API key provided.` exibida com o status; corpo vazio → apenas o status; corpo não-JSON → texto sanitizado/truncado; token nunca presente.
- `go test ./internal/api/handlers/...` verde.

## Fora de escopo

- Caminho de probe do custom (HTTP 200 in-band, timeout, transporte) e mensagens de provedores não-custom.
- Mudanças na UI admin (já exibe `error.message` do backend), i18n e docs Swagger.
