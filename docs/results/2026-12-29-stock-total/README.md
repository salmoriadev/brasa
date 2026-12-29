# Chaves curtas em laço, 29/12/2026

**A regra a 2% deu alarme falso nas três coletas.** Em `stock-total`, cada
busca monta uma chave de depósito e produto sem reaproveitar a anterior.
O [resultado esperado](../../calibracao.md) entrou no commit `79bbf27`
antes da coleta. A parcela é a CPU amostrada atribuída à concatenação
em `main.inventory.total`, não uma estimativa de economia.

| Coleta | Amostras de concatenação | Parcela da CPU | Antes | Depois |
|---|---:|---:|---|---|
| 1 | 390 | 41,36% | Alarme falso | Limpo |
| 2 | 417 | 44,08% | Alarme falso | Limpo |
| 3 | 416 | 43,97% | Alarme falso | Limpo |

As outras regras de perfil não acusaram nada. Os arquivos `before.json`
e `after.json` em cada pasta mostram os mesmos perfis analisados com
`79bbf27` e `08cd2d6`, respectivamente. O limite ficou em 2%.
A CPU não mudou entre análises. Mudou a interpretação do código.

## Reprodução

Linux arm64, Go 1.27.5, Mac na tomada. Parâmetros em [conditions.txt](conditions.txt).
Para coletar de novo, use uma pasta nova.

```sh
DOCKER_CONTEXT=colima-brasa examples/collect-linux.sh .tmp/stock-profiles stock-total
```

Para repetir a análise, use o binário de cada commit na raiz atual.

```sh
for d in docs/results/2026-12-29-stock-total/stock-total/run-*; do
  go run ./cmd/brasa analyze -service stock-total -source examples/stock-total \
    -cpu "$d/cpu.pb.gz" -heap "$d/heap.pb.gz" -format json
done
go test -race -count=1 ./internal/rules -run 'TestDefaultThresholdsOnCalibrationProfiles|TestIndependentStockKeys'
```

## Regressão e limites

As 12 coletas originais de calibração continuaram com os achados esperados.
Também comparamos a saída JSON dos dois binários com os limites atuais nos
perfis já guardados, sem nova coleta ou nota.

```sh
for set in eval eval2; do
  dir=docs/results/2026-12-29-rules
  if [ "$set" = eval2 ]; then dir=$dir-2; fi
  for d in "$dir"/profiles/*; do
    [ -d "$d" ] || continue
    go run ./cmd/brasa analyze -service "${d##*/}" -source "examples/$set" \
      -cpu "$d/cpu.pb.gz" -heap "$d/heap.pb.gz" -format json
  done
done
```

Só mudou `tariffs` em `eval`. A chave de região e categoria (2,64% de CPU)
disparava a regra a 2% e deixou de disparar. A primeira avaliação usou 5%.
As notas continuam [5 de 12](../2026-12-29-rules/) e [11 de 12](../2026-12-29-rules-2/).

A regra reconhece acumulação pela forma da atribuição. Não prova que a chave
do mapa se repete nem que o texto nunca é zerado entre iterações. Pode perder
acumulação indireta, por exemplo se um temporário guarda o valor anterior.
Este controle não mede a frequência desses casos em outros serviços.

## Regressão do PR 39 em somas de várias linhas

O teste `TestConcatLoopMultiline` entrou em `ca211fb` antes da correção.
Ele atribui o custo a cada linha separadamente em perfis sintéticos de CPU
(`runtime.concatstring3`) e de alocações. Um dos casos é este.

```go
x = x +
    item +
    "\n"
```

A regra do PR 39 perdeu o achado quando o custo caiu na primeira ou na
segunda linha. O mesmo ocorreu com `x` no fim e com `+=`. Ao escolher a menor
expressão que continha a linha, a regra via uma soma parcial que não estava
marcada como acumulação.

Em `2aa988d`, a cadeia de somas passou a ocupar um único intervalo de linhas.
O teste agora detecta a acumulação nas três linhas. Concatenações internas
em argumentos de função e chaves de mapa continuam separadas. Se duas
operações ocupam a mesma linha, o perfil pode não distingui-las.

```sh
go test -race -count=1 ./internal/rules \
  -run 'TestConcatLoopMultiline|TestIndependentStockKeys|TestDefaultThresholdsOnCalibrationProfiles'
```

As três coletas de `stock-total` continuaram sem alerta e as 12 da calibração
mantiveram os resultados esperados. Repetimos a análise de [regressão](#regressão-e-limites)
com `ae1e48c` (PR 39) e `2aa988d`. A saída JSON foi idêntica byte a byte
para os 17 serviços de `eval` e os 17 de `eval2`. Nenhuma nota mudou.
