# Revisão Principal Engineer — Tarefa 1.4: `OperationEnvelope` & `CausalBuffer` (`pkg/crdt`)

- **Escopo analisado:** [`pkg/crdt/causal_buffer.go`](../../pkg/crdt/causal_buffer.go) e [`pkg/crdt/causal_buffer_test.go`](../../pkg/crdt/causal_buffer_test.go)
- **Referência alternativa lado a lado:** [`causal_buffer_alt.go`](./causal_buffer_alt.go) (isolada com `//go:build ignore`)
- **Veredito:** `APROVADO`

---

## 1. Evidências de Execução

Comandos executados a partir de `DDIA/tasksync/`:

- `go vet ./...` → **PASS** (exit code `0`, sem avisos).
- `go test -race -count=1 -v ./...` → **PASS** (`ok tasksync/pkg/crdt 1.085s` — `TestCausalBuffer`, `TestMVRegister`, `TestORSet` e `TestVersionVector` todos verdes, incluindo `[rapid] OK, passed 100 tests` em cada um).

---

## 2. Pontos Positivos

1. **Functional Core puro e aderência estrita ao DDIA Cap. 5 (*Consistent Prefix Reads*):** zero I/O, zero `time.Now()`, retenção correta de operações recebidas fora de ordem (*write overtaking*) e liberação em cascata multi-salto (`C`, `B`, `A` → `[A, B, C]`).
2. **Isolamento completo de memória:** `OperationEnvelope.Clone()` usa `bytes.Clone` + `CausalContext.Clone()`; `NewCausalBuffer` isola `initial`; `Submit` clona tanto ao reter em `Pending` quanto ao entregar; `PendingOps()` retorna snapshots clonados.
3. **Idempotência e proteção de borda:** ignora `Dot` com `Sequence == 0` e operações já entregues, e deduplica pendentes por `Dot` em `b.Pending`.
4. **Prova empírica via `rapid`:** gera DAGs causais aleatórios, embaralha a ordem de entrega com duplicatas opcionais e prova *liveness* (zero pendentes ao final), entrega exatamente uma vez e *Consistent Prefix Reads* sob `-race`.

---

## 3. Achados da Revisão

### `[SUGESTÃO]` Extrair helpers `isReady` e `deliver` (eliminando duplicação e protegendo avanço monotônico)
- **Onde:** [`causal_buffer.go#L55-L89`](../../pkg/crdt/causal_buffer.go#L55-L89)
- **Contexto:** A checagem de dependências em `CausalContext` e as linhas de entrega aparecem duas vezes em `Submit`. Além disso, na linha 84, `b.Delivered[pendingID.ActorID] = pendingID.Sequence` não verifica `if pendingID.Sequence > b.Delivered[pendingID.ActorID]` (como feito nas linhas 62–64).
- **Critério sugerido:** Extrair `isReady(op)` (ignorando também eventuais `seq == 0` em mapas crus não filtrados por `CreateVector`) e `deliver(op)` garantindo avanço monotônico de `b.Delivered`.

### `[SUGESTÃO]` Evitar `Clone()` desnecessário em duplicatas pendentes
- **Onde:** [`causal_buffer.go#L56-L59`](../../pkg/crdt/causal_buffer.go#L56-L59)
- **Contexto:** Se `op.OpID` já estiver em `b.Pending`, `b.Pending[op.OpID] = op.Clone()` sobrescreve com uma nova alocação de `Payload` e `CausalContext`.
- **Critério sugerido:** Checar `if _, exists := b.Pending[op.OpID]; !exists` antes de clonar e inserir.

### `[SUGESTÃO]` Ordem determinística na liberação em cascata
- **Onde:** [`causal_buffer.go#L72-L90`](../../pkg/crdt/causal_buffer.go#L72-L90)
- **Contexto:** Quando duas ou mais operações concorrentes ficam prontas na mesma rodada, a iteração de `map` em Go é aleatória. Embora a ordem causal continue válida, ordenar os IDs desbloqueados por `(ActorID, Sequence)` torna o *replay* determinístico para testes e auditoria. Veja [`causal_buffer_alt.go`](./causal_buffer_alt.go).

---

## 4. Comparação Lado a Lado

Consulte [`causal_buffer_alt.go`](./causal_buffer_alt.go) para comparar a versão comentada (isolada com `//go:build ignore`).

---

## 5. Perguntas de Aprofundamento DDIA

1. Em um sistema distribuído real com **partição temporária**, se a região `ap-south` perder uma única operação antiga `us:1` enquanto continua recebendo `us:2`, `us:3`, ..., o que acontece com o tamanho de `CausalBuffer.Pending` — e como o *Replicator* (loop de *anti-entropy* no Marco 4) evita que esse buffer cresça para sempre?
2. Por que `CausalBuffer` sozinho **não** resolve o crescimento indefinido de `VersionVector` e `crdt_oplog` ao longo de meses — conectando diretamente com a **Tarefa 1.5 (`Pruner` & `MatrixClock` / `stable_vv`)**?
