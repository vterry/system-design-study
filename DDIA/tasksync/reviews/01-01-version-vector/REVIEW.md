# Revisão Principal Engineer — Tarefa 1.1: `Dot` & `VersionVector` (`pkg/crdt`)

- **Escopo analisado:** [`pkg/crdt/version_vector.go`](../../pkg/crdt/version_vector.go) e [`pkg/crdt/version_vector_test.go`](../../pkg/crdt/version_vector_test.go)
- **Referência alternativa lado a lado:** [`version_vector_alt.go`](./version_vector_alt.go) (isolada com `//go:build ignore`)
- **Veredito:** `APROVADO COM RESSALVAS`

---

## 1. Evidências de Execução

Comandos executados a partir de `DDIA/tasksync/`:

- `go vet ./...` -> **PASS** (exit code `0`, sem avisos; confirma também que `reviews/01-01-version-vector/version_vector_alt.go` não interfere no módulo).
- `go test -race -v ./pkg/crdt -run TestVersionVector` -> **PASS** (`ok tasksync/pkg/crdt 1.038s` — todos os subtestes unitários e *table-driven* + `[rapid] OK, passed 100 tests`).

---

## 2. Pontos Positivos

1. **Functional Core puro (DDIA):** `pkg/crdt/version_vector.go` não possui I/O, rede, banco de dados nem `time.Now()`, respeitando integralmente o isolamento determinístico do motor CRDT.
2. **Alinhamento entre igualdade estrutural e causal:** `CreateVector` ([`version_vector.go#L22-L30`](../../pkg/crdt/version_vector.go#L22-L30)) filtra contadores `0` na criação, fazendo `maps.Equal` coincidir com `Compare == EQUAL`.
3. **Isolamento de memória:** `CreateVector`, `Clone` e `Merge` retornam novos mapas sem mutar os vetores de entrada, validado por testes dedicados de isolamento.
4. **Semântica completa de `Dot` e causalidade:** `Increment` retorna `Dot{ActorID, Sequence}` (protegendo mapa `nil`), `Contains` trata `Sequence == 0` como não observado e `Compare` cobre corretamente `EQUAL`, `BEFORE`, `AFTER` e `CONCURRENT`.
5. **Property-Based Testing com `rapid`:** valida comutatividade, associatividade e idempotência do `Merge` em 100 execuções geradas aleatoriamente.

---

## 3. Achados da Revisão

### `[IMPORTANTE]` Asserções no `rapid.Check` usam o `t` externo em vez de `r *rapid.T`
- **Onde:** [`version_vector_test.go#L227-L238`](../../pkg/crdt/version_vector_test.go#L227-L238)
- **Problema:** Dentro de `rapid.Check(t, func(r *rapid.T) { ... })`, as linhas 235–237 chamam `assert.True(t, ...)` passando o `*testing.T` externo em vez de `r`.
- **Critério esperado:** Passar `r` (`assert.True(r, ...)`), pois o `rapid` precisa interceptar falhas via `*rapid.T` para interromper a iteração e executar o *shrinking* até o menor contraexemplo reproduzível.

### `[IMPORTANTE]` Subtestes com parâmetro `*testing.T` não nomeado
- **Onde:** [`version_vector_test.go#L59`](../../pkg/crdt/version_vector_test.go#L59), [`version_vector_test.go#L181`](../../pkg/crdt/version_vector_test.go#L181) e [`version_vector_test.go#L286`](../../pkg/crdt/version_vector_test.go#L286)
- **Problema:** Os callbacks de `t.Run(c.name, func(*testing.T) { ... })` deixam o parâmetro sem nome e continuam usando o `t` do escopo pai nas asserções.
- **Critério esperado:** Usar `func(t *testing.T)` para sombrear corretamente o `t` externo e atribuir eventuais falhas ao subteste exato.

### `[SUGESTÃO]` Lookup redundante e type cast desnecessário em `CreateVector`
- **Onde:** [`version_vector.go#L24-L27`](../../pkg/crdt/version_vector.go#L24-L27)
- **Problema:** `if initial[ActorID(k)] > 0` refaz um lookup no mapa e converte `k` que já é do tipo `ActorID`, apesar de o `for k, v := range initial` já fornecer o valor em `v`.
- **Critério esperado:** Simplificar para `if v > 0 { vv[k] = v }`. Veja [`version_vector_alt.go`](./version_vector_alt.go).

### `[SUGESTÃO]` Convenção de nomenclatura Go e erro sentinela em `Increment`
- **Onde:** [`version_vector.go#L36-L40`](../../pkg/crdt/version_vector.go#L36-L40)
- **Problema:** O parâmetro `actorId` foge do padrão Go para siglas (`actorID`) e o erro de vetor `nil` é criado inline (`errors.New(...)`), dificultando verificação via `errors.Is`.
- **Critério esperado:** Nomear `actorID ActorID` e expor `var ErrNilVersionVector = errors.New(...)`.

### `[SUGESTÃO]` Simplificação booleana em `Contains` e retorno antecipado em `Compare`
- **Onde:** [`version_vector.go#L56-L59`](../../pkg/crdt/version_vector.go#L56-L59) e [`version_vector.go#L72-L101`](../../pkg/crdt/version_vector.go#L72-L101)
- **Critério esperado:** `Contains` pode retornar diretamente `return v[dot.ActorID] >= dot.Sequence`, e `Compare` pode retornar `CONCURRENT` imediatamente assim que `srcIsGreater && dstIsGreater` se tornarem verdadeiros.

### `[SUGESTÃO]` Casos de borda adicionais na tabela de `Compare`
- **Onde:** [`version_vector_test.go#L240-L290`](../../pkg/crdt/version_vector_test.go#L240-L290)
- **Critério esperado:** Cobrir explicitamente dois vetores vazios/`nil` (`EQUAL`) e comparação com mapas literais contendo `0` explícito (`VersionVector{"us": 0}` vs. `VersionVector{}` -> `EQUAL`).

---

## 4. Comparação Lado a Lado

Consulte [`version_vector_alt.go`](./version_vector_alt.go) para ver a versão alternativa comentada mantendo o mesmo contrato público de `pkg/crdt` (com `//go:build ignore`).

---

## 5. Perguntas de Aprofundamento DDIA

1. Por que o `TaskSync` escopa o `VersionVector` por **board/entidade** (em vez de um único `VersionVector` global do sistema) e qual problema do DDIA Cap. 5 isso evita quando há milhões de dispositivos móveis offline?
2. Como o filtro de valores `0` em `CreateVector` garante que `maps.Equal(v1, v2)` concorde com `v1.Compare(v2) == EQUAL` — e o que aconteceria se um chamador externo construísse diretamente `VersionVector{"us": 0}` sem passar por `CreateVector`?

---

## 6. Prompt NotebookLM — Video Overview da Tarefa 1.2 (`MVRegister[T]`)

Use o prompt abaixo no **NotebookLM** (usando o DDIA Cap. 5 e [`docs/ARCHITECTURE_NOTEBOOKLM.md`](../../docs/ARCHITECTURE_NOTEBOOKLM.md) como fontes) para gerar o vídeo explicativo da Tarefa 1.2:

```text
Crie um Video Overview didático e objetivo (6 a 8 minutos) em português explicando como funciona o Multi-Value Register (MV-Register) no projeto TaskSync, conectando diretamente a teoria do Capítulo 5 do livro Designing Data-Intensive Applications (DDIA — Martin Kleppmann) à implementação em Go na Tarefa 1.2 (`pkg/crdt/mv_register.go`).

Estruture a explicação nos seguintes blocos:
1. O Problema Real no TaskSync (Offline-First & Multi-Leader):
   - Dois dispositivos do mesmo usuário (ex.: celular offline e laptop online) ou duas regiões editam a descrição/título do mesmo card concorrentemente.
   - Por que Last Write Wins (LWW) com relógio físico (`time.Now()`) causa perda silenciosa de dados (DDIA Cap. 5 — "Handling Write Conflicts" e Cap. 8 — clock skew).
2. A Solução com MV-Register + Version Vectors (`Dot` + `VersionVector`):
   - Como cada escrita gera um `Sibling{Value, Dot}` e atualiza o `VersionVector` causal do registrador.
   - Diferença prática entre escrita causal subsequente (`Set` após observar o estado atual -> colapsa os siblings de volta para 1 valor) e escrita concorrente (`Merge` entre réplicas que divergiram -> preserva múltiplos siblings sem perda silenciosa).
3. Anatomia do Algoritmo `MVRegister[T].Merge(other)` (sem mostrar código pronto, focando nas regras e invariantes):
   - Como decidir quais `Entries` de cada lado sobrevivem: um sibling de `A` sobrevive se ainda não foi observado pelo `VersionVector` de `B` OU se também está ativo em `B` (deduplicação de `Dot`s idênticos).
   - Por que um sibling que está no `VersionVector` de `B`, mas não está mais em `B.Entries`, significa que `B` já o observou e o sobrescreveu causalmente (logo deve ser descartado!).
   - Como o `VersionVector` final do merge é o máximo ponto a ponto (`a.VersionVector.Merge(b.VersionVector)`) e por que é obrigatório isolar slices e mapas contra mutação colateral.
4. Garantias Matemáticas (Property-Based Testing com `rapid`):
   - Por que `Merge` precisa ser comutativo, associativo e idempotente para garantir convergência eventual em topologias Multi-Leader e All-to-All, independentemente da ordem ou duplicação de entregas na rede.
```
