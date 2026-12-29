# Frota de serviços simulados com emuladores, 29/12/2026

## Plano registrado antes das duas execuções finais

Duas execuções de **1.000 serviços simulados** cada, em sequência, com
Moto e DynamoDB Local novos e vazios em cada execução. O coletor e os
workers param dentro de um só processo, sem SIGKILL. Os emuladores
continuam rodando até o fim de cada execução.

O [piloto](pilot/report.txt) de 40 serviços simulados levou 13 s pelo
[relógio do script](pilot/conditions.txt), incluindo compilação, criação e
remoção dos contêineres. Extrapolar o tempo inteiro dá 13 × 1.000 / 40 =
325 s por execução. É uma estimativa abaixo de 10 minutos, sem garantia
de crescimento linear. Mantemos a meta e os parâmetros padrão.

Cada execução faz três passagens completas e uma interrompida. Os workers
param duas vezes de cada forma, inclusive após gravar e antes de confirmar a
mensagem. Usamos o [contador original](../../../test/load/README.md), sem
reclassificar repetições ou atrasos. Publicaremos as duas saídas e os CSVs
mesmo em caso de falha.

No piloto, o contador registrou 132 envios confirmados e 136 gravações.
Na passagem interrompida, os serviços simulados 00026 a 00029 tiveram
`SendMessage` cancelado no cliente e mesmo assim houve entrega e gravação
([CSV](pilot/details.csv)). O contador inclui esses casos entre os que
ficaram para a próxima passagem. Não houve perda, duplicata ou mensagem
morta pelo critério existente.

## Reprodução

Na raiz, com as imagens locais listadas em `conditions.txt`, use uma pasta
nova por execução.

```sh
export DOCKER_CONTEXT=colima-brasa
test/load/emulators.sh 40 .tmp/simulated-pilot
test/load/emulators.sh 1000 .tmp/simulated-1
test/load/emulators.sh 1000 .tmp/simulated-2
```

## Resultados dos serviços simulados

O plano entrou em `dcf69f9`. As execuções usaram o mesmo código. O commit
`8fc44a4` só acrescentou os dados da primeira. Cada execução usou um par
novo de contêineres, removido no fim. O coletor e os workers param dentro de
um só processo, sem SIGKILL.

| Medida | [Execução 1](run-1/report.txt) | [Execução 2](run-2/report.txt) |
|---|---:|---:|
| Serviços simulados | 1.000 | 1.000 |
| Passagens completas / interrompidas | 3 / 1 | 3 / 1 |
| Paradas do coletor | 1 | 1 |
| Paradas ordenadas / após receber / após gravar antes de confirmar | 2 / 2 / 2 | 2 / 2 / 2 |
| Envios confirmados pelo coletor | 3.492 | 3.492 |
| Primeiras entregas / reentregas | 3.495 / 8 | 3.495 / 8 |
| Gravações novas / repetições recusadas | 3.495 / 2 | 3.495 / 3 |
| Achados somados nas coletas | 4.366 | 4.368 |
| Ocorrências finais esperadas / encontradas | 1.250 / 1.250 | 1.250 / 1.250 |
| Perdas / duplicatas / mensagens mortas | 0 / 0 / 0 | 0 / 0 / 0 |
| Coleta / até a última mensagem | 70,943 s / 143,450 s | 71,214 s / 141,491 s |
| Script completo, incluindo preparação e limpeza | 148 s | 148 s |

### Por que houve mais entregas que envios confirmados

Nas três passagens completas de cada execução, cada serviço simulado teve
um envio confirmado, uma primeira entrega e uma gravação nova por passagem.
Na interrompida, o coletor confirmou 492 envios. Outros 3 já tinham chegado
à fila quando o cliente cancelou a chamada. Todos os 495 foram gravados.
O contador original registra 508 serviços simulados sem confirmação nessa
passagem, incluindo os 3 que chegaram. Não se devem interpretar os 508
como perdas.

O cruzamento dos erros de `SendMessage` com as linhas de `sent=0` e
`recorded=1` identifica os serviços simulados 00493, 00494 e 00495 no
[primeiro CSV](run-1/details.csv) e 00583, 00606 e 00607 no
[segundo CSV](run-2/details.csv). Os serviços simulados que completaram a
passagem interrompida variaram. Nela houve 616 e 618 achados, respectivamente.

### O que voltou depois das paradas

Em cada execução, os 8 IDs com erro de análise causado pelo corte reapareceram
com uma tentativa posterior. Um worker pode ter mais de uma mensagem em
andamento ao parar. Quando a gravação já tinha ocorrido, o DynamoDB Local
recusou a repetição. Os eventos estão em `events.jsonl.gz` em cada pasta,
comprimidos sem alterar o conteúdo. A versão do Go, os identificadores das
imagens e os tempos do script estão em [condições 1](run-1/conditions.txt)
e [condições 2](run-2/conditions.txt).

### Limites

Um servidor HTTP devolve imediatamente perfis reais de quatro exemplos.
Os tempos não representam a coleta de perfis ao vivo. A memória do relatório
exclui os emuladores. Os serviços simulados não fornecem métricas de limitação
de CPU, por isso a regra `cpu-throttled` informou dados insuficientes. O teste
não mede queda do processo, perda dos emuladores, AWS ou publicação de PRs.
