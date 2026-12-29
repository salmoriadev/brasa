# Segunda avaliação das regras, 29/12/2026

**Resultado: 11 de 12 defeitos achados e nenhum alarme falso em 5 serviços limpos. A meta, 10 em 12 com no máximo 1 alarme falso, foi atingida.**

A [primeira avaliação](../2026-12-29-rules/README.md) deu 5 de 12 e continua valendo para as condições dela.

Commit medido: `99cb4af`. Contêineres Linux (arm64) com 2 CPUs, um serviço de cada vez, em Apple M3 Max na tomada, Go 1.27.5. Condições em `profiles/conditions.txt`.

```
DOCKER_CONTEXT=colima-brasa examples/eval2/collect-linux.sh docs/results/2026-12-29-rules-2/profiles
go run ./cmd/analyzer -profiles docs/results/2026-12-29-rules-2/profiles -source examples/eval2 \
  -module backups=github.com/salmoriadev/brasa/examples/eval2   # um -module para cada serviço
```

## Como foi feita

- Os 17 serviços são novos. Quem os escreveu trabalhou em uma sessão instruída a não ler as regras nem os limites, e relatou não ter lido. Viu só títulos de commits, com a nota da primeira avaliação.
- As respostas entraram no Git antes de existir qualquer perfil. Os limites já estavam na `main`.
- A coleta e a análise rodaram uma vez. A saída foi para o GitHub (`cfd130c`) antes de quem avaliou abrir as respostas. Nada mudou depois.

## Nota

| Regra | Achados | Perdidos |
|---|---|---|
| `regex-hot` | 4 de 4: `customs`, `vitals`, `recipes`, `subtitles` | |
| `concat-loop` | 4 de 4: `tracks`, `timetable`, `orgchart`, `genes` | |
| `gc-pressure` | 3 de 4: `subway`, `backups`, `weather` | `thumbnails` |
| **Total** | **11 de 12** | **1** |

Limpos sem nenhum achado: `plates`, `logsearch`, `calendars`, `glossary` e `wildfire`. O `gc-pressure` em `tracks`, `timetable`, `orgchart`, `customs`, `vitals` e `recipes` é sintoma verdadeiro e não conta.

**O que perdeu:** o `thumbnails` cria um objeto minúsculo por pixel, mas o coletor de lixo usou só 5,2% do CPU, abaixo do limite de 15%.

## O que este número não diz

- **A melhora não veio dos limites novos.** Pelas parcelas em `diagnosis.txt`, calculadas depois da nota, os limites antigos (5%, 5% e 10%) também dariam 11 de 12 sem alarme falso. O que mudou foi o ambiente e o conjunto de serviços, e estes dados não separam um do outro.
- **O risco dos 2% não foi testado.** Nenhum dos cinco limpos junta textos curtos em um laço durante as requisições, que é o caso temido em [`calibracao.md`](../../calibracao.md).
- São 12 defeitos escritos para este projeto. Com 11 de 12, a taxa real pode ficar entre cerca de 62% e 99,8% (95% de confiança). Com nenhum alarme em 5, a de alarmes falsos ainda pode chegar a cerca de 45%.
- Em serviços reais o defeito costuma ser uma parte menor do CPU que nestes exemplos.
- É uma coleta por serviço, e este conjunto agora também já foi visto.
