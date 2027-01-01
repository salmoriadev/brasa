# Limites e próximos passos

Atualizado em 31/12/2026. Cada item é uma entrega pequena, com o próprio PR. A ordem é a do ganho para o projeto. Quando um item for resolvido, apague a linha e publique o resultado, bom ou ruim.

## Dá para fazer sem gastar

| # | Limite | Próxima entrega | Pronto quando |
|---|---|---|---|
| 3 | O peso da coleta não foi comprovado. A única rodada final foi inválida e o p99 observado subiu 35,2%, cerca de 0,5 ms | Repetir com o Mac livre e na tomada, sem mudar a regra que invalida a rodada | Há uma rodada válida, qualquer que seja o número |
| 4 | Só `regex-hot` e `concat-loop` geram patch | Uma terceira regra, escolhida pelo que aparece em projetos abertos, com calibração e avaliação próprias | Acha o defeito em serviços que não foram usados para calibrar, sem alarme falso |
| 9 | A IA só vê e só muda uma função. No [`receipts`](results/2026-12-31-ai-hard-cases/), o defeito envolvia um campo e outra função, e ela não resolveu | Mostrar também o tipo e quem chama a função, e aceitar mudanças no mesmo arquivo. A trava não muda | Os casos já medidos continuam passando, e a comparação com casos novos é publicada |
| 10 | A cota gratuita deixou 18 das 30 propostas sem resposta. `routing` e `subtitles` nunca foram medidos | Uma rodada nova, com o próprio plano, em outro dia | Cada caso tem pelo menos uma resposta |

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
