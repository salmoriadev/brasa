# Limites e próximos passos

Atualizado em 30/12/2026. Cada item é uma entrega pequena, com o próprio PR. A ordem é a do ganho para o projeto. Quando um item for resolvido, apague a linha e publique o resultado, bom ou ruim.

## Dá para fazer sem gastar

| # | Limite | Próxima entrega | Pronto quando |
|---|---|---|---|
| 1 | Um benchmark instável recusa o patch, mesmo sem passar pelo código alterado. No [Thanos](results/2026-12-30-thanos/), 3 de 72 bastaram | Simular critérios que cobrem ruído só do que decide, antes de medir de novo. Não vale escolher o que aprova o Thanos | A decisão está em `decisoes.md`, com a chance de aceitar um patch sem ganho |
| 2 | A trava roda todos os testes do módulo. Se um falha antes do patch, tudo é recusado, mesmo que o teste não use o código alterado. Foi o que aconteceu no Thanos | Estudar testar só os pacotes que dependem do arquivo alterado e mostrar no PR o que ficou de fora | A decisão está em `decisoes.md`, com o risco, e há teste de um patch que quebra um pacote dependente |
| 3 | O peso da coleta não foi comprovado. A única rodada final foi inválida e o p99 observado subiu 35,2%, cerca de 0,5 ms | Repetir com o Mac livre e na tomada, sem mudar a regra que invalida a rodada | Há uma rodada válida, qualquer que seja o número |
| 4 | Só `regex-hot` e `concat-loop` geram patch | Uma terceira regra, escolhida pelo que aparece em projetos abertos, com calibração e avaliação próprias | Acha o defeito em serviços que não foram usados para calibrar, sem alarme falso |
| 5 | Com 1.000 serviços, uma rodada de coleta leva pelo menos 625 s, pela conta, e o intervalo é de 300 s | Medir a memória do coletor e subir a concorrência | Uma rodada simulada termina dentro do intervalo |
| 6 | Uma queda do armazenamento de mais de cerca de 7,5 minutos manda mensagens boas para a fila de mortas | Um comando que reenvia as mortas | Um teste com emulador derruba o armazenamento, reenvia e não perde nem duplica |
| 7 | Um serviço corrigido continua no relatório | Guardar a última coleta de cada serviço | O relatório separa "corrigido" de "não visto" |
| 8 | A IA empatou com o patch fixo nos dois casos medidos | Medir em casos que o patch fixo não sabe corrigir | A comparação mostra onde a IA ajuda, ou que não ajuda |

## Depende do Arthur

| Limite | O que falta |
|---|---|
| Na AWS, só 10 serviços simulados. A correção da limpeza ainda não rodou lá | Autorizar a execução com 1.000, estimada em no máximo US$ 0,33 |
| Nenhum PR aceito em projeto de outras pessoas | Aprovar o texto antes de qualquer envio |
| Dois alertas de `gc-pressure` sem classificação | Revisar os dois à mão |

## Não muda agora

- Só Go.
- Um contêiner não é uma barreira perfeita: não rode a trava em código em que você não confia.
- Um benchmark prova o ganho em uma função, não no serviço inteiro.
