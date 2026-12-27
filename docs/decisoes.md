# Decisões

## Tomadas

| # | Decisão | Motivo |
|---|---|---|
| 1 | Só serviços em Go | `pprof` nativo e benchmarks na ferramenta padrão |
| 2 | Verificador antes da IA | Se a trava não for confiável, o resto não tem valor |
| 3 | A IA não escreve testes nem benchmarks | Quem propõe não pode escrever a própria prova |
| 4 | Sem benchmark existente, sem PR | Prefere perder um ganho a afirmar um que não foi medido |
| 5 | Dois níveis de agrupamento | Biblioteca comum pede um PR; padrão repetido pede vários |
| 6 | Interfaces locais primeiro, AWS na etapa 5 | Desenvolvimento rápido e sem custo |
| 7 | DynamoDB para achados | Consultas conhecidas e escrita condicional |
| 8 | SQS com DLQ | Entrega pode repetir, então o consumo é idempotente |
| 9 | k3s em EC2, não EKS | Mais controle sobre o nó e sem a taxa por cluster |
| 10 | Repositório começa privado | Só fica público com resultado medido e autorização |
| 11 | Testes de mutação no trecho alterado, primeiro como aviso | Teste verde pode não validar nada; ver `motivacao.md` |
| 12 | Contratos na `main` antes das sessões paralelas | Evita versões diferentes da mesma interface |
| 13 | Medição oficial só com a máquina livre | Outras sessões trabalhando distorcem o benchmark |
| 14 | Função em pacote `main` só agrupa entre serviços se o módulo for conhecido | No `pprof`, todo pacote principal aparece como `main.*`. Sem o módulo, serviços diferentes colidiriam |
| 15 | `concat-loop` exige o código-fonte | O perfil não mostra laço. Sem fonte, o resultado é "dados insuficientes" |
| 16 | Cada execução do verificador usa um contêiner novo, com só uma versão | Um patch não pode mexer no binário da outra versão |
| 17 | A lista de testes e benchmarks da versão original é a referência | Um patch que encerra o processo com código 0 não pode passar por "verde" |
| 18 | Patch não pode acrescentar importações perigosas (`net`, `os/exec`, `syscall`, `unsafe`, `testing` e parecidas) | Nenhuma das duas correções precisa delas, e a recusa vem antes de executar |
| 19 | `benchstat` e `govulncheck` entram como `tool` no `go.mod` | Versão fixa e nada instalado na máquina |
| 20 | Limite de ruído de 5%, fixado antes da primeira medição real | Na simulação com ruído de 6%, cai de 2,4% para 0,3% a taxa de aprovações falsas no A/A. Custo: com ruído de 3%, a detecção de um ganho de 20% cai de 100% para 88,5%. Ruído é o intervalo interquartil sobre a mediana do ns/op |
| 21 | A regra "sem troca ruim" não tem tolerância | Um ganho de 84% com 1% a mais em `allocs/op` seria recusado. É rígido de propósito: tolerância é um número a justificar, e ainda não há medição para isso |
| 22 | Diff aplicado sem tolerância de posição, com o mesmo leitor na checagem e na aplicação | O que foi julgado é exatamente o que roda. Diff com número de linha errado é recusado |
| 23 | O commit é lido dos objetos do git, sem `checkout` | Hooks e filtros do repositório não rodam |
| 24 | Importação nova só de uma lista permitida | Lista de proibidos sempre esquece alguém. Arquivo que já importa `os` ainda pode usá-lo: risco aceito, contido pelo isolamento |
| 25 | A impressão digital usa a pilha só entre a chamada cara e a função a corrigir | Trocar o roteador HTTP não cria achado novo |
| 26 | Em perfil de memória, `concat-loop` compara a linha que alocou com o código-fonte | O Go esconde `runtime.concatstring*` nesse perfil |
| 27 | Sem correção para vários benchmarks | Corrigir esconderia pioras. O custo é recusar alguns patches bons por acaso |

## Em aberto

| Pergunta | Recomendação | Até |
|---|---|---|
| Nome definitivo | Manter Brasa, após checar conflitos | Etapa 3 |
| Provedor de IA | API da Anthropic, atrás da interface | Etapa 3 |
| Licença | Apache-2.0 | Publicação |
| `kind` ou `k3d` | `k3d`, por usar k3s como na AWS | Etapa 4 |
| Limites das regras | Calibrar com medição | Etapa 1 |
| Dois programas do mesmo módulo com `main.handler` têm a mesma impressão digital | Incluir a pasta do pacote principal | Etapa 6 |
| Isolamento além de contêiner | Só se rodar código de terceiros | Etapa 6 |
