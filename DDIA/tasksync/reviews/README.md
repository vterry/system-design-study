# Reviews — Revisões e Soluções Alternativas (`tasksync`)

Esta pasta armazena revisões técnicas (arquitetura DDIA + código Go) e versões alternativas ou corrigidas geradas pelo agente durante o **Modo 3 — Revisão e Fechamento** (skill [`principal-engineer-revisor`](../../../.agents/skills/principal-engineer-revisor/SKILL.md)), para comparação lado a lado com a implementação original do autor.

Os arquivos de produção em `pkg/`, `internal/` e `cmd/` **nunca** são alterados automaticamente pelo agente; todo código de referência da revisão vive isolado aqui.

---

## Regra Obrigatória para Arquivos `.go`

> [!IMPORTANT]
> **Todo arquivo `.go` dentro de `reviews/` DEVE começar exatamente com a build tag `//go:build ignore` na primeira linha** (seguida de uma linha em branco antes de `package ...`).

```go
//go:build ignore

package crdt
```

**Por quê?**
Essa diretiva garante que o compilador Go ignore completamente os arquivos de referência durante `go build ./...`, `go vet ./...` e `go test -race ./...`, evitando conflitos de símbolos duplicados ou interferência no módulo principal.

---

## Convenção de Organização

Cada revisão concluída deve ser salva em um subdiretório nomeado pelo número e nome da tarefa no [`../PROGRESS.md`](../PROGRESS.md):

```text
reviews/
├── README.md
├── 01-02-mv-register/
│   ├── REVIEW.md              # Análise DDIA + Go, trade-offs e prompt NotebookLM
│   └── mv_register_alt.go     # Versão alternativa comentada (com //go:build ignore)
└── 01-03-or-set/
    ├── REVIEW.md
    └── or_set_alt.go
```

Cada diferença relevante nos arquivos alternativos deve conter comentários explicando **o porquê** técnico da mudança (idiomatismo Go, alocação/isolamento, concorrência ou invariante do DDIA).
