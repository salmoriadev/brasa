# Queda do coletor e do analisador no k3d, 29/12/2026

Em duas execuções completas, cada uma com um serviço sob carga, o coletor
enviou 3 coletas e o analisador gravou as 3. Houve uma reentrega por execução
e nenhuma duplicação observada. O teste conferiu os perfis de CPU e memória
pelo hash e encontrou `regex-hot` no DynamoDB Local.

## Como repetir

```sh
DOCKER_CONTEXT=colima-brasa deploy/helm/flow-test.sh
```

Mac arm64, Go 1.27.5, k3d 5.9.0 com um nó k3s v1.36.4-k3s1.
Imagens locais `motoserver/moto:5.2.7` (`9d6a02f85c40`) e
`amazon/dynamodb-local:latest` (`6ada631ec7aa`). Os [pré-requisitos e testes
de contrato](../../../deploy/helm/flow.md) ficam junto do comando.

O serviço `address-intake` recebeu a carga fixa de `examples/load` com 8
conexões. Depois da primeira análise, o teste pausou o DynamoDB Local e
esperou uma entrega em andamento na fila. Matou o analisador, retomou o
banco e matou o coletor. Esperou os dois reiniciarem, a segunda tentativa de
entrega e uma nova coleta. Por fim, desativou a coleta e conferiu os dados.

Saída do verificador na primeira execução completa (`9ee2561`):

```text
sent=3 recorded=3 lost=0 unexpected=0 duplicates=0 redelivered=1 pending=0 dead=0 occurrences=2
PASS: both processes restarted under load
```

Na segunda (`115d6cf`), com saída de rede restrita para o analisador e os
emuladores e verificação do código de saída 137 dos dois processos mortos:

```text
sent=3 recorded=3 lost=0 unexpected=0 duplicates=0 redelivered=1 pending=0 dead=0 occurrences=2
PASS: both processes restarted under load
```

## Falhas durante o desenvolvimento

- O primeiro teste de leitura da fila de mortas esperava 3 mensagens e leu
  0. O SDK omitiu o tempo de invisibilidade zero na leitura. A consulta
  anterior escondeu as mensagens. Definir zero na própria fila corrigiu o
  problema. Os contratos de perfis, fila e achados passaram com `-race`
  contra os emuladores.
- A primeira tentativa de criar o ambiente parou antes da carga ao importar
  imagens com `k3s ctr`. O cluster foi removido. A versão instalada usa
  `ctr` diretamente.

## O que foi contado

Perda é um ID que o coletor registrou como enviado e que não tem marca
de conclusão no banco. Uma marca sem envio correspondente também reprova
o teste. Contamos como duplicata uma segunda gravação indicada como nova
para o mesmo ID ou mais de uma ocorrência armazenada para o mesmo par de
serviço e impressão digital. Conferimos os logs anteriores e posteriores
ao reinício e os itens do banco. Os contadores das filas são aproximados.

A medição começa no envio. Não cobre uma coleta interrompida antes de entrar
na fila, perda do nó ou dos emuladores, indisponibilidade prolongada, escala
ou criação de PRs. Não houve execução na AWS.
