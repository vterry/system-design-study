# TaskSync — Plataforma Global de Gestão de Tarefas e Notas Colaborativas

**Tema DDIA:** Capítulo 5 — *Replication*

---

## 1. Contexto de Negócio

O **TaskSync** é uma plataforma B2B de gestão de projetos e notas compartilhadas utilizada por equipes distribuídas globalmente (América do Norte, Europa e Ásia-Pacífico).

Os usuários criam quadros (*boards*), movem cartões de tarefas entre colunas (ex.: *To Do*, *In Progress*, *Done*), editam descrições e adicionam comentários. Além disso, os aplicativos mobile e desktop precisam permitir a visualização e edição de tarefas mesmo em modo **offline** (ex.: durante voos), sincronizando as alterações assim que a conexão for restabelecida.

## 2. Requisitos Não Funcionais e Carga

- **Volume e Padrão de Tráfego:** 5 milhões de DAU (80% leituras / 20% escritas), com picos de **15.000 escritas/s** e **60.000 leituras/s** durante o horário comercial sobreposto entre Europa e Américas.
- **Latência:** `p99 < 50 ms` para operações locais de leitura e escrita em qualquer região do mundo.
- **Disponibilidade e Tolerância a Falhas:** Tolerar a queda completa de um datacenter regional (ou isolamento de rede entre regiões) sem interromper leitura ou escrita nas demais regiões ou em modo offline.
- **Consistência e Convergência:**
  - *Read-Your-Writes* (inclusive *cross-device*) e *Monotonic Reads*.
  - Ordenação causal estrita em threads de comentários (*Consistent Prefix Reads* — uma resposta não pode aparecer antes da pergunta).
  - Em condições normais de rede, convergência entre regiões em **menos de 2 segundos**.
  - Em cenários de falha ou modo offline, convergência eventual sem limite rígido de tempo, porém **sem perda silenciosa de dados** (sem sobrescrita destrutiva).

---

## 3. Arquitetura Proposta

### Desenho da Solução

![Arquitetura Proposta — TaskSync](./assets/tasksync-architecture.png)

- **Imagem da Arquitetura:** [`tasksync-architecture.png`](./assets/tasksync-architecture.png)
- **Arquivo Fonte (Excalidraw):** [`ddd-tasksync-cp5-solution.excalidrawlib`](./assets/ddd-tasksync-cp5-solution.excalidrawlib)

### Diagrama de Fluxo (Mermaid)

```mermaid
flowchart LR
    classDef client fill:#ede7f6,stroke:#5e35b1,stroke-width:2px,color:#000
    classDef router fill:#e3f2fd,stroke:#1565c0,stroke-width:2px,color:#000
    classDef service fill:#f3e5f5,stroke:#6a1b9a,stroke-width:2px,color:#000
    classDef dbLeader fill:#b2ebf2,stroke:#00838f,stroke-width:2px,color:#000
    classDef dbFollower fill:#e0f7fa,stroke:#00acc1,stroke-width:1.5px,stroke-dasharray: 4 2,color:#000
    classDef cache fill:#fff3e0,stroke:#ef6c00,stroke-width:2px,color:#000

    User((Usuário))

    subgraph Client["TaskSync Client (Mobile / Desktop - Offline-First)"]
        direction TB
        UI["Application UI<br/>(Resolução de Siblings)"]:::client
        LocalDB[("Local Data<br/>(SQLite / IndexedDB)")]:::client
        SyncEngine["Sync Engine<br/>(CDC / CRDT Logs)"]:::client

        UI <-->|"Reads & Writes locais<br/>(Read-Your-Writes no mesmo device)"| LocalDB
        SyncEngine <-->|"Lê/Aplica deltas"| LocalDB
    end

    User --> UI

    GlobalRouter{"Global Router /<br/>API Gateway<br/>(User Home Region)"}:::router

    SyncEngine <-->|"CRDT Log Sync<br/>(Roteado por Home Region)"| GlobalRouter

    subgraph RegionA["Region A (Home Region)"]
        direction LR
        SyncServer["Sync Server"]:::service
        MetaStore[("Metadata Store / Redis<br/>user_id -> last_write_lsn")]:::cache
        DBProxy{"DB Router / Proxy (L7)"}:::router

        SyncServer <-->|"1. Atualiza/Checa<br/>last_write_lsn"| MetaStore
        SyncServer <--> DBProxy

        subgraph DBClusterA["Database Cluster (Multi-Leader | CRDT + Version Vectors)"]
            direction TB
            LeaderA[("Leader A")]:::dbLeader
            FollowerA1[("Follower A1")]:::dbFollower
            FollowerA2[("Follower A2")]:::dbFollower

            LeaderA -.->|"Async WAL /<br/>Log Replication"| FollowerA1
            LeaderA -.->|"Async WAL /<br/>Log Replication"| FollowerA2
        end

        DBProxy -->|"Writes + Fallback Read<br/>(se follower_lsn < last_write_lsn)"| LeaderA
        DBProxy -->|"Reads: hash(user_id)<br/>(Garante Monotonic Reads)"| FollowerA1
        DBProxy -.->|"Reads: hash(user_id)"| FollowerA2
    end

    GlobalRouter <--> SyncServer

    subgraph RegionN["Region N (Outras Regiões)"]
        direction TB
        LeaderN[("Leader N<br/>(Cluster Multi-Leader)")]:::dbLeader
    end

    LeaderA <==>|"All-to-All Async Replication<br/>(CRDT + Version Vectors)"| LeaderN
```

---

## 4. Decisões Arquiteturais e Componentes

### Decisões Principais

**Multi-Leader (Topologia *All-to-All*)**
- **+** Permite líderes ativos em diferentes regiões geográficas, mantendo latência de escrita local `< 50 ms` e maior throughput global.
- **+** Garante alta disponibilidade e tolerância à queda completa de um datacenter regional.
- **-** Aumenta a complexidade de rede, sincronização assíncrona e manutenção de consistência entre líderes.
- **-** Exige mecanismos explícitos para preservar a ordem causal dos eventos (*write overtaking*) e resolver escritas concorrentes.

**Abordagem Offline-First (Cliente)**
- **+** Mantém uma cópia local dos dados (SQLite/IndexedDB) em cada dispositivo, garantindo baixa latência na UI e *Read-Your-Writes* nativo no mesmo aparelho.
- **+** Permite operação contínua sem internet, com sincronização assíncrona em *background* via *Sync Engine* (troca de deltas/logs).
- **-** Aumenta a complexidade da modelagem de dados no cliente e exige tratamento explícito de conflitos ao reconectar.

**CRDT + Version Vectors (+ Siblings)**
- **+** CRDTs permitem mesclagem automática e convergente de edições concorrentes em estruturas previsíveis (colunas, tags, movimentação de cartões) sem perda silenciosa de dados.
- **+** *Version Vectors* rastreiam causalidade sem depender de relógios físicos (*clock skew*), evitando que respostas cheguem antes das perguntas.
- **+** Conflitos ambíguos em texto livre são preservados como *siblings* e resolvidos na camada de aplicação/UI.
- **-** Aumenta o tamanho dos metadados trafegados e armazenados (exige restringir o vetor aos líderes regionais ou aplicar *pruning* de clientes inativos).
- **-** Aumenta a complexidade na aplicação para renderizar e resolver *siblings*.

### Demais Componentes

- **Global Router / API Gateway:** Roteia requisições com base na **afinidade de região do usuário (*User Home Region*)**, garantindo que múltiplos dispositivos do mesmo usuário (ex.: celular no 4G e desktop no Wi-Fi) caiam na mesma região principal para preservar *Cross-Device Read-Your-Writes*. *Trade-off:* pode aumentar temporariamente a latência caso o usuário viaje até que sua *Home Region* seja migrada.
- **Metadata Store (Redis — Escopo Regional):** Armazena `user_id -> last_write_lsn` referente ao **LSN local do Líder daquela região**, permitindo que o *Sync Server* valide se um *Follower* já aplicou a última escrita do usuário antes de servir uma leitura. *(Nota: o catch-up de novos followers é responsabilidade nativa do motor de replicação do banco via snapshot + WAL.)*
- **DB Router / Proxy (L7):** Realiza *Read/Write Splitting* ciente da topologia (*Service Discovery*) e *connection pooling*. Garante **Monotonic Reads** direcionando leituras de um mesmo usuário sempre ao mesmo *Follower* via `hash(user_id)` e faz **fallback para o Leader** caso `follower_lsn < last_write_lsn`.
- **Nota de Resiliência (Failover Regional):** Em caso de queda do *Leader* regional, a promoção de um *Follower* (ou desvio de tráfego para outra região) exige invalidação do `last_write_lsn` em cache no *Metadata Store* e *fallback* temporário de leituras para o novo líder, mitigando inconsistências de sequência de log e *split-brain*.

---

## Análise da GEM Principal Engineer DDIA

### Pontos Positivos (Onde foi muito bem)

- **Levantamento de requisitos antes de desenhar (postura sênior):** Antes de propor qualquer componente, foram levantadas perguntas essenciais de produção — SLA de convergência (*bounded staleness*), importância da ordem causal durante falhas e impacto de negócio/UX na resolução de conflitos offline.
- **Leitura clara dos trade-offs de topologia:** Análise precisa dos gargalos entre *Leaderless* (disponibilidade sem ordem global natural), *Multi-Leader Circular* (ordem preservada, mas ponto único de falha na cadeia) e *All-to-All* (alta tolerância a falhas, porém sujeito a *write overtaking*).
- **Honestidade intelectual e capacidade de pivotar:** Em vez de defender abordagens frágeis por apego (como LWW com timestamp físico ou *round-robin* nas leituras), os pontos de trava foram reconhecidos e os modelos mentais corretos foram integrados de forma coerente no desenho final.
- **Comunicação visual e documentação de trade-offs:** O diagrama e a documentação estruturam com clareza contexto, arquitetura e prós/contras explícitos de cada escolha (como o custo de crescimento de metadados nos *Version Vectors* + *CRDTs*).

### Pontos Cegos e Ajustes Identificados

1. **Fronteira entre *Leaderless* e *Offline-First*:** Inicialmente, a cópia local offline do cliente foi associada ao modelo *Leaderless*. No DDIA, clientes offline com banco local são um caso extremo de **Multi-Leader** (cada dispositivo atua como um líder desconectado sincronizando assincronamente), enquanto *Leaderless* (estilo Dynamo) trata de quóruns ($n, w, r$), *read repair* e *anti-entropy* entre nós de servidor.
2. **Armadilha do *Last Write Wins* (LWW) com relógios físicos:** Ao simplificar conflitos com roteamento por chave + LWW por timestamp, abre-se brecha para *clock skew* e perda silenciosa de dados quando há *failover*, mudança de região ou edição offline.
3. **Efeitos sutis de *Replication Lag* na leitura:** A primeira versão com *round-robin* nos *followers* e *GeoDNS* puro deixava dois furos clássicos: quebra de **Monotonic Reads** (ler de um *follower* atualizado e depois de um atrasado) e quebra de **Cross-Device Read-Your-Writes** (celular no 4G e desktop no Wi-Fi caindo em regiões ou réplicas diferentes).
4. **Precisão de escopo nos componentes auxiliares:** No texto inicial do board, atribuiu-se ao Redis (camada de aplicação) o controle de LSN "global" e o *catch-up* de novos *followers*. Na prática, o LSN é local ao WAL de cada líder e o *catch-up* é nativo do motor de banco de dados.
5. **Cenário de *Failover* Regional:** A queda do *Leader* regional requer atenção especial a *split-brain* e à invalidação do `last_write_lsn` armazenado no Redis, já que a sequência do log do novo líder difere da anterior.

### Pontos de Revisão no Livro (DDIA — Capítulo 5)

- **Handling Node Outages (pág. 156):** Revisar *failover* automático vs. manual, *split-brain* e descarte de escritas não replicadas quando o líder antigo retorna.
- **Problems with Replication Lag (pág. 161):** Foco especial em *Reading Your Own Writes* (cenário *cross-device*), *Monotonic Reads* e *Consistent Prefix Reads*.
- **Multi-Leader Replication Topologies & Conflict Resolution (págs. 171–177):** Fixar a diferença entre evitar conflitos (*conflict avoidance*) e resolver conflitos (CRDTs, *siblings* e por que LWW perde dados).
- **Quorums for Reading and Writing (pág. 179):** Revisar por que $w + r > n$ não garante automaticamente *read-your-writes* nem *monotonic reads* na prática (incluindo *sloppy quorums* e *hinted handoff*).
- **Detecting Concurrent Writes & Version Vectors (págs. 184–192):** Consolidar a relação *happens-before* vs. operações concorrentes e o uso de *causal context*.

### Demais Comentários e Próximos Passos

O exercício demonstrou ótima base de arquitetura e maturidade para raciocinar sob pressão. O próximo salto é internalizar os mecanismos de **consistência de leitura** e **detecção de concorrência sem relógios físicos** para que apareçam de forma natural já na primeira iteração do desenho.

- **Próximo passo sugerido:** Evoluir a arquitetura do *TaskSync* para o **Capítulo 6 (Particionamento)**, definindo estratégia de *sharding*, mitigação de *hot spots*, índices secundários (locais vs. globais) e rebalanceamento de partições.
