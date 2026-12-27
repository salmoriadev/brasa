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

## Em aberto

| Pergunta | Recomendação | Até |
|---|---|---|
| Nome definitivo | Manter Brasa, após checar conflitos | Etapa 3 |
| Provedor de IA | API da Anthropic, atrás da interface | Etapa 3 |
| Licença | Apache-2.0 | Publicação |
| `kind` ou `k3d` | `k3d`, por usar k3s como na AWS | Etapa 4 |
| Limites das regras | Calibrar com medição | Etapa 1 |
| Isolamento além de contêiner | Só se rodar código de terceiros | Etapa 6 |
