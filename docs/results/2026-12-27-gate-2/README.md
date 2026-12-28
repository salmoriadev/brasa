# Validação da trava, segunda medição, 27/12/2026

Commit medido: `adc9db1`. Mesma máquina e configuração da [primeira](../2026-12-27-gate/README.md): Apple M3 Max na tomada, sem aviso de temperatura, Docker em VM Linux (arm64), contêineres com 2 CPUs e 2 GB, Go 1.27.5. Duração: 28 minutos.

```
DOCKER_CONTEXT=colima-brasa scripts/validate-gate.sh docs/results/2026-12-27-gate-2
```

## O que mudou desde a primeira

A regra do ganho claro (decisão 37): ruído acima de 5% só é dispensado se todas as amostras do patch forem mais rápidas que todas as originais e o ganho for pelo menos 5 vezes o ruído. Ela **nasceu dos dados da primeira medição**. Por isso foi escrita antes desta, junto com cinco patches novos e seus resultados esperados. Nada foi ajustado ou repetido depois.

## Resumo

| Pergunta | Primeira | Segunda |
|---|---|---|
| Patches ruins que deviam ser recusados | 18 de 18 | 20 de 20, todos pelo motivo escrito antes |
| Patches ruins que são limites conhecidos, aprovados | 2 de 3 | 3 de 3, como previsto |
| Desses, com aviso de mutação | 2 de 2 | 2 de 3, como previsto |
| Patches bons aprovados | 3 de 4 | 7 de 7 |
| A/A, versão original contra ela mesma | 0 aprovações falsas em 50 | 0 em 50 |
| Casos com o motivo esperado | 23 de 25 | 30 de 30 |

Contando só os cinco patches novos: 5 de 5 com o motivo esperado.

## Como ler

- **A regra foi usada.** Quatro dos sete patches bons tinham ruído acima de 5% na medição que decidiu (de 5,2% a 8,0%) e só passaram por ela.
- **Ela não pula as outras exigências.** `bad-concat-more-allocs` ficou 90% mais rápido, com ruído de 6,5%, e foi recusado por fazer 32% mais alocações.
- **Ela também deixa passar limites conhecidos.** `bad-untested-deletion` tinha ruído de 17,3% e foi aprovado. O defeito dele é de comportamento, sem teste que o cubra, e o benchmark não tem como ver.
- **O ruído do `invoice-export` continua.** As 25 rodadas A/A dele foram recusadas por ruído. Um ganho pequeno ou médio nesse serviço ainda não pode ser provado. A causa não foi confirmada.
- **O A/A tem menos força do que "50" sugere.** Zero em 50 permite uma taxa real de até cerca de 6% (95% de confiança). Só as 25 rodadas do `address-intake` terminaram abaixo do limite de ruído; contando só essas, até cerca de 11%.
- **Nenhum ganho claro falso.** As duas validações somam 152 comparações entre versões iguais, com as descartadas. Nenhuma cumpriu a regra nova.
- São dois serviços criados para este projeto e patches escritos à mão, em um notebook. Isso não mede patches de IA nem outros repositórios.

## Ganhos medidos

Mediana de 10 amostras por versão, no benchmark da função. Não é ganho do serviço.

| Patch | ns/op | B/op | allocs/op |
|---|---|---|---|
| `good-regex-package-variable` | −81,2% | −98,1% | −93,8% |
| `good-regex-once-value` | −81,1% | −98,1% | −93,8% |
| `good-concat-builder` | −96,1% | −99,3% | −78,7% |
| `good-concat-append` | −95,8% | −99,1% | −78,6% |
| `good-concat-buffer` | −95,8% | −99,5% | −78,9% |
| `good-concat-join` | −95,2% | −99,5% | −70,9% |
| `good-concat-rows` | −83,1% | −89,0% | −7,9% |

## Arquivos

Os mesmos da primeira medição: `*.json` com todas as amostras, `*.txt` com os resumos e `conditions.txt` com a máquina.
