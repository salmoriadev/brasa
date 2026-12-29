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
