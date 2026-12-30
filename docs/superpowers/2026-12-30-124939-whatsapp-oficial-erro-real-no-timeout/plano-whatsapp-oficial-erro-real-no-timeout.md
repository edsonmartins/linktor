# Plano — Erro real da Meta quando o prazo acaba durante a repetição

**Spec:** `spec-whatsapp-oficial-erro-real-no-timeout.md`

## Task 1: Preservar o último erro da Meta em `doRequest`

**Files:**
- Modify: `internal/adapters/whatsapp_official/client.go` (`doRequest`)
- Test: `internal/adapters/whatsapp_official/client_retry_test.go` (novo)

- [ ] **Step 1: Escrever os testes**, com `httptest` e `graphapi.EnvVar`, chamando `Verificar`:
  1. `TestVerificar_PrazoNaEsperaDevolveErroDaMeta`: o servidor responde 503 com erro JSON; contexto de 200 ms acaba na espera de 1 s. Confere R1 e R2, inclusive `outbound.IsPermanent(classifyError(err)) == false`.
  2. `TestVerificar_PrazoNaNovaTentativaDevolveErroDaMeta`: a primeira resposta é 503 e a segunda trava até o cliente desistir; contexto de 1,5 s. Confere R1, R2 e que houve 2 chamadas.
  3. `TestVerificar_PrazoSemRespostaMantemErroDeRede`: a primeira chamada trava; contexto de 100 ms. Confere R3: `DeadlineExceeded`, sem `*APIRequestError`, mensagem com `request failed`.
- [ ] **Step 2: Rodar e ver 1 e 2 falharem** (3 já passa: protege o comportamento atual).

  `go test ./internal/adapters/whatsapp_official -run 'TestVerificar_Prazo' -v`
- [ ] **Step 3: Implementar.** Na espera, trocar `return nil, ctx.Err()` por:

  ```go
  return nil, interruptedRetryError(lastErr, ctx.Err())
  ```

  Depois de `executeRequest`, antes de `lastErr = err`:

  ```go
  // The context ended mid-retry: keep what the API had already answered.
  if ctxErr := ctx.Err(); lastErr != nil && ctxErr != nil && errors.Is(err, ctxErr) {
  	return nil, interruptedRetryError(lastErr, ctxErr)
  }
  ```

  Função auxiliar, após `doRequest`:

  ```go
  // interruptedRetryError reports the last API error along with the context error
  // that stopped the retries; the context error alone would look like a network
  // timeout and hide the API's answer.
  func interruptedRetryError(apiErr, ctxErr error) error {
  	return fmt.Errorf("%w (retries interrupted: %w)", apiErr, ctxErr)
  }
  ```
- [ ] **Step 4: Verificar**

  `go test -race ./internal/adapters/whatsapp_official ./internal/api/handlers && go vet ./internal/adapters/whatsapp_official`
