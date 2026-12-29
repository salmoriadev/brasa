# Plano de desenvolvimento em paralelo

Uma sessão **coordenadora** prepara a base, cria as issues, inicia as sessões, revisa e integra. Cada sessão de desenvolvimento cuida de **uma** issue, na própria worktree e branch, e termina em um PR.

## Ondas

Uma onda só começa quando os PRs da anterior estão na `main`. Dentro da onda, ninguém mexe no arquivo do outro.

| Onda | Issues | Sessões ao mesmo tempo |
|---|---|---|
| 0. Base | 1 | Nenhuma: a coordenadora faz |
| 1. Peças | 2, 3, 4, 5 | 4 |
| 2. Montagem | 6, 7, 8 | 3 |
| 3. Prova da trava | 9 | Nenhuma: a coordenadora faz, com a máquina livre |
| **PARADA** | O Arthur decide se continua | |
| 4. IA e coleta | 10, 11, 12, 13 | 4 |
| 5. Fluxo completo e nuvem | 14, 15, 16, 17 | 4 |
| 6. Números e apresentação | 18, 19 | Nenhuma |

## Issues

Números deste plano, não os do GitHub. Ao criar cada issue, use os números reais nas dependências.

| # | Etapa | Título | Pasta própria | Depende de | Pronto quando |
|---|---|---|---|---|---|
| 1 | 1 | Project foundation and shared contracts | Raiz, `cmd/brasa/main.go`, `internal/finding/types.go`, `internal/rules/types.go`, `internal/verify/types.go` | — | `make check` passa, contratos definidos, subcomandos existem como esboço |
| 2 | 1 | Example services, load and real profiles | `examples/`, `testdata/profiles/` | 1 | Três serviços com defeito e um limpo, com testes e benchmarks. Perfis reais gerados por um comando repetível |
| 3 | 1 | Profile reader, fingerprint and rules | `internal/profile/`, `internal/finding/`, `internal/rules/` | 1 | Três regras testadas com perfis gerados nos próprios testes. Impressão digital estável quando só as linhas mudam. Fuzzing do leitor |
| 4 | 2 | Isolated runner and patch scope check | `internal/verify/sandbox/`, `internal/verify/scope/` | 1 | Sem rede, sem segredos e com limites, provado por teste. Recusa os arquivos proibidos |
| 5 | 2 | Benchmark comparison | `internal/verify/bench/` | 1 | Execução intercalada e decisão estatística testada com amostras conhecidas: ganho, piora, empate e ruído |
| 6 | 1 | `brasa analyze` end to end | `cmd/brasa/analyze.go` | 2, 3 | Acerta os três defeitos em perfis reais e não acusa o limpo. Saída em texto e JSON |
| 7 | 2 | `brasa verify` pipeline | `cmd/brasa/verify.go`, `internal/verify/*.go` | 4, 5 | Junta as etapas da trava, com motivo fixo para cada recusa |
| 8 | 2 | Bad patch suite and mutation signal | `testdata/patches/`, `internal/verify/mutation/` | 2, 4 | Todos os patches ruins e bons de `avaliacao.md` existem, com o motivo esperado. A mutação roda só nas linhas alteradas |
| 9 | 2 | Gate validation | `docs/results/`, `scripts/` | 6, 7, 8 | Patches ruins, patches bons e teste A/A medidos, com os comandos para repetir |
| 10 | 3 | Patch proposer: fixed baseline and AI | `internal/propose/`, `cmd/brasa/propose.go` | 9 | O mesmo conjunto de testes para as duas implementações, com teto de gasto |
| 11 | 3 | Pull request publisher | `internal/github/` | 9 | PR com a tabela de prova, sem duplicar, testado com servidor falso |
| 12 | 4 | Storage contracts: memory, files and DynamoDB Local | `internal/store/` | 9 | Os mesmos testes passam em todas. Mensagem repetida não duplica achado |
| 13 | 4 | Kubernetes collector with leader election | `cmd/collector/`, `internal/collect/`, `deploy/helm/` | 9 | Coleta de 5 serviços e continua após a queda do líder |
| 14 | 4 | Analyzer worker and fleet grouping | `cmd/analyzer/`, `internal/fleet/` | 12 | Agrupa nos dois níveis e sobrevive a queda no meio do trabalho |
| 15 | 4 | CPU throttling rule | `internal/rules/`, `internal/collect/`, `cmd/collector/`, `deploy/helm/`, `examples/quote-limited/` | 13 | Acusa o serviço limitado e não acusa o que tem folga |
| 16 | 5 | Full flow in the local cluster, with S3 and SQS emulators | `internal/store/aws/`, `cmd/collector/`, `cmd/analyzer/`, `deploy/helm/` | 12 | Coletor e analisador trocam mensagens no k3d, sem perda nem duplicata. Nada na AWS |
| 17 | 6 | Fleet simulator and load tests | `test/load/`, `examples/eval/`, `internal/analyze/`, `cmd/analyzer/` | 12, 13 | Gera 1.000 serviços simulados e conta perdas e duplicatas. Cria os 12 serviços com defeito e 5 limpos da avaliação, sem usá-los para calibrar |
| 18 | 6 | Evaluation report | `docs/results/` | 10 a 17 | Tabela de `avaliacao.md` preenchida com números medidos |
| 19 | 7 | README, demo and publication review | `README.md`, `docs/` | 18 | Demo de 3 minutos e revisão antes de tornar público |

## Contratos da onda 0

Definidos e na `main` **antes** de abrir qualquer sessão, porque todas dependem deles:

- **`Finding`:** regra, serviço, módulo, função, arquivo, linha, pilha normalizada, impressão digital, parcela de CPU ou memória e amostras.
- **`Patch`:** diff, achado de origem e autor (fixo ou IA).
- **`Result` da trava:** aprovado ou não, código do motivo, etapas executadas, amostras e ambiente.
- **Interfaces:** executor isolado, comparador de benchmark e verificador de escopo.
- **Arquivos compartilhados:** só a coordenadora altera `go.mod`, `go.sum`, `Makefile`, CI, contratos e `docs/`. As dependências previsíveis entram já na onda 0. Quem precisar de outra pede no relatório.

**Antes da onda 4**, a coordenadora também põe na `main` os contratos de armazenamento, fila, proposta e publicação de PR, porque as issues 10 a 13 rodam juntas e dependem deles. **Ao fim da onda 4**, ela liga proposta, trava e publicação em `cmd/brasa/propose.go`.

Os arquivos `types.go` são sempre da coordenadora, mesmo dentro da pasta de uma issue.

Se um contrato estiver errado, a sessão para e avisa. Não cria versão própria.

## Regras das sessões

1. Uma issue, uma worktree, uma branch (`issue-<n>-<assunto>`), um PR com `Closes #<n>`.
2. Altera só a pasta própria da issue.
3. Roda `make check` antes do PR e cola a saída no texto.
4. Não faz merge, não inicia outras sessões e não muda o plano.
5. O relatório final diz o que ficou pronto, o que não foi verificado e o que precisa da coordenadora.
6. Contêineres e clusters levam o número da issue no nome, com portas livres escolhidas na hora. Cada sessão remove apenas o que criou.
7. Docker só pelo perfil `brasa` do Colima, com `DOCKER_CONTEXT=colima-brasa`. Testes que precisam dele levam a etiqueta de compilação `integration` e rodam com `make test-integration`.

## Regras da coordenadora

1. No máximo 4 sessões ao mesmo tempo.
2. Lê o diff e roda os testes de cada PR. O relatório da sessão não é prova.
3. Integra um PR por vez, em ordem de dependência. Atualiza a branch seguinte e roda `make check` de novo.
4. **Benchmark que vira resultado só roda com a máquina livre**, sem outra sessão trabalhando. Medição feita durante a onda serve apenas para testar o código.
5. Ao fim de cada onda, atualiza `etapas.md` e `decisoes.md`, resume para o Arthur em português e faz de 3 a 5 perguntas de revisão.

## CI

O CI de repositório privado está bloqueado por cobrança na conta do GitHub (visto em 27/12/2026). Enquanto isso, vale o `make check` local, com a saída no PR. CI que não rodou nunca é descrito como verde.
