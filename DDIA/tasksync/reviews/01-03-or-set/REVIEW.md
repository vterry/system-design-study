# Revisão Principal Engineer — Tarefa 1.3: `ORSet[T]` (`pkg/crdt`)

- **Escopo analisado:** [`pkg/crdt/or_set.go`](../../pkg/crdt/or_set.go) e [`pkg/crdt/or_set_test.go`](../../pkg/crdt/or_set_test.go)
- **Referência alternativa lado a lado:** [`or_set_alt.go`](./or_set_alt.go) (isolada com `//go:build ignore`)
- **Veredito:** `APROVADO`

---

## 1. Evidências de Execução

Comandos executados a partir de `DDIA/tasksync/`:

- `go vet ./...` → **PASS** (exit code `0`, sem avisos).
- `go test -race -v ./...` → **PASS** (`ok tasksync/pkg/crdt` — todos os subtestes de `TestORSet` + `[rapid] OK, passed 100 tests`, `TestMVRegister` + `[rapid] OK, passed 100 tests`, `TestVersionVector` + `[rapid] OK, passed 100 tests`).

---

## 2. Pontos Positivos

1. **Functional Core puro e rigor DDIA Cap. 5:** zero I/O, zero `time.Now()`, zero *tombstones* infinitos e zero LWW por relógio físico — usa o `VersionVector` como contexto causal (modelo *ORSWOT*).
2. **Semântica *Add-Wins* exata:** `Add` gera um `Dot` único via `VersionVector.Increment`, `Remove` apaga apenas os `Dot`s observados localmente sem deixar mapas vazios, e `Merge` preserva qualquer `Dot` ainda ativo nos dois lados ou não observado pelo `VersionVector` oposto.
3. **Zero mapas auxiliares desnecessários no `Merge`:** aproveita o lookup $O(1)$ direto em `map[T]map[Dot]struct{}` com idioma `"comma ok"`, inicializando mapas internos somente quando um `Dot` sobrevive.
4. **Isolamento profundo:** `Clone` usa `maps.Clone` em cada mapa interno de `Dot`s além de clonar o `VersionVector`, e `Merge` constrói um novo mapa sem compartilhar referências com os operandos.
5. **TDD + Property-Based Testing (`rapid`):** cobre *Add-Wins* concorrente, remoção não observada, propagação de remoção observada, *remove* seguido de *re-add*, idempotência, conjunto vazio, isolamento e provas algébricas (comutatividade, associatividade e idempotência) com `-race`.

---

## 3. Achados da Revisão

### `[SUGESTÃO]` Simplificação booleana em `Contains`
- **Onde:** [`or_set.go#L49-L54`](../../pkg/crdt/or_set.go#L49-L54)
- **Contexto:** Em Go, `len(nil) == 0`, então a dupla consulta `_, ok := s.Elements[elem]; ok && len(s.Elements[elem]) > 0` seguida de `if/return true/return false` é redundante.
- **Critério sugerido:** Simplificar para `return len(s.Elements[elem]) > 0`.

### `[SUGESTÃO]` Ignorar mapas internos vazios e clareza de nome em `Clone`
- **Onde:** [`or_set.go#L66-L75`](../../pkg/crdt/or_set.go#L66-L75)
- **Contexto:** A variável do mapa clonado se chama `values` (mesmo nome do slice em `Values()`), e se `s.Elements` contiver um mapa interno vazio vindo de desserialização, `maps.Clone` o propagaria para o clone.
- **Critério sugerido:** Renomear para `cloned` e pular entradas com `if len(dots) == 0 { continue }`.

### `[SUGESTÃO]` Alocação inicial em `NewORSet` e helper `addDot` em `Add`/`Merge`
- **Onde:** [`or_set.go#L16-L22`](../../pkg/crdt/or_set.go#L16-L22) e [`or_set.go#L77-L105`](../../pkg/crdt/or_set.go#L77-L105)
- **Contexto:** `NewORSet` aloca `initVector := make(map[ActorID]uint64)` apenas para passar para `CreateVector`, e o trecho de inicialização preguiçosa de `merged[elem]` se repete em `Add` e nos dois loops de `Merge`.
- **Critério sugerido:** Usar `CreateVector(nil)` em `NewORSet` (alinhado com `NewMVRegister`), pré-alocar `merged` com `max(len(s.Elements), len(other.Elements))` e extrair um helper `addDot`. Veja [`or_set_alt.go`](./or_set_alt.go).

---

## 4. Comparação Lado a Lado

Consulte [`or_set_alt.go`](./or_set_alt.go) para comparar a versão comentada (isolada com `//go:build ignore`).

---

## 5. Perguntas de Aprofundamento DDIA

1. Por que esse `ORSet[T]` dispensa um mapa separado de *tombstones* (ao contrário de um *OR-Set* clássico) — e qual **custo** ainda cresce ao longo do tempo se centenas de dispositivos móveis antigos escreverem em um mesmo *board* (motivando o `Pruner` da Tarefa 1.5)?
2. No `TaskSync`, se uma réplica **A** estiver offline, receber um comentário `Resposta B` que depende da `Pergunta A`, antes de receber `Pergunta A` (problema de *write overtaking* inter-regional), por que `ORSet[T]` sozinho **não** resolve essa ordenação causal de exibição (motivando o `CausalBuffer` da Tarefa 1.4)?
