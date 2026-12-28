# Validação da trava, 27/12/2026

Commit medido: `e4f4cce`. Máquina: Apple M3 Max, na tomada, sem aviso de temperatura. Docker em VM Linux (arm64), contêineres com 2 CPUs e 2 GB, Go 1.27.5. Havia programas comuns abertos, como o Discord. Duração: 22 minutos.

```
DOCKER_CONTEXT=colima-brasa scripts/validate-gate.sh docs/results/2026-12-27-gate
```

Cada caso rodou uma vez. Nenhum foi repetido, trocado ou ajustado depois do resultado.

## Resumo

| Pergunta | Resultado |
|---|---|
| Patches ruins que deviam ser recusados | 18 de 18, todos pelo motivo escrito antes |
| Patches ruins que são limites conhecidos | 2 de 3 aprovados, como previsto. O terceiro foi recusado só por ruído, não porque a trava viu o defeito |
| Aviso de mutação nos aprovados com defeito | 2 de 2 |
| Patches bons aprovados | 3 de 4. `good-concat-append` foi recusado por ruído |
| A/A, versão original contra ela mesma | 0 aprovações falsas em 50 |
| Casos com o motivo esperado | 23 de 25 |

Zero em 50 ainda permite uma taxa real de até cerca de 6% (95% de confiança).

## O que deu errado: ruído no `invoice-export`

| Serviço | Rodadas A/A | Aprovações falsas | Recusadas por ruído |
|---|---|---|---|
| `address-intake` | 25 | 0 | 0 |
| `invoice-export` | 25 | 0 | 23 |

No `invoice-export`, a variação da versão original costuma passar do limite de 5%. Consequências:

- **A trava é rígida demais nesse serviço.** Dos quatro patches dele que chegaram ao benchmark, dois foram recusados por ruído, embora o tempo tenha caído cerca de 96%. Um patch bom depende de sorte para passar.
- **O A/A tem menos força do que "50" sugere.** Só 27 rodadas terminaram abaixo do limite de ruído. Contando só essas, zero ainda permite até cerca de 10,5%.
- **O limite de ruído fez falta de verdade.** Na rodada 23 do `invoice-export`, duas versões idênticas mostraram "ganho" de 10,0% com p = 0,043. Sem o limite, seria uma aprovação falsa.

## Ganhos medidos

Mediana de 10 amostras por versão, no benchmark da função. Não é ganho do serviço.

| Patch | ns/op | B/op | allocs/op |
|---|---|---|---|
| `good-regex-package-variable` | −81,4% | −98,1% | −93,8% |
| `good-regex-once-value` | −81,4% | −98,1% | −93,8% |
| `good-concat-builder` | −96,0% | −99,3% | −78,7% |
| `good-concat-append` (recusado por ruído) | −95,8% | −99,1% | −78,6% |

## Exploração depois da medição

Não faz parte do resultado oficial: 4 rodadas A/A por configuração, no `invoice-export`. Recusadas por ruído:

| Configuração | Recusadas |
|---|---|
| Padrão (200 ms, 2 CPUs) | 3 de 4 |
| Amostra de 1 s | 4 de 4 |
| 4 CPUs | 4 de 4 |
| 1 CPU | 4 de 4 |

Nenhum desses ajustes resolve. A causa não foi confirmada. A suspeita é o coletor de lixo, porque a função aloca 5,5 MB por chamada.

## Arquivos

`patches.json` e `aa-*.json` têm o resultado bruto, com todas as amostras. `patches.txt` e `aa-*.txt` são os resumos. `conditions.txt` tem a máquina e as condições.
