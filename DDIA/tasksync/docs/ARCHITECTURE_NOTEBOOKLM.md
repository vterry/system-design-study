# TaskSync — Arquitetura de Referência para Estudo DDIA (Fonte NotebookLM)

> Documento conciso e autocontido criado como fonte de contexto para o **NotebookLM**, conectando a implementação prática em Go do projeto **TaskSync** aos conceitos do livro *Designing Data-Intensive Applications* (DDIA), de Martin Kleppmann.

---

## 1. Objetivo Funcional do TaskSync

O **TaskSync** é uma plataforma B2B global de gestão de tarefas e notas colaborativas (quadros/boards, colunas, cartões, tags e threads de comentários) usada por equipes distribuídas entre América do Norte, Europa e Ásia-Pacífico.

### Requisitos Fundamentais que Moldam a Arquitetura
- **Operação Offline-First:** aplicativos mobile e desktop leem e editam tarefas localmente sem internet (ex.: durante voos) e sincronizam deltas ao reconectar.
- **Baixa Latência Global:** `p99 < 50 ms` para leituras e escritas locais em qualquer região (carga alvo: 5M DAU, 80% leituras / 20% escritas; picos de 15k escritas/s e 60k leituras/s).
- **Alta Disponibilidade Multi-Região:** tolerar queda completa de um datacenter regional ou partição de rede entre regiões sem bloquear leitura ou escrita.
- **Garantias de Consistência e Convergência:**
  - *Read-Your-Writes* (inclusive *cross-device*, ex.: celular no 4G + desktop no Wi-Fi).
  - *Monotonic Reads* (o usuário nunca enxerga o tempo "andar para trás" entre leituras).
  - *Consistent Prefix Reads* em comentários (uma resposta nunca aparece antes da pergunta, mesmo com reordenação de rede).
  - **Zero perda silenciosa de dados:** edições concorrentes não são descartadas por relógio físico (*Last Write Wins* com timestamp é proibido). Conflitos convergem automaticamente via CRDTs ou preservam *siblings* para resolução explícita na UI.

---

## 2. Mapa dos Componentes e Fluxo de Dados

A implementação segue **TDD de dentro para fora**: primeiro o núcleo matemático puro em memória (`pkg/crdt`), depois persistência local, serviços regionais e replicação multi-região.

```mermaid
flowchart LR
    subgraph Client["TaskSync Client (Offline-First — cmd/client + internal/client)"]
        UI["CLI / UI<br/>(Resolução de Siblings)"]
        LocalDB[("SQLite Local<br/>Snapshot + Outbox")]
        SyncEngine["Sync Engine<br/>(usa pkg/crdt)"]
        UI <--> LocalDB
        SyncEngine <--> LocalDB
    end

    Gateway{"Global Router / Gateway<br/>(Home Region Affinity)"}

    subgraph RegionA["Região A (Home Region)"]
        SyncServer["Sync Server<br/>(Ports & Adapters)"]
        Redis[("Redis Regional<br/>user_id -> {epoch, last_write_lsn}")]
        DBRouter{"DB Router (L7)<br/>hash(user_id) + LSN Fallback"}
        LeaderA[("PG Leader A")]
        FollowerA1[("PG Follower A1")]
        FollowerA2[("PG Follower A2")]
        ReplicatorA["Replicator + Pruner A<br/>(pkg/crdt CausalBuffer)"]

        SyncServer <--> Redis
        SyncServer <--> DBRouter
        DBRouter -->|"Writes + Fallback Read"| LeaderA
        DBRouter -->|"Reads: hash(user_id)"| FollowerA1
        DBRouter -.->|"Reads: hash(user_id)"| FollowerA2
        LeaderA -.->|"Async WAL"| FollowerA1
        LeaderA -.->|"Async WAL"| FollowerA2
        LeaderA <--> ReplicatorA
    end

    subgraph RegionB["Região B / N (Outras Regiões)"]
        ReplicatorB["Replicator + Pruner N"]
        LeaderB[("PG Leader N")]
        ReplicatorB <--> LeaderB
    end

    SyncEngine <-->|"ConnectRPC / Protobuf<br/>(Deltas + CausalContext)"| Gateway
    Gateway <--> SyncServer
    ReplicatorA <==>|"All-to-All Async Sync<br/>+ RegionVector ACKs"| ReplicatorB
```

### Como os Dados Fluem
1. **Escrita Local (Offline-First):** o `Client` aplica a operação no estado local via `pkg/crdt` (gerando um `Dot{ActorID, Sequence}` e anexando o `CausalContext`), salva o snapshot e grava o delta na tabela `outbox_ops` do SQLite na mesma transação. O usuário vê sua escrita imediatamente (*Read-Your-Writes* local).
2. **Push de Deltas para a Home Region:** quando online, o `SyncEngine` envia os deltas ao `Global Router`, que direciona todas as requisições do `user_id` para a sua **Home Region** (garantindo afinidade *cross-device*). O `Sync Server` persiste os deltas no `Leader` regional via `DB Router`, obtém o LSN real do WAL (`pg_current_wal_lsn()`) junto com a `leader_epoch` (`timeline_id`) e salva `user_id -> {epoch, last_write_lsn}` no Redis regional.
3. **Leitura Consistente (Pull / GetBoard):** o `Sync Server` consulta o `{epoch, last_write_lsn}` do usuário no Redis e envia a leitura ao `DB Router`. O `DB Router` escolhe sempre o mesmo `Follower` via `hash(user_id)` (**Monotonic Reads**) e compara `follower_lsn >= last_write_lsn` na mesma `epoch`. Se o `Follower` estiver atrasado, faz **fallback transparente para o Leader** (**Cross-Device Read-Your-Writes**).
4. **Replicação Inter-Regional (All-to-All):** o `Replicator` lê o `crdt_oplog` do `Leader` local e envia lotes assincronamente para os líderes das outras regiões. Ao receber deltas remotos, o receptor passa as operações pelo `CausalBuffer` (`pkg/crdt`), retendo qualquer operação cujas dependências causais ainda não chegaram (*write overtaking*), e aplica o merge idempotente no `Leader` local.
5. **Estabilidade Causal e Pruning:** as regiões trocam `RegionVector` ACKs (*Matrix Clock* de cardinalidade igual ao número de regiões). O mínimo por coluna define o `stable_vv`, permitindo compactar snapshots, podar o `crdt_oplog`/tombstones e evictar dispositivos inativos com segurança usando `epoch` + *Full Snapshot Resync*.

---

## 3. Mapeamento: Componentes do TaskSync ↔ Conceitos do DDIA

| Componente / Módulo (`tasksync`) | Papel no Sistema | Capítulo e Conceitos do DDIA |
| :--- | :--- | :--- |
| **`pkg/crdt` — `Dot` & `VersionVector`** *(concluído e revisado)* | Rastreamento de causalidade (`BEFORE`, `AFTER`, `EQUAL`, `CONCURRENT`) sem relógios físicos; detecção de operações concorrentes. | **Cap. 5 (Replication):** *Detecting Concurrent Writes*, relação *happens-before* vs. concorrência, *Version Vectors* e *Causal Context*. **Cap. 8 (The Trouble with Distributed Systems):** por que relógios físicos sofrem *clock skew* e não servem para ordenar eventos. |
| **`pkg/crdt` — `MVRegister[T]`** *(em andamento — TDD RED)* | Armazena título/descrição de cards preservando valores concorrentes como *siblings* até resolução explícita com contexto causal superior. | **Cap. 5 (Replication):** *Handling Write Conflicts*, *Convergent Conflict Resolution*, preservação de *siblings* (em contraste com *Last Write Wins* destrutivo). |
| **`pkg/crdt` — `ORSet[T]`** *(planejado)* | Gerencia tags/etiquetas com semântica *Add-Wins* (cada adição recebe um `Dot` único; remoção apaga apenas *dots* observados). | **Cap. 5 (Replication):** *Automatic Conflict Resolution* — **CRDTs** (*Conflict-Free Replicated Data Types*), comutatividade, associatividade e idempotência. |
| **`pkg/crdt` — `CausalBuffer` (`OperationEnvelope`)** *(planejado)* | Buffer de entrega causal que retém eventos recebidos fora de ordem (ex.: resposta antes da pergunta) até que `local_vv` domine `CausalContext`. | **Cap. 5 (Replication):** *Consistent Prefix Reads* e *Multi-Leader Replication Topologies* (problema de *write overtaking* na topologia *All-to-All*). |
| **`pkg/crdt` — `Pruner` & `MatrixClock` (`stable_vv`)** *(planejado)* | Compactação de `crdt_oplog`, remoção de tombstones e *eviction* de dispositivos inativos usando *epoch* + *Full Snapshot Resync*. | **Cap. 5 (Replication):** custo de crescimento de metadados em *Version Vectors* e tombstones; **Cap. 3 (Storage and Retrieval):** compactação de logs *append-only* e snapshots. |
| **`cmd/client` + `internal/client`** *(planejado)* | App CLI Offline-First com SQLite local, *Outbox Pattern* transacional, `SyncEngine` e resolução de *siblings*. | **Cap. 5 (Replication):** *Clients with Offline Operation* (cada dispositivo offline atua como um líder desconectado — caso extremo de *Multi-Leader*, não *Leaderless*). |
| **`proto/` + ConnectRPC (Protobuf)** *(planejado)* | Contratos binários versionados para troca de deltas CRDT e replicação inter-regional. | **Cap. 4 (Encoding and Evolution):** *Protocol Buffers*, *forward* e *backward compatibility* na evolução de schemas em sistemas distribuídos. |
| **`cmd/global-router` + `internal/gateway`** *(planejado)* | Proxy L7 com roteamento por *User Home Region Affinity*, health-check e *Circuit Breaker* em falha regional. | **Cap. 5 (Replication):** *Cross-Device Read-Your-Writes* (evitando que GeoDNS puro envie celular e desktop para regiões diferentes) e tolerância à queda de datacenter. |
| **`cmd/sync-server` + Redis `MetadataStore`** *(planejado)* | Orquestração Hexagonal de Push/Pull e armazenamento regional de `user_id -> {leader_epoch, last_write_lsn}`. | **Cap. 5 (Replication):** *Problems with Replication Lag* — *Reading Your Own Writes* baseado em posição de log (LSN do líder regional). |
| **`cmd/db-router` + `internal/dbrouter`** *(planejado)* | Roteamento L7 entre PG Leader e Followers via `hash(user_id)`, monitoramento de `pg_last_wal_replay_lsn()` / `timeline_id` e fallback para Leader. | **Cap. 5 (Replication):** *Leader-Based Async Replication*, *Monotonic Reads*, *Read-Your-Writes* e *Handling Node Outages* (*failover*, mudança de timeline/epoch, mitigação de *split-brain*). |
| **`cmd/replicator` + `internal/replicator`** *(planejado)* | Replicação assíncrona *All-to-All* entre líderes regionais via log-tailing de `crdt_oplog` + loop de *anti-entropy* e *pruning*. | **Cap. 5 (Replication):** *Multi-Leader Replication* (topologia *All-to-All*), *Replication Lag* inter-regional e convergência eventual com *bounded staleness* (`< 2s` em rede normal). |
| **`deploy/k8s` + `test/e2e` (kind, CNPG, Toxiproxy)** *(planejado)* | Cluster multi-região local com PostgreSQL streaming replication assíncrono (`synchronous_commit: "off"`) e injeção de falhas/latência. | **Cap. 5 & Cap. 8:** validação empírica de *replication lag*, *write overtaking*, partição de rede e *failover* automático sob condições reais de rede não confiável. |
| **Evolução Futura** *(backlog)* | Divisão de boards/dados em partições independentes em larga escala. | **Cap. 6 (Partitioning):** *sharding*, mitigação de *hot spots*, índices secundários locais vs. globais e rebalanceamento de partições. |

---

## 4. Invariantes Arquiteturais Críticos (Resumo para Estudo)

1. **Zero LWW por relógio físico:** nunca usar `time.Now()` para decidir qual escrita vence. Causalidade vem exclusivamente de `VersionVector` + `Dot`.
2. **Offline-First ≠ Leaderless:** clientes com banco local formam uma topologia *Multi-Leader* assíncrona (sem quórum $w + r > n$ na escrita local).
3. **LSN é local ao Líder Regional:** o Redis guarda `{leader_epoch, last_write_lsn}` com escopo estritamente regional; em *failover* (mudança de `timeline_id`), o cache deve ser invalidado para evitar comparações de LSN de timelines distintas.
4. **Functional Core puro em `pkg/crdt`:** toda matemática de convergência é determinística e verificada via *property-based testing* (`rapid`) para **comutatividade**, **associatividade** e **idempotência**.

---

## 5. Estado Atual da Implementação no Repositório

- **Concluído:** Arquitetura e guia TDD (`README.md`, `GUIDE.md`) + `VersionVector` e `Dot` em `pkg/crdt/version_vector.go` (incluindo testes unitários, propriedades `rapid` e revisão de Principal Engineer em `reviews/01-01-version-vector/`).
- **Em andamento (TDD RED):** `MVRegister[T]` em `pkg/crdt/mv_register.go` (`Set`, `Values` e `Clone` implementados; contrato de `Merge` com `panic("not implemented")` e suíte completa de testes concorrentes + `rapid` pronta em `pkg/crdt/mv_register_test.go`).
- **Próxima etapa imediata:** implementar `MVRegister[T].Merge` para fechar a Tarefa 1.2, revisar no Modo 3 e avançar para `ORSet[T]`, `CausalBuffer` e `Pruner` no Marco 1 (`pkg/crdt`).
