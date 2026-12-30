# Escolha antes da simulação, 30/12/2026

A unidade é um patch. Usar compareMetric, Noisy e decide da trava, com os
padrões, inclusive ganho claro e uma única substituição da rodada por ruído.
Não consultar amostras do Thanos até registrar o vencedor.

- A é a regra atual. Toda piora significativa bloqueia e todo tempo conta para ruído.
- B mantém A nos alvos e na memória de todos. Fora do alvo, para tempo,
  dobra o limite de ruído para 10% e usa p < 0,05 / número de tempos fora
  do alvo (Bonferroni) para piora. Além disso veta mediana pelo menos 5%
  mais lenta mesmo sem significância (simetria com o ganho mínimo).
- C é B, mas só permite dispensar o veto original por ruído ou piora se
  houver um ganho válido no alvo com separação total das amostras e ganho
  de pelo menos cinco vezes a dispersão maior desse alvo (decisão 37).
  Sem essa prova mantém os vetos de A além dos de B.

Aplicar cada critério em cada rodada. Ruído tem precedência. Em B e C,
listar no resultado e no PR todo tempo fora do alvo sem melhora significativa
ou acima do limite original, incluindo pioras dispensadas. Ausência de sinal
não prova equivalência. Os limites são escolhas conservadoras a testar.

## Experimento

1.000 tentativas por célula, PCG(70,5), mesmos sorteios para as três regras.
Usar noisyRuns do teste existente, tempos independentes lognormais, desvio
no log de 1%, 3%, 6%, 10% e interrupções em média em 1/20 das amostras.
Dez tempos por versão por rodada. Sem variação de memória.
1, 5, 20 e 72 benchmarks, primeiro como único alvo. Sem mudança (A/A),
ganho só no alvo de 5% ou 20%, e ganho de 20% com piora no segundo de
2%, 5% ou 20% (inaplicável com um só). Contar aceitações em cada caso,
respectivamente erros, detecções e pioras que passaram.

## Escolha

Excluir alternativa com mais erros A/A que A em qualquer célula ou que
aceite qualquer piora de 20%. Entre as restantes exigir mais detecções
totais que A somando os dois ganhos sem piora. Escolher a de mais detecções,
em empate a que aceitar menos pioras de 5%, depois de 2%, depois C.
Se nenhuma servir, manter A. Publicar todas as contagens. Este filtro sobre
simulações finitas não garante taxas populacionais nem representa um Mac real.
