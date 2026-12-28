# Arquitetura

```text
serviços Go no Kubernetes
      │  pprof + métricas de cgroup
      ▼
 coletor (eleição de líder) ───► perfis brutos (S3)
      │                               ▲
      ▼                               │
   fila (SQS) ──► analisador ─────────┘
      │              │
     DLQ             ▼
              achados e estado (DynamoDB)
                     │
                     ▼
   propositor (IA) ──► verificador isolado ──► PR no GitHub
                                               ou recusa registrada
```

## Pastas sugeridas

```text
cmd/brasa/            linha de comando: analyze, verify, propose, publish
cmd/collector/        a partir da etapa 4
cmd/analyzer/         a partir da etapa 4
internal/profile/     leitura e normalização de pprof
internal/rules/       uma regra por arquivo
internal/finding/     achado e impressão digital
internal/fleet/       agrupamento e relatório da frota
internal/analyze/     worker do analisador
internal/collect/     descoberta dos pods, coleta e limites de CPU
internal/verify/      a trava e o isolamento
internal/propose/     interface de IA e implementações
internal/store/       interfaces de perfil, fila e achado
internal/github/      criação de PR
testdata/             perfis e patches de teste
examples/eval/        serviços que só avaliam as regras
test/load/            simulador de frota e peso da coleta
deploy/               Helm e Terraform
```

Crie cada pasta só quando a etapa precisar dela.

## Interfaces trocáveis

| Interface | Local | AWS |
|---|---|---|
| Perfis | Sistema de arquivos | S3 |
| Fila | Memória | SQS com DLQ |
| Achados | Memória; DynamoDB Local nos testes de integração | DynamoDB |
| Proposta | Patch fixo por regra | API do Gemini |

As implementações de uma interface passam pelo mesmo conjunto de testes. O patch fixo também é a base de comparação da IA.

## Dados no DynamoDB

Uma tabela, com um índice que tem chaves próprias:

| Item | PK | SK | Chave no índice |
|---|---|---|---|
| Achado | `FINDING#<impressão>` | `META` | `STATE#<estado>#<parte>` |
| Ocorrência | `FINDING#<impressão>` | `SERVICE#<serviço>` | `SERVICE#<serviço>` |
| Tentativa de patch | `FINDING#<impressão>` | `ATTEMPT#<id>` | Fora do índice |
| Coleta processada | `COLLECTION#<id>` | `META`, com expiração | Fora do índice |

- O índice responde "achados deste serviço" e "achados neste estado". Cada estado se divide em 8 partes, para não criar uma partição quente.
- A ordenação por desperdício ainda não existe. Ela precisa de outro índice.
- Escrita condicional garante que mensagem repetida não duplique achado.
- **Estados:** `open → proposing → verifying → pr_open`, `rejected` ou `failed`. A passagem usa condição sobre o estado anterior e prazo de posse, para outro processo retomar se o dono cair.

## Coletor

- Anotações nos pods: ativar, porta e caminho do `pprof`.
- Um líder por vez, com `Lease`. A queda do líder não pode parar a coleta.
- Limites de duração, tamanho e coletas simultâneas. Atraso aleatório para não coletar tudo junto.
- Falha em um serviço não afeta os outros.
- `pprof` expõe detalhes internos: porta separada, sem rota pública, com NetworkPolicy.
- **CPU limitada:** o coletor não enxerga o cgroup de outro pod, então lê as métricas `container_cpu_cfs_*` do kubelet com `get` em `nodes/metrics`, nunca `nodes/proxy`. O certificado do kubelet é validado, e a credencial só vai para o endereço do nó que está no status do pod.

## Analisador

- Só confirma a mensagem depois de gravar os achados. Queda em qualquer ponto, mensagem repetida ou fora de ordem dão o mesmo resultado.
- Perfil ausente ou estragado vai para as mensagens mortas sem travar as outras.
- `analyzer -profiles <pasta>` imprime o relatório da frota sem fila nem armazenamento.
- Nomes vindos dos perfis não são confiáveis e são escapados antes de ir para o terminal.

## Verificador

1. **Preparação, com rede e sem o patch:** baixa o commit exato e as dependências.
2. **Execução, sem rede e com o patch:** contêiner sem segredos, usuário comum, sistema de arquivos somente leitura com área temporária, sem capabilities, `no-new-privileges`, limite de CPU, memória, processos e tempo. Nunca monta o socket do Docker.
3. **Saída:** resultado em JSON com commit, versão do Go, máquina, comandos, amostras e motivo.

As versões antes e depois rodam na mesma máquina, com os mesmos limites, cada execução em um contêiner novo que só enxerga a própria versão. No benchmark, prefira fixar CPUs (`cpuset`) a limitar por cota, que pausa o processo e distorce o tempo. Quem abre o PR é outro processo, que nunca executa o código do patch.

Contêiner reduz o risco, mas não é uma barreira perfeita. Enquanto o alvo forem repositórios do Arthur, basta. Para código de terceiros, avalie gVisor ou uma VM.

## Ameaças

| Ameaça | Defesa |
|---|---|
| Comentário no código tenta dar ordens à IA | A IA não tem ferramentas nem credenciais, e a trava decide |
| Patch enfraquece testes ou benchmark | Recusa pelo escopo, antes de executar |
| Patch acessa rede ou segredos | Execução sem os dois |
| Patch encerra o processo com sucesso antes dos testes | A lista de testes e benchmarks da versão original precisa aparecer inteira na saída |
| Patch detecta que está em teste ou forja a saída do benchmark | Importações proibidas e limite de linhas reduzem o risco. **Não é eliminado:** o patch roda no mesmo processo que o mede, e por isso o PR sempre passa por revisão humana |
| Patch trava a máquina | Limites de tempo, memória e processos |
| Perfil malformado ou enorme | Limite de tamanho, também após descompactar, e fuzzing do leitor |
| Código sensível enviado à IA | Só o trecho necessário, só de repositórios de exemplo ou abertos |
| Token do GitHub vaza | GitHub App com acesso mínimo e token curto, só no processo que abre o PR |

## AWS (etapa 5)

EC2 pequena com k3s, S3, SQS, DynamoDB e IAM, tudo em Terraform. GitHub Actions entra por OIDC, sem chave fixa. Acesso à máquina pelo Session Manager, sem SSH aberto. Alerta de gasto criado **antes** do resto. k3s em vez de EKS evita a [taxa por cluster](https://aws.amazon.com/eks/pricing/).
