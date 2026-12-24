# Guia de Implementação — TaskSync (Go + TDD + Kubernetes Local)

Este guia operacionaliza a implementação prática da arquitetura definida em [`README.md`](./README.md) *(nota: no repositório o estudo está catalogado no **Capítulo 5 — Replication** do livro DDIA, enquanto a definição de contratos binários com Protobuf também exercita conceitos do **Capítulo 4 — Encoding and Evolution**)*.

> [!IMPORTANT]
> **Regra de ouro (TDD de dentro para fora):** Nunca comece criando arquivos YAML de infraestrutura ou subindo servidores HTTP antes de ter o núcleo matemático validado. Construa primeiro o motor CRDT puro em memória (`pkg/crdt`) guiado por testes, depois a persistência local/regional, depois os serviços de rede e só por último a topologia Kubernetes multi-região.
> Em toda e qualquer etapa, **TDD é obrigatório**.

---

## 1. Recomendação de Ferramentas e Bibliotecas Go

### Core & Toolchain
- **Go 1.23+** com um único `go.mod` na raiz do projeto (evita atrito de versionamento entre módulos locais enquanto a arquitetura evolui, permitindo compartilhar `pkg/crdt` diretamente entre Client, Sync Server e Replicator).
- **`go-task/task`** (`Taskfile.yml`) ou **`Makefile`**: padroniza comandos recorrentes do ciclo TDD e infra (`task test`, `task test:int`, `task up:k8s`, `task chaos:lag`).
- **`golangci-lint`**: verificação estática, detecção de erros ignorados, vazamentos de contexto e goroutines.
- **`buf` + Protocol Buffers**: define o contrato binário dos deltas CRDT e RPCs entre Client, Gateway, Sync Server e Replicator, com suporte nativo à evolução de schema (compatibilidade *forward/backward*).

### Bibliotecas por Responsabilidade

| Categoria | Biblioteca Recomendada | Por que usar no TaskSync |
| :--- | :--- | :--- |
| **RPC / APIs** | `connectrpc.com/connect` | Gera servidores e clientes que falam gRPC, gRPC-Web e HTTP/JSON a partir do mesmo `.proto` usando `net/http` padrão do Go (simplifica o roteamento L7 no Global Router). |
| **PostgreSQL** | `github.com/jackc/pgx/v5` (`pgxpool`) | Driver nativo de alta performance; permite consultar `pg_current_wal_lsn()` e `pg_last_wal_replay_lsn()` reais para validar *Read-Your-Writes* e *Monotonic Reads*. |
| **SQLite (Client)** | `modernc.org/sqlite` | SQLite 100% em Go (**sem CGO**). Compila rápido em qualquer sistema e roda `:memory:` nos testes TDD do Sync Engine. |
| **Metadata Store** | `github.com/redis/go-redis/v9` | Armazena `user_id -> {leader_epoch, last_write_lsn}` por região com TTL e suporte a invalidação em cenários de failover. |
| **Migrations** | `github.com/pressly/goose/v3` | Migrations SQL simples e versionadas tanto para PostgreSQL quanto para SQLite. |
| **Hashing / IDs** | `github.com/cespare/xxhash/v2` + `github.com/google/uuid` | `xxhash` para roteamento determinístico `hash(user_id)` nos Followers; `UUIDv7` apenas como chave técnica e ordenação de índice B-tree (**nunca** para desempate de conflitos). |
| **Concorrência** | `golang.org/x/sync/errgroup` | Gerenciamento seguro de workers de sincronização, replicação e *graceful shutdown* via `context.Context`. |
| **CLI / TUI (Client)** | `github.com/spf13/cobra` | Permite criar um cliente CLI scriptável (`tasksync card edit ...`, `tasksync sync`, `tasksync conflicts resolve`) ideal para simular 2+ dispositivos offline em testes automatizados. |
| **Observabilidade** | `log/slog` (stdlib) + `github.com/prometheus/client_golang` | Essencial para medir latência `p99`, `replication_lag_bytes`, `leader_fallback_total` e `siblings_created_total`. |

### Stack Obrigatória de Testes (TDD)
- **`testing` + `github.com/stretchr/testify`** (`require` / `assert`): base para testes unitários e *table-driven tests*.
- **`pgregory.net/rapid` (Property-Based Testing)**: **indispensável para CRDTs**. Gera centenas de sequências aleatórias de edições concorrentes e entregas fora de ordem para provar matematicamente comutatividade, associatividade e idempotência.
- **`github.com/testcontainers/testcontainers-go`**: sobe instâncias reais e descartáveis de PostgreSQL, Redis e Toxiproxy direto dentro do `go test`.
- **`github.com/Shopify/toxiproxy/v2/client`**: injeta latência artificial, *jitter* e queda de conexão TCP nos testes de integração para simular *replication lag* e *write overtaking*.
- **Regra fixa de execução:** rodar sempre com detector de corrida habilitado:
  ```bash
  go test -race ./...
  ```

---

## 2. Modelo de Dados: CRDT + Version Vectors + Pruning

### 2.1. O Problema da Cardinalidade do Version Vector
Conforme discutido em [`README.md`](./README.md), o sistema precisa atender milhões de usuários sem que o tamanho dos metadados cresça indefinidamente.

- **Regra de escopo:** nunca mantenha um único Version Vector global com todos os dispositivos do sistema.
- **Solução em dois níveis:**
  1. **Escopo por Board (ou Tarefa):** o `VersionVector` do recurso contém apenas os `actor_id` (dispositivos ou líderes regionais) que **efetivamente escreveram** naquele board ativo.
  2. **Replicação inter-regional:** os líderes regionais trocam um **Region Vector** com cardinalidade fixa igual ao número de regiões (`us-east`, `eu-west`, `ap-south`), usado para controle de *anti-entropy* e *pruning*.

### 2.2. Primitivas Base em Go (`Dot` e `VersionVector`)

Cada escrita gera um evento único chamado **`Dot`** (`ActorID`, `Seq`), acompanhado do **`CausalContext`** (o `VersionVector` que o autor já conhecia no momento da escrita):

```go
package crdt

type ActorID string

type Dot struct {
	Actor ActorID `json:"actor"`
	Seq   uint64  `json:"seq"`
}

// VersionVector mapeia ActorID -> maior sequência observada de forma contígua.
type VersionVector map[ActorID]uint64

type Ordering int

const (
	Equal Ordering = iota
	Before      // v1 happens-before v2
	After       // v2 happens-before v1
	Concurrent  // conflito real: nem v1 <= v2 nem v2 <= v1
)
```

Operações obrigatórias do `VersionVector`:
- `Increment(actor ActorID) Dot`: incrementa o contador local e retorna o novo `Dot`.
- `Contains(d Dot) bool`: verifica se `vv[d.Actor] >= d.Seq`.
- `Compare(other VersionVector) Ordering`: detecta causalidade (`Before`/`After`) vs. concorrência (`Concurrent`) **sem usar relógio físico**.
- `Merge(other VersionVector)`: máximo ponto a ponto (`max(v1[k], v2[k])`).

### 2.3. Escolha do Tipo de CRDT por Campo do TaskSync

Adote **Delta/Op-based CRDT com idempotência por `Dot`**, alinhado ao fluxo de *CRDT Log Sync* da arquitetura:

| Recurso do TaskSync | Estrutura CRDT | Comportamento em Escrita Concorrente |
| :--- | :--- | :--- |
| **Descrição / Título do Card** | **MV-Register (Multi-Value Register)** | Se `op1` e `op2` forem concorrentes, **ambos viram `Siblings`**. Nenhuma edição é perdida; a UI exibe os conflitos e uma escrita de resolução com `CausalContext` superior colapsa os siblings de volta para 1 valor. |
| **Tags / Etiquetas do Card** | **OR-Set (Observed-Remove / Add-Wins Set)** | Cada adição recebe um `Dot` único. Uma remoção remove apenas os `Dots` observados. Se Alice adiciona `"urgent"` offline enquanto Bob remove `"urgent"`, o *add* vence de forma determinística. |
| **Coluna do Card (To Do → Done)** | **MV-Register** (ou **LWW com Lamport Clock + ActorID**) | Para fidelidade total ao DDIA sem perda silenciosa, use **MV-Register** com resolução assistida na UI (ou LWW usando **Lamport Clock + tie-breaker determinístico por ActorID**, jamais timestamp físico). |
| **Threads de Comentários** | **G-Set + Causal Delivery Buffer** | Cada comentário carrega `ParentDot` e `CausalDeps` (`VersionVector`). Um nó **só materializa/exibe** o comentário quando `local_vv` domina `CausalDeps` — garante **Consistent Prefix Reads** mesmo com *write overtaking* entre regiões. |

```go
type Sibling[T any] struct {
	Value T   `json:"value"`
	Dot   Dot `json:"dot"`
}

// MVRegister preserva múltiplos valores concorrentes até resolução explícita.
type MVRegister[T any] struct {
	Entries []Sibling[T] `json:"entries"`
}

// ORSet mapeia valor -> conjunto de Dots ativos que justificam sua presença.
type ORSet[T comparable] struct {
	Elements map[T]map[Dot]struct{} `json:"elements"`
}

// OperationEnvelope é a unidade trafegada no Sync Engine e entre Líderes Regionais.
type OperationEnvelope struct {
	OpID          Dot           `json:"op_id"`
	BoardID       string        `json:"board_id"`
	EntityID      string        `json:"entity_id"`
	OpType        string        `json:"op_type"` // "card.set_desc", "card.add_tag", "comment.add", etc.
	Payload       []byte        `json:"payload"`
	CausalContext VersionVector `json:"causal_context"` // Dependências causais (happens-before)
}
```

### 2.4. Modelo de Persistência (PostgreSQL e SQLite)
Mantenha o mesmo modelo lógico no cliente local (SQLite) e no servidor regional (PostgreSQL):
1. **`crdt_oplog`** (*append-only*, idempotente): `PRIMARY KEY (board_id, actor_id, seq)`, colunas `entity_id`, `op_type`, `payload`, `causal_context`, `created_at`.
2. **`card_snapshots` / `board_state`**: estado CRDT materializado (`mv_register` com siblings, `or_set`, `current_vv`) para leituras `< 50 ms` sem precisar reexecutar todo o log.
3. **`causal_pending_ops`**: buffer para operações recebidas fora de ordem (ex.: resposta chegou antes da pergunta em outra região). Sempre que uma operação é aplicada, o motor reavalia esse buffer e libera operações desbloqueadas em cascata.

### 2.5. Estratégia de Pruning (Compactação Segura)

Sem *pruning*, o `VersionVector`, os tombstones do OR-Set e o `crdt_oplog` crescem para sempre. Implemente em **3 mecanismos**:

1. **Estabilidade Causal Inter-Regional (`stable_vv`):**
   - Cada região envia periodicamente seu `RegionVector` de confirmação (*ack*) para as demais regiões (uma *Matrix Clock* pequena de tamanho `R x R`, ex.: `3 x 3`).
   - O mínimo de cada coluna define o **watermark estável (`stable_vv`)**: operações com `dot <= stable_vv` já foram persistidas em **todas** as regiões.
2. **Compactação de OpLog + Tombstones:**
   - Um worker de *pruning* cria um **checkpoint snapshot** no ponto `stable_vv` e remove entradas antigas do `crdt_oplog` e tombstones anteriores a `stable_vv - retention_window` (ex.: janela de 7 dias para sincronização incremental de clientes offline).
3. **Pruning de Dispositivos Inativos (Actor Eviction + Epoch):**
   - Dispositivos sem sincronizar há mais de `TTL` (ex.: 30 dias) têm seu `actor_id` removido do `VersionVector` do board após seus efeitos estarem consolidados no snapshot.
   - Se esse dispositivo antigo voltar online depois do TTL, o `Sync Server` detecta `client_epoch < board_pruned_epoch`, força um **Full Snapshot Resync** e reaplica as edições pendentes do cliente como novas operações sob um novo `actor_id` (preservando dados via *siblings*, sem perda silenciosa).

### 2.6. Checklist TDD Obrigatório da Etapa 2
Escreva os testes **antes** das implementações em `pkg/crdt`:
- [ ] `VersionVector.Compare`: casos `Before`, `After`, `Equal` e `Concurrent`.
- [ ] **Leis matemáticas com `rapid`**: para quaisquer estados aleatórios `A, B, C`, garantir:
  - Comutatividade: `Merge(A, B) == Merge(B, A)`
  - Associatividade: `Merge(A, Merge(B, C)) == Merge(Merge(A, B), C)`
  - Idempotência: `Merge(A, A) == A`
- [ ] **MV-Register**: edições concorrentes geram exatamente 2 siblings; edição causal subsequente reduz para 1 valor.
- [ ] **OR-Set**: adicionar e remover concorrentemente a mesma tag resulta na tag presente (*Add-Wins*).
- [ ] **Causal Buffer (*Write Overtaking*)**: aplicar `Comment B` (depende de `A`) antes de `Comment A` → `B` fica retido; ao aplicar `A`, ambos aparecem na ordem `[A, B]`.
- [ ] **Pruning**: podar log abaixo de `stable_vv` mantém convergência idêntica; cliente reconectado após *eviction* não perde edições locais.

---

## 3. Organização dos Módulos e Arquitetura Interna

### Estrutura do Monorepo

```text
tasksync/
├── go.mod
├── Taskfile.yml
├── proto/
│   └── tasksync/v1/
│       ├── sync.proto             # Contratos Client <-> Gateway <-> Sync Server
│       └── replication.proto      # Contratos Leader <-> Leader (All-to-All + Watermark)
├── gen/                           # Código Go gerado pelo buf
├── pkg/
│   └── crdt/                      # Motor puro (VV, MVRegister, ORSet, CausalBuffer, Pruner)
├── cmd/
│   ├── client/                    # Binário CLI Offline-First
│   ├── global-router/             # Binário API Gateway (Home Region Affinity)
│   ├── sync-server/               # Binário Sync Server regional
│   ├── db-router/                 # Binário DB Proxy L7 regional
│   └── replicator/                # Binário Replicator All-to-All + Pruner
├── internal/
│   ├── client/                    # Local SQLite, Outbox, SyncEngine, Resolver de Siblings
│   ├── gateway/                   # Tabela de Home Region, ReverseProxy, Circuit Breaker
│   ├── syncserver/                # Casos de uso Push/Pull + Integração Redis LSN
│   ├── dbrouter/                  # Read/Write Split, hash(user_id), Fallback por LSN
│   ├── replicator/                # Log-tailing, envio All-to-All, Matrix Clock, Pruning
│   └── observability/             # Métricas Prometheus e slog compartilhados
├── deploy/
│   ├── docker-compose/            # Ambiente local rápido (2 regiões + Toxiproxy)
│   └── k8s/
│       ├── kind-config.yaml       # Cluster multi-node com labels de região
│       ├── base/                  # Manifests comuns
│       └── regions/               # Overlays region-us, region-eu, region-ap + global-edge
└── test/
    └── e2e/                       # Testes ponta-a-ponta (Lag, Failover, Write Overtaking)
```

---

### 3a. Arquitetura Recomendada por Módulo

#### Módulo 1: `pkg/crdt` (Núcleo CRDT & Causalidade)
- **Arquitetura:** **Functional Core (Pure Domain)**. Zero I/O, zero acesso a banco, zero rede, zero `time.Now()`. Tudo entra e sai como tipos de valor imutáveis ou structs puras.
- **Bibliotecas:** apenas stdlib + `rapid` + `testify`.
- **TDD:** 100% unitário + *property-based testing* (`rapid`). É a fundação de todo o projeto.

#### Módulo 2: `cmd/client` + `internal/client` (TaskSync Client — Offline-First)
- **Arquitetura:** **Local-First + Outbox Pattern**.
  - **Camada CLI (`spf13/cobra`):** comandos para criar/mover cards, editar descrição, listar siblings e alternar modos `--offline` / `--online`.
  - **Local Store (`modernc.org/sqlite`):** armazena snapshot local + tabela `outbox_ops` com operações ainda não enviadas. Toda leitura da UI vai direto no SQLite (*Read-Your-Writes* instantâneo no mesmo device).
  - **Sync Engine (worker em background):** envia `outbox_ops` em lote via ConnectRPC, faz pull de deltas remotos a partir do último `VersionVector` local e passa tudo pelo `pkg/crdt` antes de commitar na mesma transação SQLite.
- **TDD:**
  - Unitário com SQLite `:memory:` simulando 2 instâncias de `Client` editando offline e trocando deltas via servidor fake.
  - Teste de resolução de siblings pela interface de comando.

#### Módulo 3: `cmd/global-router` + `internal/gateway` (Global Router / API Gateway)
- **Arquitetura:** **Stateless L7 Affinity Proxy**.
  - Extrai `user_id` do header/token, resolve sua `HomeRegion` via mapa configurável (ex.: tabela em memória/Redis/ConfigMap `user_id -> region-us | region-eu`).
  - Encaminha requisições usando `httputil.ReverseProxy` (preservando HTTP/2 para ConnectRPC).
  - **Resiliência:** health-check ativo por região + *circuit breaker* (`github.com/sony/gobreaker`). Se a *Home Region* cair completamente, desvia tráfego para uma região secundária saudável sinalizando header `X-Failover-Region: true`.
- **TDD:**
  - `httptest.NewServer` simulando 2 regiões; provar que 2 clientes distintos do mesmo `user_id` (simulando 4G + Wi-Fi) sempre caem na mesma região; derrubar o servidor da região primária e provar o desvio automático.

#### Módulo 4: `cmd/sync-server` + `internal/syncserver` (Sync Server Regional)
- **Arquitetura:** **Arquitetura Hexagonal (Ports & Adapters)**.
  - **Driving Adapter:** handlers `connectrpc.com/connect` (`PushOps`, `PullDeltas`, `GetBoard`).
  - **Application Service (`SyncService`):** orquestra validação causal, persistência e consistência de leitura.
  - **Driven Ports:**
    - `MetadataStore` (Redis regional): `SaveLastWriteLSN(ctx, userID, epoch, lsn)` e `GetLastWriteLSN(ctx, userID)`.
    - `RegionDBClient` (fala com o `DB Router`): executa escritas retornando o LSN atual do Leader (`SELECT pg_current_wal_lsn()::text`) e leituras passando `(user_id, min_epoch, min_lsn)`.
- **TDD:**
  - Unitário com *fakes* das portas `MetadataStore` e `RegionDBClient` validando que `PushOps` atualiza o Redis e `PullDeltas` envia o `min_lsn` recuperado.
  - Integração com `testcontainers-go` (Redis real + PostgreSQL real).

#### Módulo 5: `cmd/db-router` + `internal/dbrouter` (DB Router / Proxy L7 Regional)
*(Pode nascer como pacote isolado dentro do `sync-server` e ser extraído para binário dedicado quando subir no Kubernetes — fiel ao diagrama da arquitetura.)*
- **Arquitetura:** **Topology-Aware L7 Router + Health/LSN Watcher**.
  - Mantém 1 `pgxpool` para o **Leader** e 1 `pgxpool` para cada **Follower** (`Follower 1`, `Follower 2`).
  - Um worker **LSN Watcher** consulta periodicamente (ex.: a cada 100ms) `SELECT pg_last_wal_replay_lsn()` e o `timeline_id` (*leader epoch*) de cada nó.
  - **Regra de Leitura:**
    1. Escolhe o Follower determinístico via `xxhash.Sum64String(userID) % uint64(len(followers))` (**Monotonic Reads**).
    2. Compara `(follower.epoch == min_epoch && follower.lsn >= min_lsn)` usando comparação numérica real de LSN (dois inteiros `uint64` convertidos de `HEX/HEX`).
    3. Se o Follower estiver atrasado ou indisponível → **fallback transparente para o Leader** e incrementa métrica `dbrouter_leader_fallback_total`.
  - **Regra de Failover:** se detectar mudança de `timeline_id` (promoção de um novo Leader no PostgreSQL), emite invalidação das chaves antigas no Redis regional e ativa janela breve de fallback para o novo Leader.
- **TDD:**
  - Unitário: parser/comparador de LSN (`0/16B3748 < 0/16B4000`), determinismo do `hash(user_id)` e lógica de fallback.
  - Integração: subir 1 PG Leader + 2 PG Followers via Testcontainers com Toxiproxy no meio de um Follower, injetar 2s de lag e provar via teste automatizado que o `DB Router` desvia para o Leader até o Follower alcançar o LSN.

#### Módulo 6: `cmd/replicator` + `internal/replicator` (All-to-All Async Replicator + Pruner)
- **Arquitetura:** **Outbox Log-Tailer + Anti-Entropy Pull + Watermark Pruner**.
  - **Publisher (por peer remoto):** acompanha `crdt_oplog` do Leader local usando cursor incremental (ou `pglogrepl`) e envia lotes via ConnectRPC para os replicators das outras regiões (`Region B`, `Region C`).
  - **Receiver:** recebe operações de outras regiões, executa verificação causal via `CausalBuffer` (`pkg/crdt`), aplica merge idempotente no Leader local e devolve o `RegionVector` atualizado como ACK.
  - **Pruner Loop:** periodicamente calcula o `stable_vv` a partir dos ACKs de todas as regiões e executa a compactação de snapshots/tombstones.
- **TDD:**
  - Unitário: simular 3 replicators em memória conectados por canais que embaralham/atrasam mensagens e provar convergência total + ausência de inversão causal em threads de comentários.
  - Integração com Toxiproxy: desconectar `Region A` e `Region B` por 10 segundos enquanto ambos recebem escritas, reconectar e validar convergência `< 2s`.

---

## 4. Construção da Infraestrutura Local (Simulando Cloud com Docker e Kubernetes)

### 4a. Ferramentas Recomendadas

| Papel | Ferramenta | Por que é a melhor escolha local |
| :--- | :--- | :--- |
| **Kubernetes Local Multi-Região** | **`kind`** *(Kubernetes IN Docker)* | Permite criar vários *worker nodes* leves dentro do Docker com labels reais de topologia (`topology.kubernetes.io/region=us-east`, `eu-west`, `ap-south`), simulando uma topologia multi-região em uma única máquina. |
| **PostgreSQL Leader + Followers Reais** | **CloudNativePG (CNPG Operator)** | Operator nativo de Kubernetes que cria com um YAML curto **1 Leader + 2 Followers com streaming replication real**, expõe LSN real, faz **failover automático real** ao matar o pod do Leader e exporta métricas Prometheus. |
| **Injeção de Latência e Partição de Rede** | **Toxiproxy** (Docker/K8s) + **Chaos Mesh** (K8s avançado) | Essenciais para reproduzir o DDIA na prática: atrasar WAL de um Follower, simular 150ms entre `us-east` e `eu-west` e provocar *network partition* total. |
| **Simulação de Serviços Cloud (Opcional)** | **LocalStack** | Útil caso queira simular S3 (armazenamento de backups/snapshots pós-pruning) ou DNS/SQS localmente, sem custo de cloud. |
| **Dev-Loop no Kubernetes** | **Tilt** (ou **Skaffold**) | Recompila os binários Go e atualiza os pods no `kind` automaticamente ao salvar código. |
| **Observabilidade Local** | **Prometheus + Grafana** (`kube-prometheus-stack` ou stack mínima) | Permite visualizar gráficos em tempo real de *replication lag*, fallbacks para o Leader e tempo de convergência global. |

---

### 4b. Guia de Configuração e Execução (Passo a Passo)

Para não ficar preso em YAML antes de ter código funcionando, construa a infraestrutura em **3 camadas**:

#### Camada 1: Pré-requisitos Locais (Linux)
Instale na sua máquina: `docker`, `go`, `kubectl`, `kind`, `helm`, `buf` e `task`.

#### Camada 2: Cluster Kubernetes Multi-Região com `kind`

1. **Crie `deploy/k8s/kind-config.yaml`** simulando regiões distintas + 1 nó de borda global:

```yaml
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
name: tasksync-cloud
nodes:
  - role: control-plane
  - role: worker
    labels:
      topology.kubernetes.io/region: global-edge
    extraPortMappings:
      - containerPort: 30080
        hostPort: 8080 # Porta local do Global Router
  - role: worker
    labels:
      topology.kubernetes.io/region: us-east
  - role: worker
    labels:
      topology.kubernetes.io/region: eu-west
```
*(Comece com 2 regiões `us-east` e `eu-west` para economizar RAM; adicione `ap-south` depois para testar write overtaking entre 3 regiões.)*

2. **Suba o cluster e instale o CloudNativePG:**

```bash
kind create cluster --config deploy/k8s/kind-config.yaml

# Instala o operador CloudNativePG (gerencia Postgres Leader + Followers + Failover)
helm repo add cnpg https://cloudnative-pg.github.io/charts
helm repo update
helm upgrade --install cnpg cnpg/cloudnative-pg \
  --namespace cnpg-system --create-namespace

# Cria os namespaces simulando regiões isoladas
kubectl create namespace global-edge
kubectl create namespace region-us
kubectl create namespace region-eu
```

3. **Suba o Cluster PostgreSQL (1 Leader + 2 Followers) em cada região (`deploy/k8s/regions/us-east/postgres.yaml`):**

```yaml
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata:
  name: pg-tasksync
  namespace: region-us
spec:
  instances: 3 # 1 Leader + 2 Followers com async streaming replication
  storage:
    size: 1Gi
  affinity:
    nodeSelector:
      topology.kubernetes.io/region: us-east
  postgresql:
    parameters:
      synchronous_commit: "off" # Garante replicação assíncrona como no desenho
```
Repita o mesmo manifest no namespace `region-eu` (alterando o `nodeSelector` para `eu-west`). O CNPG criará automaticamente os serviços `pg-tasksync-rw` (Leader) e `pg-tasksync-ro` (Followers), além de pods endereçáveis individualmente (`pg-tasksync-1`, `pg-tasksync-2`, `pg-tasksync-3`) para o `DB Router` fazer `hash(user_id)` fixo por réplica.

4. **Suba o Redis Regional (`deploy/k8s/regions/us-east/redis.yaml`):**
Um `Deployment` simples de `redis:7-alpine` + `Service` `redis-meta` em cada namespace regional (`region-us` e `region-eu`).

5. **Adicione Toxiproxy entre Regiões (e opcionalmente Chaos Mesh):**
Faça deploy de um pod `ghcr.io/shopify/toxiproxy` atuando como ponte entre o `replicator` de `region-us` e `region-eu`. Isso permite injetar latência e partições via CLI:

```bash
# Exemplo: simular latência transatlântica de 150ms (+/- 30ms jitter) entre US e EU
toxiproxy-cli toxic add -t latency -a latency=150 -a jitter=30 us_to_eu

# Exemplo: simular partição completa de rede (queda de link inter-regional)
toxiproxy-cli toggle us_to_eu
```

6. **Build e Deploy dos seus Serviços Go no `kind`:**

```bash
# Build local + carregamento direto no kind (sem precisar de registry externo)
docker build -t tasksync/sync-server:dev -f deploy/docker/Dockerfile.sync-server .
kind load docker-image tasksync/sync-server:dev --name tasksync-cloud
kubectl apply -k deploy/k8s/regions/us-east
kubectl apply -k deploy/k8s/regions/eu-west
kubectl apply -k deploy/k8s/global-edge
```
*(Com **Tilt**, todo esse ciclo vira um único `tilt up` automático ao salvar arquivos.)*

---

### 4c. Bateria de Experimentos Práticos (Validação dos Requisitos do DDIA)

Quando a infraestrutura estiver no ar, valide cada propriedade de [`README.md`](./README.md) com testes automatizados em `test/e2e/`:

1. **Offline-First + Siblings (Zero Perda Silenciosa):**
   - Rode dois clientes CLI (`--device=laptop` e `--device=phone`) em modo `--offline`, edite a descrição do mesmo card em ambos, volte online e rode `sync`.
   - **Esperado:** ambos convergem para 2 siblings; resolver no `laptop` converge ambos de volta para 1 valor.
2. **Cross-Device Read-Your-Writes + Fallback por LSN:**
   - Atrase a replicação para um Follower via Toxiproxy (ou pause o WAL replay via `SELECT pg_wal_replay_pause()` no Follower).
   - Escreva pelo `phone` e leia imediatamente pelo `laptop` (mesmo `user_id`).
   - **Esperado:** `DB Router` detecta `follower_lsn < last_write_lsn`, faz fallback para o Leader e retorna a escrita mais recente.
3. **Monotonic Reads:**
   - Pause o WAL replay apenas no `Follower 2` enquanto o `Follower 1` está em dia.
   - Faça 50 leituras seguidas do mesmo `user_id` sem novas escritas.
   - **Esperado:** `hash(user_id)` fixa o usuário sempre no mesmo Follower; o cliente nunca vê um estado mais antigo após ter visto um mais novo.
4. **Consistent Prefix Reads (*Write Overtaking* com 3 regiões):**
   - Adicione `region-ap`, configure o Toxiproxy para atrasar em 2s o link `us -> ap` mantendo `us -> eu -> ap` rápido.
   - Poste uma pergunta em `us` e uma resposta em `eu` logo após receber a pergunta.
   - **Esperado:** `ap` recebe a resposta primeiro, retém no `causal_pending_ops` e só exibe `[pergunta, resposta]` na ordem correta quando a pergunta chega.
5. **Failover Regional sem Split-Brain:**
   - Delete o pod do Leader em `region-us` (`kubectl delete pod pg-tasksync-1 -n region-us`).
   - **Esperado:** CNPG promove um Follower; `DB Router` detecta nova `timeline_id`, invalida o cache de LSN no Redis regional e o sistema segue servindo sem erros de LSN inválido.

---

## Roadmap Sugerido (Ordem TDD)

1. **Marco 1 — `pkg/crdt` puro:** `VersionVector`, `MVRegister`, `ORSet`, `CausalBuffer` e `Pruner` com 100% de TDD + testes de propriedade com `rapid`. *(Zero Docker, zero banco, feedback em milissegundos.)*
2. **Marco 2 — Cliente Offline-First (`internal/client`):** CLI com SQLite + Outbox + sincronização entre 2 clientes em memória via servidor fake.
3. **Marco 3 — Região Única Local (`sync-server` + `db-router`):** subir 1 PG Leader + 2 Followers + Redis via Docker Compose / Testcontainers; validar *Read-Your-Writes* (LSN real + fallback) e *Monotonic Reads*.
4. **Marco 4 — Multi-Região (`global-router` + `replicator`):** subir 2 regiões + Toxiproxy; validar *All-to-All*, *Consistent Prefix Reads* e *Pruning*.
5. **Marco 5 — Cloud Local no Kubernetes (`kind` + `CloudNativePG`):** migrar manifests para Kubernetes, adicionar Prometheus/Grafana e executar o experimento de *Failover Regional*.

---

## 5. Progresso & Revisão do Agente

### Como Trabalhar com as Skills deste Repositório

Este repositório conta com três skills especializadas configuradas em `.agents/skills/`:

1. **`tdd-scaffold` (Modo 1 — Scaffold / Estado RED):**
   - Use ao iniciar uma nova tarefa (*"Iniciar tarefa X"*).
   - O agente decompõe o problema, cria apenas contratos (`panic("not implemented")`) e testes iniciais (*table-driven* e `rapid` quando aplicável) e confirma que o pacote compila e falha pelo motivo esperado.
2. **`tutor-sem-codigo` (Modo 2 — Mentoria / Implementação):**
   - Use sempre que tiver dúvidas de Go, CRDTs, TDD ou arquitetura durante sua implementação.
   - O agente explicará conceitos, invariantes e próximos passos de TDD (com exemplos genéricos fora do domínio apenas para sintaxe isolada de Go), **sem escrever, editar ou executar código por você** (mesmo se você pedir).
3. **`principal-engineer-revisor` (Modo 3 — Revisão e Fechamento):**
   - Use quando finalizar uma tarefa ou marco e quiser validação técnica.
   - O agente rodará `go test -race ./...` e `go vet ./...`, auditará rigor de TDD e aderência ao DDIA, criará comparação lado a lado em `reviews/` (`//go:build ignore`) sem alterar seu código e, após seu OK explícito, atualizará `GUIDE.md`, `PROGRESS.md`, sugerirá o commit e gerará o prompt para o NotebookLM.

### Acompanhamento dos Marcos

| Marco | Escopo | Status | Critérios de Aceite (TDD + DDIA) | Última Revisão |
| :--- | :--- | :--- | :--- | :--- |
| **Marco 1** | `pkg/crdt` (`VersionVector`, `MVRegister`, `ORSet`, `CausalBuffer`, `Pruner`) | `[~] Em Progresso` | Zero I/O e zero `time.Now()`; `go test -race ./...` verde; leis de comutatividade/associatividade/idempotência provadas com `rapid`; cobertura dos 6 itens do checklist TDD. | 2026-12-23 (Parcial: `CausalBuffer` — Aprovado) |
| **Marco 2** | `cmd/client` + `internal/client` (SQLite, Outbox, SyncEngine, CLI) | `[ ] Pendente` | Persistência local em SQLite sem CGO; *Outbox Pattern* transacional; 2 clientes offline convergem com preservação e resolução de *siblings*. | — |
| **Marco 3** | `sync-server` + `db-router` (Região Única + Redis + PG Leader/Followers) | `[ ] Pendente` | Arquitetura Hexagonal; `MetadataStore` atualiza `{epoch, lsn}` real; `hash(user_id)` fixo; fallback para Leader quando `follower_lsn < last_write_lsn` validado via Testcontainers + Toxiproxy. | — |
| **Marco 4** | `global-router` + `replicator` (Multi-Região All-to-All + Pruning) | `[ ] Pendente` | Afinidade por *Home Region* + Circuit Breaker; replicação assíncrona entre regiões com `CausalBuffer` (*Consistent Prefix Reads* sob *write overtaking*); *pruning* seguro via `stable_vv`. | — |
| **Marco 5** | Infraestrutura `kind` + `CloudNativePG` + Experimento E2E | `[ ] Pendente` | Cluster multi-região no `kind` com CNPG (`instances: 3`, `synchronous_commit: "off"`); bateria dos 5 experimentos DDIA (incluindo *failover* do Leader sem *split-brain* e invalidação de cache Redis). | — |

### Histórico de Revisões (Principal Engineer)

*As revisões executadas pela skill `principal-engineer-revisor` serão registradas cronologicamente abaixo.*

#### [2026-12-23] — Marco 1 (Revisão Parcial: Tarefa 1.4 `OperationEnvelope` & `CausalBuffer`): APROVADO
- **Comandos Verificados:** `go vet ./...` (PASS), `go test -race -count=1 -v ./...` (PASS — `ok tasksync/pkg/crdt 1.085s`; pós-revisão `1.082s`; `TestCausalBuffer`, `TestMVRegister`, `TestORSet` e `TestVersionVector` + 100 execuções `rapid` em cada)
- **Pontos Positivos:**
  - *Functional Core* puro garantindo *Consistent Prefix Reads* contra *write overtaking* entre regiões (DDIA Cap. 5).
  - Isolamento completo de `Payload` (`bytes.Clone`) e `CausalContext` (`Clone()`) em `OperationEnvelope`, `NewCausalBuffer`, `Submit` e `PendingOps`.
  - Prova via `rapid` de *liveness*, entrega única e ordenação causal em 100 DAGs aleatórios com duplicatas e permutações arbitrárias.
  - Comparação lado a lado registrada em [`reviews/01-04-causal-buffer/`](./reviews/01-04-causal-buffer/REVIEW.md).
- **Bloqueadores / Ajustes Solicitados:**
  - Nenhum bloqueador.
  - `[SUGESTÃO]` Extrair helpers `isReady` e `deliver` (garantindo avanço monotônico em `b.Delivered`), evitar `Clone()` em duplicatas pendentes e ordenar IDs desbloqueados por `(ActorID, Sequence)` para *replay* determinístico (demonstrado em [`causal_buffer_alt.go`](./reviews/01-04-causal-buffer/causal_buffer_alt.go)).
- **Notas DDIA & Perguntas de Reflexão:**
  - `CausalBuffer` garante ordem causal de entrega, mas em partições prolongadas precisa de *anti-entropy* no `Replicator` (Marco 4) e de compactação segura via `stable_vv` na próxima tarefa.
- **Próximo Passo Recomendado:** Iniciar a **Tarefa 1.5 (`Pruner` & `MatrixClock` / `stable_vv`)** via `/tdd-scaffold` para fechar o **Marco 1 (`pkg/crdt`)**.

#### [2026-12-19] — Marco 1 (Revisão Parcial: Tarefa 1.3 `ORSet[T]`): APROVADO
- **Comandos Verificados:** `go vet ./...` (PASS), `go test -race -v ./...` (PASS — `TestORSet`, `TestMVRegister` e `TestVersionVector` verdes + 100 execuções `rapid` em cada), `go test -race -count=1 ./...` pós-revisão (PASS — `ok tasksync/pkg/crdt 1.087s`)
- **Pontos Positivos:**
  - *Functional Core* puro e aderente ao DDIA Cap. 5 (*ORSWOT* sem *tombstones* infinitos, apoiado no `VersionVector`).
  - `ORSet[T]` ([`or_set.go`](./pkg/crdt/or_set.go)) garante semântica *Add-Wins*, isolamento profundo com `maps.Clone` e `Merge` em $O(1)$ sem mapas auxiliares.
  - Comparação lado a lado registrada em [`reviews/01-03-or-set/`](./reviews/01-03-or-set/REVIEW.md).
- **Bloqueadores / Ajustes Solicitados:**
  - Nenhum bloqueador.
  - `[SUGESTÃO]` Simplificar `Contains` para `return len(s.Elements[elem]) > 0`, pular mapas internos vazios em `Clone` (renomeando `values` para `cloned`), usar `CreateVector(nil)` em `NewORSet` e extrair helper `addDot` (demonstrado em [`or_set_alt.go`](./reviews/01-03-or-set/or_set_alt.go)).
- **Notas DDIA & Perguntas de Reflexão:**
  - *OR-Set* resolve conflitos de tags automaticamente via *Add-Wins*, mas não garante ordem causal de exibição quando mensagens chegam fora de ordem (*write overtaking* entre regiões) — papel do `CausalBuffer` na próxima tarefa.
- **Próximo Passo Recomendado:** Iniciar a **Tarefa 1.4 (`OperationEnvelope` & `CausalBuffer`)** via `/tdd-scaffold` para criar os contratos e testes RED em `pkg/crdt/causal_buffer.go` e `pkg/crdt/causal_buffer_test.go`.

#### [2026-12-13] — Marco 1 (Revisão Parcial: Tarefa 1.2 `MVRegister[T]` & Fechamento 1.1): APROVADO
- **Comandos Verificados:** `go vet ./...` (PASS), `go test -race -v ./...` (PASS — `ok tasksync/pkg/crdt 1.092s` e pós-revisão `1.044s`; todos os subtestes + 100 execuções `rapid` em `TestVersionVector` e `TestMVRegister`)
- **Pontos Positivos:**
  - `pkg/crdt` mantém *Functional Core* puro (zero I/O, zero `time.Now()`, zero LWW baseado em relógio físico).
  - `MVRegister[T].Merge` ([`mv_register.go#L50-L78`](./pkg/crdt/mv_register.go#L50-L78)) preserva *siblings* concorrentes, deduplica `Dot`s ativos em ambos os operandos, descarta entradas causalmente dominadas e isola slices/mapas contra mutação colateral.
  - Cobertura completa de cenários TDD (*table-driven*) e propriedades algébricas com `pgregory.net/rapid` (comutatividade, associatividade e idempotência).
  - Comparações lado a lado registradas em [`reviews/01-01-version-vector/`](./reviews/01-01-version-vector/REVIEW.md) e [`reviews/01-02-mv-register/`](./reviews/01-02-mv-register/REVIEW.md).
- **Bloqueadores / Ajustes Solicitados:**
  - Nenhum bloqueador.
  - `[SUGESTÃO]` Checagem defensiva de `seen[entry.Dot]` nos dois loops de `Merge`, pré-alocação com *capacity hints*, ordenação canônica por `(Dot.ActorID, Dot.Sequence)` e *value receivers* nos métodos sem mutação (demonstrado em [`mv_register_alt.go`](./reviews/01-02-mv-register/mv_register_alt.go)).
- **Notas DDIA & Perguntas de Reflexão:**
  - *MV-Register* garante zero perda silenciosa para valores atômicos (título/descrição), onde uma escrita causal subsequente após `Merge` domina e colapsa todos os *siblings* anteriores; para coleções de itens independentes (tags), essa semântica exige um *Add-Wins Set* (`ORSet[T]`).
- **Próximo Passo Recomendado:** Iniciar a **Tarefa 1.3 (`ORSet[T]`)** via `/tdd-scaffold` para criar os contratos e testes RED em `pkg/crdt/or_set.go` e `pkg/crdt/or_set_test.go`.

#### [2026-11-29] — Marco 1 (Revisão Parcial: `VersionVector`): APROVADO COM RESSALVAS
- **Comandos Verificados:** `go test -race -v ./...` (PASS — todos os subtestes + 100 execuções `rapid` em `tasksync/pkg/crdt`), `go vet ./...` (PASS)
- **Pontos Positivos:**
  - Bloqueadores anteriores resolvidos: `Dot` com `ActorID` + `uint64`, `Increment` retornando `Dot`, `Contains(dot)` validando sequência `>=` com guarda para `Sequence == 0`, `Merge` aplicando máximo por ator sem mutação colateral e teste de propriedade com `pgregory.net/rapid`.
- **Bloqueadores / Ajustes Solicitados:**
  - `[IMPORTANTE]` Faltam os testes unitários explícitos de `Compare` (`EQUAL`, `BEFORE`, `AFTER`, `CONCURRENT`) em `version_vector_test.go`.
  - `[IMPORTANTE]` `CreateVector` ainda preserva chaves com valor `0`, gerando diferença estrutural (`maps.Equal`) vs. semântica (`Compare == EQUAL`) — recomendado filtrar `count > 0` na criação ou unificar igualdade.
  - `[SUGESTÃO]` Documentar ou proteger `Increment` contra mapa `nil` e usar a constante `EQUAL` diretamente em vez de `Order("EQUAL")` na linha 218.
- **Próximo Passo Recomendado:** Adicionar a tabela de testes de `Compare` em `version_vector_test.go` e iniciar `MVRegister[T]`.

#### [2026-11-28] — Marco 1 (Revisão Parcial: `VersionVector`): AJUSTES NECESSÁRIOS
- **Comandos Verificados:** `go test -race -v ./...` (PASS — 3/3 testes em `tasksync/pkg/crdt`), `go vet ./...` (PASS)
- **Pontos Positivos:**
  - `pkg/crdt` isolado sem I/O nem `time.Now()`.
  - `Compare` ([version_vector.go#L44-L77](file:///home/souza/projects/system-design-study/DDIA/tasksync/pkg/crdt/version_vector.go#L44-L77)) corrigido para tratar os 4 casos (`EQUAL`, `BEFORE`, `AFTER`, `CONCURRENT`) incluindo chaves exclusivas e zeros iniciais.
- **Bloqueadores / Ajustes Solicitados:**
  - `[BLOQUEADOR]` `Merge` ([version_vector.go#L37-L42](file:///home/souza/projects/system-design-study/DDIA/tasksync/pkg/crdt/version_vector.go#L37-L42)) usa `maps.Copy` sequencial e sobrescreve em vez de aplicar `max(v[k], other[k])`.
  - `[BLOQUEADOR]` `Contains` ([version_vector.go#L30-L35](file:///home/souza/projects/system-design-study/DDIA/tasksync/pkg/crdt/version_vector.go#L30-L35)) checa apenas existência de `ActorID` em vez de validar um `Dot` (`Actor` + `Seq`, `v[actor] >= seq`).
  - `[IMPORTANTE]` Faltam testes para `Compare` (`CONCURRENT`), `Merge`, `Contains` e propriedades com `pgregory.net/rapid` em `version_vector_test.go`.
  - `[IMPORTANTE]` `Increment` deve retornar o `Dot` criado para uso nos CRDTs (`MVRegister`, `ORSet`).
- **Próximo Passo Recomendado:** Corrigir `Merge` e `Contains` (com `Dot`) guiado por testes TDD em `version_vector_test.go` antes de iniciar `MVRegister`.

<!--
Template de Registro de Revisão (preenchido automaticamente pelo agente revisor):

#### [YYYY-MM-DD] — Marco X: <Veredito: APROVADO | APROVADO COM RESSALVAS | AJUSTES NECESSÁRIOS>
- **Comandos Verificados:** `go test -race ./...` (PASS/FAIL), `go vet ./...` (PASS/FAIL)
- **Pontos Positivos:**
  - ...
- **Bloqueadores / Ajustes Solicitados:**
  - `[BLOQUEADOR]` ...
  - `[IMPORTANTE]` ...
- **Notas DDIA & Perguntas de Reflexão:**
  - ...
- **Próximo Passo Recomendado:** ...
-->
