# Avaliação das regras, 29/12/2026

**Resultado: 5 de 12 defeitos achados e nenhum alarme falso em 5 serviços limpos. A meta de 10 em 12 não foi atingida.**

Commit medido: `91e0d8a`. Apple M3 Max, macOS, Go 1.27.5, na bateria (18% no início) e com outros programas abertos. Os serviços rodaram direto no macOS, um de cada vez, com `GOMAXPROCS=2` e 5 s de CPU. Condições completas em `conditions.txt`.

```
examples/eval/collect-profiles.sh
go run ./cmd/analyzer -profiles .tmp/eval-profiles -source examples/eval \
  -module auditlog=github.com/salmoriadev/brasa/examples/eval   # um -module para cada serviço
```

A coleta e a análise rodaram uma vez. A saída entrou no Git (`11b6501`) antes de o arquivo de respostas ser aberto nesta avaliação. Nenhuma regra, limite ou serviço mudou depois.

## Nota

| Regra | Achados | Perdidos |
|---|---|---|
| `regex-hot` | 0 de 4 | `auditlog`, `routing`, `coupons`, `contacts` |
| `concat-loop` | 3 de 4: `labels`, `sitemap`, `slugs` | `receipts` |
| `gc-pressure` | 2 de 4: `stock`, `sessions` | `nearby`, `prices` |
| **Total** | **5 de 12** | **7** |

Limpos sem nenhum achado: `postal`, `badges`, `tariffs`, `search` e `masks`. Como `ANSWERS.md` prevê, `gc-pressure` em `auditlog`, `labels`, `receipts` e `sitemap` é sintoma verdadeiro do defeito e não conta como acerto nem como erro.

## Por que perdeu

Diagnóstico feito **depois** da nota, com os mesmos perfis e quase sem limite (`diagnosis.txt`, feito por `diagnosis.go.txt`). Não muda a nota.

| Serviço | Parcela medida | Limite | Motivo |
|---|---|---|---|
| `auditlog` | 4,99% | 5% | Função certa, abaixo do limite |
| `routing` | 4,06% | 5% | Função certa, abaixo do limite |
| `coupons` | 3,20% | 5% | Função certa, abaixo do limite |
| `contacts` | 0,43% | 5% | Função certa, custo muito pequeno |
| `nearby` | 8,79% | 10% | Abaixo do limite |
| `prices` | 6,90% | 10% | Abaixo do limite |
| `receipts` | não se aplica | 5% | Limite da regra: ela só olha o laço dentro da função que concatena, e aqui ele está em quem a chama |

- Em seis dos sete, a regra viu o desperdício e o limite o cortou. Só `receipts` é um defeito que ela não enxerga.
- Nestes 17 serviços, de 73% a 94% do CPU amostrado caiu em chamadas de sistema e threads. Nos três serviços com defeito usados para calibrar foi de 59% a 66%. Quanto maior essa parte, menor a parcela de qualquer defeito.
- **Hipótese, não medida:** em um contêiner Linux essa parte seria menor, e as parcelas dos defeitos, maiores.

## O que este número não diz

- São 12 defeitos escritos para este projeto, não uma amostra de serviços reais. Quem os criou podia ler as regras.
- Com 5 serviços limpos, nenhum alarme falso ainda permite uma taxa real de até cerca de 45% (95% de confiança).
- É uma coleta por serviço. `auditlog` ficou a uma amostra do limite: outra coleta poderia dar 6 de 12, o que também não atinge a meta.
- Baixar os limites agora e refazer a conta com estes serviços daria uma nota inflada. Este conjunto já foi visto: serve para aprender, não para uma nova nota sem viés.
