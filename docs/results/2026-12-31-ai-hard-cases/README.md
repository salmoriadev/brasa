# A IA onde o patch fixo não funciona, 31/12/2026

**Dos 10 defeitos que o patch fixo não corrigiu, a IA corrigiu 7, falhou em 1 e
2 ficaram sem medir**, porque a cota gratuita acabou. O patch fixo corrigiu 6 de
16. Com os dois, são 13 de 16.

Na [primeira comparação](../2026-12-29-ai-vs-fixed/README.md), com dois defeitos
simples, a IA não trouxe vantagem. Aqui trouxe: ela resolve formas que o patch
fixo não conhece.

O [plano](PLAN.md) e os scripts entraram em commit antes de cada rodada. Os casos
são todos os 16 defeitos de `regex-hot` e `concat-loop` das duas avaliações das
regras, escritos antes e para outra pergunta.

## Resultados

Mediana de 10 amostras por versão, no benchmark da função. Não é ganho do
serviço.

### Patch fixo: 6 de 16

| Aprovado | Tempo |
|---|---:|
| [`sitemap`](run-1/sitemap-fixed.txt) | −93,94% |
| [`vitals`](run-1/vitals-fixed.txt) | −93,03% |
| [`recipes`](run-1/recipes-fixed.txt) | −85,99% |
| [`tracks`](run-1/tracks-fixed.txt) | −83,97% |
| [`labels`](run-1/labels-fixed.txt) | −67,07% |
| [`slugs`](run-1/slugs-fixed.txt) | −24,82% |

Nos outros 10 ele não escreveu patch, por não conhecer a forma do código. Antes
desta medição eram 5 de 16: o `recipes` só passou depois da correção que procura
a função em volta de uma closure ([decisão 76](../../decisoes.md)).

### IA: 7 dos 10 restantes

Foram planejadas 3 propostas por caso.

| Caso | Aprovadas / respondidas | Tempo | Alocações |
|---|---:|---:|---:|
| `coupons` | 3 / 3 | [−98,70%](run-1/coupons-ai-1.txt), [−98,67%](run-2/coupons-ai-2.txt), [−98,80%](run-1/coupons-ai-3.txt) | −100% |
| `customs` | 1 / 1 | [−95,73%](run-1/customs-ai-1.txt) | −100% |
| `orgchart` | 2 / 2 | [−69,65%](run-1/orgchart-ai-1.txt), [−66,85%](run-2/orgchart-ai-2.txt) | −95,02% |
| `timetable` | 1 / 1 | [−55,33%](run-1/timetable-ai-3.txt) | −63,55% |
| `auditlog` | 1 / 1 | [−54,37%](run-2/auditlog-ai-2.txt) | −86,91% |
| `contacts` | 2 / 2 | [−26,47%](run-1/contacts-ai-1.txt), [−28,95%](run-1/contacts-ai-2.txt) | −100% |
| `genes` | 1 / 1 | [−9,23%](run-1/genes-ai-1.txt) | −98,66% |
| `receipts` | **0 / 1** | [sem diferença significativa](run-1/receipts-ai-2.txt) | −0,10% |
| `routing` | não medido | | |
| `subtitles` | não medido | | |

Das 30 propostas, 12 tiveram resposta e 11 foram aprovadas. As outras 18 nunca
tiveram resposta do provedor, em nenhuma das duas rodadas.

- **[Primeira rodada](run-1/):** 9 respondidas, 8 aprovadas. Das 21 sem resposta,
  18 pararam na cota, 2 no provedor fora do ar e 1 no tempo limite.
- **[Segunda rodada](run-2/):** pediu de novo só essas 21. Foram 3 respondidas e 3
  aprovadas. As outras 18 pararam na cota até o fim dos 100 minutos do plano.

## Por que o `receipts` falhou

O texto cresce em um campo, e o laço está em outra função. Corrigir exige mudar o
tipo e quem o usa. **O Brasa só mostra à IA uma função e só aceita mudanças nela**,
mais declarações novas no pacote. Com esse limite, ela trocou a montagem da linha,
que não era o problema, e a trava recusou: o ganho não apareceu e a medição variou
demais (`benchmark_noisy`).

O mesmo limite pesa no `auditlog`: o melhor lugar para compilar as expressões é o
construtor, que a IA não vê. Ela criou um cache global.

## A trava aceitaria alguma correção?

Sim, nos três casos sem patch aprovado. Estas [referências](reference/) foram
escritas depois, por um assistente de IA que via o pacote inteiro e os testes.
**Não contam para a IA medida aqui.** Os arquivos dizem `fixed` como autor porque
a trava só tem duas opções.

| Caso | Trava | Tempo |
|---|---|---:|
| [`routing`](reference/routing.txt) | aprovado | −90,24% |
| [`subtitles`](reference/subtitles.txt) | aprovado | −83,01% |
| [`receipts`](reference/receipts.txt) | aprovado | −74,29% |

## Revisão dos patches aprovados

**Feita por um assistente de IA, pendente da revisão de uma pessoa.** A trava só
conhece o que os testes cobrem.

| Caso | O que a revisão achou |
|---|---|
| `contacts`, `genes`, `timetable` | Nenhum problema |
| `customs` | Cache global. As chaves vêm só do código, então não cresce sem limite |
| `auditlog` | Cache global que nunca esvazia. Neste serviço são 4 campos fixos, mas `NewRedactor` é pública: com campos variáveis, cresceria sem limite. **Pediria mudança no PR** |
| `coupons` | Uma campanha com expressão inválida passa a falhar ao criar o verificador, e não no primeiro uso. Nenhum teste cobre isso, e a mutação não rodou |
| `orgchart` | Com nível negativo, o original quebra e o novo não. Nenhum teste cobre isso |

## Quanto custa

- 4.570 tokens de entrada e 33.203 de saída, com o raciocínio incluído. Pelo preço
  de tabela de 29/12/2026, **US$ 0,128 no total e US$ 0,012 por patch aprovado**.
- De 17 a 212 segundos por resposta, com as esperas por novas tentativas.
- As chamadas foram feitas para a cota gratuita, sem gasto esperado. A conta de
  cobrança do provedor não foi consultada.

## Limites

- **Não é uma taxa de acerto.** São 12 respostas, e quatro dos sete casos
  resolvidos têm só uma.
- Os defeitos são pequenos e foram criados para este projeto. Um serviço real tem
  funções maiores e testes piores.
- A IA não foi medida nos 6 casos que o patch fixo resolve.
- **O Mac saiu da tomada durante a segunda rodada.** As medições do `auditlog` e do
  segundo `orgchart` foram na bateria, e a do `coupons` pode ter sido
  ([condições](run-2/conditions.txt)). O plano pedia tomada. As referências também
  rodaram na bateria. Cada medição compara as duas versões na mesma sessão. Nada
  foi repetido.
- O plano cita 11 recusas do patch fixo. Esse número é de antes da correção da
  closure.

## Arquivos

Os `.json` têm as amostras, os patches e os tokens. Os `.txt` têm os resumos. Os
códigos de saída estão em `exits.txt`, e na segunda rodada há uma linha por
tentativa.
