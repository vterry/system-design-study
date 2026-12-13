# Revisão Principal Engineer — Tarefa 1.2: `MVRegister[T]` (`pkg/crdt`)

- **Escopo analisado:** [`pkg/crdt/mv_register.go`](../../pkg/crdt/mv_register.go) e [`pkg/crdt/mv_register_test.go`](../../pkg/crdt/mv_register_test.go)
- **Referência alternativa lado a lado:** [`mv_register_alt.go`](./mv_register_alt.go) (isolada com `//go:build ignore`)
- **Veredito:** `APROVADO`

---

## 1. Evidências de Execução

Comandos executados a partir de `DDIA/tasksync/`:

- `go vet ./...` → **PASS** (exit code `0`, sem avisos).
- `go test -race -v ./...` → **PASS** (`ok tasksync/pkg/crdt 1.092s` — todos os subtestes de `TestMVRegister` + `[rapid] OK, passed 100 tests` e todos os subtestes de `TestVersionVector` + `[rapid] OK, passed 100 tests`).

---

## 2. Pontos Positivos

1. **Functional Core puro e aderência estrita ao DDIA Cap. 5:** zero I/O, zero `time.Now()`, zero LWW baseado em relógio físico; concorrência real preserva todos os *siblings* e sobrescritas causais colapsam o estado sem perda silenciosa.
2. **Semântica exata de `Merge`:** mantém entradas ativas nos dois lados (deduplicadas por `Dot`) ou ainda não observadas pelo `VersionVector` oposto, descartando automaticamente entradas que constam no `VersionVector` oposto mas já foram substituídas.
3. **Isolamento de memória:** `Clone` e `Merge` retornam slices e `VersionVector` independentes dos operandos, impedindo mutação colateral.
4. **Cobertura TDD + Property-Based Testing (`rapid`):** valida cenários concorrentes, dominância causal, colapso pós-resolução, idempotência, registro vazio, isolamento de memória e provas algébricas de comutatividade, associatividade e idempotência com `-race`.

---

## 3. Achados da Revisão

### `[SUGESTÃO]` Deduplicação defensiva via `seen` nos dois loops de `Merge`
- **Onde:** [`mv_register.go#L60-L71`](../../pkg/crdt/mv_register.go#L60-L71)
- **Contexto:** No primeiro loop (`m.Entries`), não há guarda verificando `seen[entry.Dot]`, e no segundo loop (`other.Entries`) `seen[entry.Dot] = struct{}{}` não é gravado ao inserir. Em entradas bem formadas geradas por `Set` e `Merge`, não há duplicatas internas, mas dados recebidos via JSON/Protobuf desserializado podem conter repetições.
- **Critério sugerido:** Checar `seen[entry.Dot]` no início de ambos os loops e registrar `seen[entry.Dot] = struct{}{}` em toda inserção em `survivor`.

### `[SUGESTÃO]` Pré-alocação com *capacity hints* em `Merge`
- **Onde:** [`mv_register.go#L51-L54`](../../pkg/crdt/mv_register.go#L51-L54)
- **Contexto:** `activeDots`, `seen` e `survivor` são alocados sem capacidade inicial.
- **Critério sugerido:** Informar `len(other.Entries)` para `activeDots` e `len(m.Entries) + len(other.Entries)` como capacidade para `seen` e `survivor`, evitando realocações no caminho quente de sincronização.

### `[SUGESTÃO]` Ordenação canônica de `survivor` e receptores por valor em métodos sem mutação
- **Onde:** [`mv_register.go#L50-L78`](../../pkg/crdt/mv_register.go#L50-L78)
- **Contexto:** Como `m.Entries` é percorrido antes de `other.Entries`, `a.Merge(b).Entries` e `b.Merge(a).Entries` têm os mesmos elementos, mas podem ter ordens distintas no slice. Além disso, `Values`, `Clone` e `Merge` não mutam o receptor, mas usam *pointer receiver* (`*MVRegister[T]`), impedindo encadeamento como `a.Merge(b).Values()`.
- **Critério sugerido:** Ordenar `survivors` por `(Dot.ActorID, Dot.Sequence)` para estabilizar snapshots/UI e considerar *value receiver* nos métodos que não mutam o estado (mantendo `*MVRegister[T]` em `Set`). Veja [`mv_register_alt.go`](./mv_register_alt.go).

---

## 4. Comparação Lado a Lado

Consulte [`mv_register_alt.go`](./mv_register_alt.go) para comparar a versão comentada (isolada com `//go:build ignore`).

---

## 5. Perguntas de Aprofundamento DDIA

1. Quando dois usuários editam o título do mesmo card offline gerando 2 *siblings* e um terceiro dispositivo resolve o conflito chamando `Set` após fazer `Merge`, por que o novo `Dot` sobrescreve **ambos** os *siblings* automaticamente quando esse estado é replicado de volta para os outros dispositivos?
2. Por que `MVRegister[T]` funciona muito bem para o **título/descrição** de um card, mas seria inconveniente para a lista de **tags** de um card (motivando o `ORSet[T]` na Tarefa 1.3)?
