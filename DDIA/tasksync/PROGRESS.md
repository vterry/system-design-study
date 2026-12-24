# PROGRESS.md — Acompanhamento de Evolução (`tasksync`)

## 1. Status Atual

O módulo Go `tasksync` (`go 1.25.5`, dependências `stretchr/testify` e `pgregory.net/rapid`) está no **Marco 1 (`pkg/crdt`)** — construção do núcleo matemático puro de CRDTs e causalidade, sem I/O e sem dependência de relógio físico.

### O que já foi construído
- **Arquitetura e Planejamento (DDIA Cap. 5):**
  - Especificação funcional, requisitos não funcionais, diagrama multi-região e análise de *trade-offs* em [`README.md`](./README.md).
  - Guia técnico de implementação Go + TDD + Kubernetes local em [`GUIDE.md`](./GUIDE.md).
- **Núcleo de Causalidade (`pkg/crdt/version_vector.go` e `version_vector_test.go`):**
  - Contratos implementados: `Order` (`EQUAL`, `BEFORE`, `AFTER`, `CONCURRENT`), `ActorID`, `Dot{ActorID, Sequence}` e `VersionVector`.
  - Operações implementadas e testadas: `CreateVector` (filtrando zeros e isolando o mapa), `Clone`, `Increment` (retornando `Dot` e validando mapa `nil`), `Contains`, `Merge` (máximo por ator sem mutação colateral) e `Compare`.
  - Cobertura de testes unitários (*table-driven* para `Contains` e `Compare`) e *property-based testing* com `rapid` provando comutatividade, associatividade e idempotência de `VersionVector.Merge`.
  - Revisão de Principal Engineer e referência alternativa lado a lado registradas em [`reviews/01-01-version-vector/`](./reviews/01-01-version-vector/REVIEW.md) (aguardando OK explícito para fechamento em [`GUIDE.md`](./GUIDE.md)).
- **Multi-Value Register (`pkg/crdt/mv_register.go` e `mv_register_test.go`):**
  - Contratos e métodos implementados e testados: `Sibling[T]{Value, Dot}`, `MVRegister[T]{Entries, VersionVector}`, `NewMVRegister[T]`, `Set`, `Values`, `Clone` e `Merge`.
  - Cobertura de testes *table-driven* (concorrência com preservação de *siblings*, dominância causal, colapso pós-resolução, idempotência, registro vazio e isolamento de memória) e propriedades algébricas com `rapid` aprovadas com `-race`.
  - Revisão de Principal Engineer (`APROVADO`) e alternativa lado a lado registradas em [`reviews/01-02-mv-register/`](./reviews/01-02-mv-register/REVIEW.md).
- **Observed-Remove Set (`pkg/crdt/or_set.go` e `or_set_test.go`):**
  - Contratos e métodos implementados e testados: `ORSet[T]{Elements, VersionVector}`, `NewORSet[T]`, `Add`, `Remove`, `Contains`, `Values`, `Clone` e `Merge`.
  - Cobertura de testes *table-driven* (*Add-Wins* concorrente, remoção observada vs. não observada, *remove* seguido de *re-add*, idempotência, conjunto vazio, isolamento profundo de mapas) e propriedades algébricas com `rapid` aprovadas com `-race`.
  - Revisão de Principal Engineer (`APROVADO`) e alternativa lado a lado registradas em [`reviews/01-03-or-set/`](./reviews/01-03-or-set/REVIEW.md).
- **Causal Buffer (`pkg/crdt/causal_buffer.go` e `causal_buffer_test.go`):**
  - Contratos e métodos implementados e testados: `OperationEnvelope` (`Clone`), `CausalBuffer` (`NewCausalBuffer`, `Submit`, `PendingCount`, `PendingOps`).
  - Cobertura de testes *table-driven* (*write overtaking*, cascata multi-salto, concorrência, duplicatas entregues/pendentes, `Dot` inválido e isolamento de memória) e prova via `rapid` de *liveness*, entrega única e *Consistent Prefix Reads* aprovadas com `-race`.
  - Revisão de Principal Engineer (`APROVADO`) e alternativa lado a lado registradas em [`reviews/01-04-causal-buffer/`](./reviews/01-04-causal-buffer/REVIEW.md).

---

## 2. Roadmap / Backlog Macro

Legenda: `[x]` Concluído | `[~]` Em andamento | `[ ]` Pendente

### Fase 0 — Fundação Arquitetural & Governança
- [x] **0.1** Levantamento de requisitos, arquitetura Multi-Leader + Offline-First + CRDT e revisão DDIA Cap. 5 ([`README.md`](./README.md))
- [x] **0.2** Plano técnico Go + TDD + Infraestrutura local ([`GUIDE.md`](./GUIDE.md))
- [x] **0.3** Estrutura de estudo e governança (`.agents/skills/`, `PROGRESS.md`, `docs/ARCHITECTURE_NOTEBOOKLM.md`, `reviews/`)

### Marco 1 — `pkg/crdt` (Functional Core Puro: Causalidade & CRDTs)
- [x] **1.1** `Dot` & `VersionVector` (`CreateVector`, `Clone`, `Increment`, `Contains`, `Merge`, `Compare` + testes `rapid` + review em `reviews/01-01-version-vector/`)
- [x] **1.2** `MVRegister[T]` — preservação de *siblings* concorrentes e resolução causal (`Set`, `Values`, `Clone`, `Merge` + testes concorrentes e `rapid` + review em `reviews/01-02-mv-register/`)
- [x] **1.3** `ORSet[T]` — *Observed-Remove / Add-Wins Set* para tags/etiquetas de cards (`Add`, `Remove`, `Contains`, `Values`, `Clone`, `Merge` + testes *Add-Wins* e `rapid` + review em `reviews/01-03-or-set/`)
- [x] **1.4** `OperationEnvelope` & `CausalBuffer` — retenção e liberação em cascata para *Consistent Prefix Reads* (proteção contra *write overtaking* + testes `rapid` + review em `reviews/01-04-causal-buffer/`)
- [ ] **1.5** `Pruner` & `MatrixClock` (`stable_vv`) — estabilidade causal inter-regional, compactação de oplog/tombstones e *actor eviction* com `epoch`

### Marco 2 — Cliente Offline-First (`cmd/client` + `internal/client`)
- [ ] **2.1** Persistência local em SQLite sem CGO (`modernc.org/sqlite`) + *Outbox Pattern* transacional
- [ ] **2.2** `SyncEngine` (Push/Pull de deltas via `pkg/crdt`) e testes com 2 dispositivos offline via servidor fake
- [ ] **2.3** CLI (`cobra`) para manipulação de cards, simulação `--offline`/`--online` e resolução de *siblings*

### Marco 3 — Região Única Local (`sync-server` + `db-router`)
- [ ] **3.1** Contratos Protobuf + ConnectRPC (`proto/tasksync/v1/sync.proto`)
- [ ] **3.2** `DB Router` (`internal/dbrouter`) — parser/comparador numérico de LSN real, `hash(user_id)` (*Monotonic Reads*) e fallback transparente para Leader
- [ ] **3.3** `Sync Server` (`internal/syncserver`) — Arquitetura Hexagonal + Redis `MetadataStore` (`user_id -> {leader_epoch, last_write_lsn}`)
- [ ] **3.4** Testes de integração com `testcontainers-go` + `toxiproxy` (1 PG Leader + 2 Followers + lag injetado validando *Read-Your-Writes*)

### Marco 4 — Multi-Região (`global-router` + `replicator`)
- [ ] **4.1** `Global Router` (`internal/gateway`) — roteamento L7 por *User Home Region Affinity*, health-check e *Circuit Breaker*
- [ ] **4.2** `Replicator` *All-to-All* (`internal/replicator` + `proto/tasksync/v1/replication.proto`) — log-tailing, recepção com `CausalBuffer` e loop de *Pruning* via `stable_vv`
- [ ] **4.3** Testes multi-região com Toxiproxy — partição de rede, convergência `< 2s` e *Consistent Prefix Reads* sob *write overtaking* (3 regiões)

### Marco 5 — Cloud Local no Kubernetes & Experimentos E2E (`deploy/k8s` + `test/e2e`)
- [ ] **5.1** Cluster multi-região no `kind` + `CloudNativePG` (1 Leader + 2 Followers com `synchronous_commit: "off"`) + Redis + Toxiproxy
- [ ] **5.2** Observabilidade (`log/slog`, métricas Prometheus e dashboards Grafana)
- [ ] **5.3** Bateria dos 5 experimentos práticos DDIA em `test/e2e/` (incluindo *Failover Regional* sem *split-brain* e invalidação de LSN no Redis)

### Evolução Futura (Próximos Capítulos do DDIA)
- [ ] **6.0** Evolução arquitetural para o **Capítulo 6 (Particionamento)** — *sharding*, mitigação de *hot spots*, índices secundários (locais vs. globais) e rebalanceamento

---

## 3. Tarefa Ativa

**Tarefa 1.5 — `Pruner` & `MatrixClock` (`stable_vv`) — encerramento do Marco 1 (`pkg/crdt`)**

- **Próximo passo imediato:**
  1. Acionar `/tdd-scaffold` para decompor o problema e criar os contratos iniciais (`panic("not implemented")`) em `pkg/crdt/pruner.go` e a suíte TDD RED em `pkg/crdt/pruner_test.go`.
  2. Gerar ou assistir ao *Video Overview* no NotebookLM usando o prompt estruturado da Tarefa 1.5.

---

## 4. Diário de Aprendizados (Go & DDIA)

> *Registre aqui, ao final de cada revisão (Modo 3), padrões idiomáticos de Go, erros recorrentes evitados e insights práticos de DDIA.*

### Padrões e Armadilhas de Go
- **Asserções dentro de `rapid.Check`:** dentro de `rapid.Check(t, func(r *rapid.T) { ... })`, passe sempre `r` (e não o `t` externo) para `assert.*`/`require.*`; usar `t` impede o `rapid` de detectar falhas e fazer *shrinking* do contraexemplo.
- **Parâmetro de subtestes `t.Run`:** nomeie sempre `func(t *testing.T)` (nunca `func(*testing.T)`), garantindo que falhas de asserção sejam atribuídas ao subteste específico e não ao teste pai.
- **Encadeamento com *pointer receiver*:** métodos com receptor ponteiro `(m *MVRegister[T])` que retornam valor `MVRegister[T]` não podem ser encadeados (`a.Merge(b).Merge(c)` não compila porque o retorno temporário não é endereçável); armazene em variável intermediária (`ab := a.Merge(b); ab.Merge(c)`).
- **Conjuntos idiomáticos (`Set`) e tipos `comparable`:** um *Set* em Go usa `map[Chave]struct{}` e atribui o literal `struct{}{}` (0 bytes). Só structs com todos os campos `comparable` (`Dot`) podem ser chaves de `map` — `Sibling[T]` com `T any` não pode. Pré-alocar mapas/slices com `make(..., len)` e checar `seen` nos dois loops evita alocações e duplicatas em dados desserializados.
- **Mapas aninhados e slices filtrados:** ao criar um slice para filtrar um mapa, use `make([]T, 0, len(m))` + `append` (nunca `make([]T, len(m))`). Em `map[K]map[SubK]struct{}`, inicialize o mapa interno antes da escrita e faça `maps.Clone` em cada nível interno no `Clone()`; para consultar pertinência, use `_, ok := nested[k1][k2]` (seguro mesmo se `nested[k1]` for `nil`).
- **Tipos de valor vs. referência em `Clone()` e loops em cascata:** `bytes.Clone` isola slices `[]byte` (preservando `nil`). Em loops de desbloqueio em cascata (`for { progressed := false; ... }`), valide **todas** as dependências antes de liberar (flag `canDeliver` / helper `isReady`), e aplique o bloco `if canDeliver` sempre **fora** do loop de dependências.

### Invariantes e Insights de DDIA
- **Igualdade estrutural vs. causal em `VersionVector`:** filtrar contadores `0` na construção (`CreateVector`) faz com que `maps.Equal(v1, v2)` coincida com a equivalência causal `v1.Compare(v2) == EQUAL`.
- **Guarda de `Sequence == 0` no `Dot`:** proteger `VersionVector.Contains(dot)` para retornar `false` quando `dot.Sequence == 0` evita que um `Dot{}` não inicializado seja tratado falsamente como já observado.
- **Regra simétrica do `MVRegister.Merge`:** um `Sibling` sobrevive se ainda está ativo nas `Entries` do lado oposto **ou** se seu `Dot` ainda não está contido no `VersionVector` oposto; se está no `VersionVector` oposto mas ausente das `Entries` opostas, foi sobrescrito causalmente e é descartado. Uma chamada subsequente de `Set` após `Merge` gera um novo `Dot` sob o `VersionVector` unido, colapsando os *siblings* anteriores em toda a topologia.
- **OR-Set sem *tombstones* infinitos (*ORSWOT*):** `Remove` apaga a chave de `Elements` sem criar *tombstone* nem deixar mapa vazio; o `VersionVector` retém os `Dot`s observados, garantindo propagação de remoções e semântica *Add-Wins* no `Merge` (cada adição concorrente nasce com um `Dot` novo não observado pela remoção).
- **Consistent Prefix Reads com `CausalBuffer`:** uma operação só é entregue quando `Delivered` domina **todo** o seu `CausalContext` (nunca olhando apenas `OpID`); liberar pendentes em cascata garante ordem causal válida mesmo sob *write overtaking* e duplicatas na rede.
