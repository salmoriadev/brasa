# Especificação

## Problema

Um desperdício simples, como compilar a mesma expressão regular a cada requisição, repete-se em muitos serviços. Achar cada caso exige alguém que saiba ler um flamegraph. Com IA, sugerir a correção ficou barato. O difícil é saber qual sugestão realmente melhora o serviço.

O Mercado Livre descreveu esse problema em público, e o Brasa parte dele. As fontes e o que foi deduzido estão em `motivacao.md`.

## O que a versão mínima faz

1. Descobre serviços Go no Kubernetes por anotação e coleta `pprof` por poucos segundos, em um pod por serviço.
2. Lê quanto cada contêiner foi limitado de CPU.
3. Guarda o perfil bruto e registra os achados.
4. Aplica quatro regras.
5. Agrupa achados da frota e ordena por CPU desperdiçada.
6. Para duas regras, pede um patch à IA.
7. Testa o patch isolado e abre o PR só se ele passar na trava. Senão, guarda o motivo da recusa.

## Regras

| ID | Desperdício | Sinal | Gera patch? |
|---|---|---|---|
| `regex-hot` | Regex compilada em caminho quente | `regexp.Compile` ou `MustCompile` na pilha, fora de inicialização, acima do limite de CPU | Sim |
| `concat-loop` | Concatenação de strings em laço | `runtime.concatstring*` em CPU ou alocação, com acumulação confirmada no código-fonte | Sim |
| `gc-pressure` | Coletor de lixo pesado | Parcela de CPU em funções do coletor acima do limite | Não, só relata |
| `cpu-throttled` | CPU limitada pelo cgroup | Períodos limitados sobre o total, acima do limite | Não, só relata |

- Os limites ficam em configuração. Calibre com serviços limpos e com defeito, e registre o valor escolhido.
- Desde o Go 1.25, `GOMAXPROCS` considera o limite de CPU do cgroup quando o `go.mod` declara 1.25 ou mais. O defeito plantado de `cpu-throttled` precisa levar isso em conta.
- `concat-loop` precisa do código-fonte do serviço. Sem ele, o resultado também é "dados insuficientes".
- Para `concat-loop`, a atribuição no laço deve usar o texto anterior do destino (`x += y`, `x = x + y` ou `x = y + x`), inclusive em campo ou valor de mapa. Montar uma chave independente a cada volta não basta.
- Perfil com poucas amostras resulta em "dados insuficientes", nunca em achado.

## Agrupamento

Há dois níveis, porque são situações diferentes:

- **Mesmo código:** regra, módulo, função e trecho normalizado da pilha iguais. Acontece quando serviços usam a mesma biblioteca. Vira **um** PR na biblioteca.
- **Mesmo padrão:** a mesma regra em funções diferentes. Serve para mostrar a frequência na frota e priorizar. Cada lugar tem o próprio PR.

A normalização remove endereços, números de linha e sufixos de closures e genéricos. Assim, um deploy que só muda linhas não cria achado novo.

No `pprof`, o pacote principal de todo serviço aparece como `main`. Por isso o módulo entra na impressão digital e, quando ele não é conhecido, o nome do serviço entra no lugar.

## A trava

O patch só vira PR se passar em **tudo**, nesta ordem:

1. **Escopo:** mexe só em arquivos `.go` de produção ligados ao achado, dentro do limite de linhas. Tocar em `_test.go`, benchmark, `go.mod`, `go.sum`, `vendor`, CI, diretivas `//go:` ou cgo é recusa automática. Acrescentar importação de rede, processo, sistema, `unsafe` ou `testing` também.
2. **Compila** o módulo e todos os testes e passa no `go vet` nas duas versões.
3. **Testes** passam com `-race` nos pacotes alterados e em quem os importa, direta ou indiretamente, inclusive só pelos testes. A mesma lista vale antes e depois do patch (decisão 71). Se já falhavam antes, o resultado é "repositório sem base confiável". Todo teste que passava antes precisa aparecer e passar depois: código de saída 0 sozinho não basta.
4. **Benchmark já existente** cobre a função. Sem ele, a recusa é "sem benchmark". A IA não escreve o benchmark que vai julgá-la.
5. **Ganho:** pelo menos 10 repetições de cada versão, intercaladas, com p < 0,05 no `benchstat` e melhora mínima de 5% no tempo.
6. **Sem troca ruim:** nenhuma piora significativa (p < 0,05) em memória ou no tempo dos alvos. Fora do alvo, uma mediana de tempo pelo menos 5% maior sempre bloqueia. Piora significativa também bloqueia, com o ajuste abaixo.

**Força dos testes:** gere mutações só nas linhas alteradas e veja se os testes do próprio pacote as detectam. No começo o resultado apenas aparece no PR, como aviso. Vira bloqueio quando for confiável. Avalie o [Gremlins](https://github.com/go-gremlins/gremlins) antes de escrever algo próprio.

Dúvida sobre o ganho no alvo é recusa. Motivos de recusa têm código fixo, para virarem estatística. Não repita o benchmark até passar: no máximo uma nova medição, só por ruído alto, e ela fica registrada. O limite de ruído é fixado antes de medir, e a nova medição substitui a primeira inteira, sem juntar nem escolher amostras.

**Ganho claro:** um benchmark acima do limite de ruído aplicável (por padrão, 5%) só é aceito se **todas** as amostras do patch forem mais rápidas que **todas** as da versão original **e** o ganho for pelo menos 5 vezes o ruído da versão mais barulhenta. Só a recusa por ruído é dispensada: significância, ganho mínimo e "sem troca ruim" continuam valendo.

Com ganho claro, significativo e de pelo menos 5% em um alvo, só nos tempos fora do alvo o limite de ruído sobe para 10% e o p exigido para vetar piora cai para 0,05 dividido pela quantidade desses tempos. O resultado e o PR destacam os que passam de 5% de ruído ou não mostram melhora pelo critério aplicado. [Pioras pequenas podem passar](results/2026-12-30-noise-rule/).

## O PR

Traz o achado, os serviços afetados, o diff, a tabela do benchmark, o ambiente da medição, os testes executados e as limitações. Diz claramente que o patch foi gerado por IA. Uma impressão digital no corpo impede PR duplicado.

## Fora da versão mínima

Outras linguagens, eBPF, painel próprio, merge automático, várias nuvens, EKS, PGO e benchmark escrito por IA.

## Projetos parecidos, para citar no README

[Pyroscope](https://github.com/grafana/pyroscope) e [Parca](https://github.com/parca-dev/parca) coletam e mostram perfis. [Codeflash](https://github.com/codeflash-ai/codeflash) gera otimizações verificadas. [pprof_advisor](https://github.com/joaolaureano/pprof_advisor) mede, aplica e julga em Go, localmente e um pacote por vez. O diferencial do Brasa é partir da frota. Não afirme que é o único: a busca não prova isso.
