# Estado

- **Com quem está:** Claude, desde 30/12/2026
- **Onda:** 6. Issue 18 concluída, avaliação. Issue 19 concluída: README, demonstração e revisão para publicar
- **Atualizado em:** 30/12/2026

## Laboratório AWS

Base no PR 52. Conexão #53, limites #54, recursos #55 e simulador #56. Contrato em [aws-contract.md](aws-contract.md). A fase 1 usa apenas emuladores e respostas locais.

[Piloto local](results/2026-12-30-storage-pilot/): com 10 e com 1.000 serviços simulados, nenhuma perda ou duplicata, com um coletor e um worker mortos no meio, e nenhum recurso sobrou. Custo estimado na AWS de no máximo US$ 0,01 e US$ 0,33. Uma execução de cada.

[Piloto na AWS](results/2026-12-30-aws-pilot/): autorizado pelo Arthur e executado em 30/12/2026 com 10 serviços simulados. Nenhuma perda ou duplicata. A primeira limpeza não confirmou a exclusão da tabela, a segunda confirmou que nada sobrou. O defeito foi corrigido com teste, mas a correção ainda não rodou na AWS.

**Falta:** o teste com 1.000 serviços, que exige outra autorização do Arthur, um identificador novo e a política atualizada para ele. A credencial do login dura cerca de 15 minutos: renove antes de começar. A main exige PR atualizado e o check `ci` verde.

## Medições com o Mac livre

PR 44, parte final da issue 18.

- [Peso da coleta](results/2026-12-29-overhead/final/): rodada **inválida pela própria regra**, com 17 de cerca de 2,72 milhões de pedidos não enviados. A meta de 2% não foi comprovada. O p99 observado subiu 35,2%, cerca de 0,5 ms, durante a coleta. Não foi repetida.
- [IA contra patch fixo](results/2026-12-29-ai-vs-fixed/): 2 de 2 fixos e 6 de 6 da IA aprovados, com o mesmo ganho. Nestes dois casos, a IA não trouxe vantagem. O Mac saiu da tomada durante a segunda metade.
- [IA nos casos difíceis](results/2026-12-31-ai-hard-cases/): dos 10 defeitos que o patch fixo não corrigiu, a IA corrigiu 7, falhou em 1 e 2 ficaram sem medir. A revisão dos patches aprovados foi feita por IA e espera a do Arthur.

## Ruído fora do alvo

[Simulação da decisão 70](results/2026-12-30-noise-rule/), PR 67. A regra nova detectou mais ganhos com as mesmas 3 aprovações falsas em 16.000 casos, mas deixou passar mais pioras pequenas. Falta validar em medições reais. A releitura do Thanos não muda a recusa original.

## Avaliação em projetos abertos

[PR 68](https://github.com/salmoriadev/brasa/pull/68), decisão 71. A trava seleciona os testes pelo grafo de importações das duas versões e mostra os pacotes excluídos. O resultado anterior do Thanos é da trava que executava o módulo inteiro.

[Thanos](results/2026-12-30-thanos/), 30/12/2026: o Brasa achou expressões regulares compiladas a cada métrica e escreveu a correção sem IA. Ela foi mais rápida em todas as medições, mas a trava recusou, por ruído e por testes que já falham no isolamento. Nada foi enviado ao projeto. As próximas entregas estão em [limites.md](limites.md).

[PR 43, parte da issue 18](results/2026-12-29-open-source/). Os 21 benchmarks em 10 pacotes de Chi, Goldmark e Miniflux rodaram sem falha. Nenhum achado de `regex-hot` ou `concat-loop`. Os dois de `gc-pressure` são inconclusivos e precisam de revisão humana. Nenhum caso de dados insuficientes. Um clone limpo reproduziu os 10 relatórios.

## Pronto na onda 5

| Issue | PR | Situação |
|---|---|---|
| 14 | 31 | Fechada. Analisador e relatório da frota, testados com armazenamento em memória e arquivos |
| 15 | 32 | Fechada. No k3d com carga, acusou os dois serviços limitados (76,4% e 99,7% dos períodos), não acusou o que tem folga (0,0%) e respondeu "dados insuficientes" para o sem limite. É uma execução, que prova o funcionamento e não calibra a regra |
| 16 | 41 | Fechada. [Fluxo local no k3d](results/2026-12-29-flow/), com Moto e DynamoDB Local. Em cada uma das duas execuções sob carga, 3 coletas enviadas e gravadas, 1 reentrega, nenhuma perda ou duplicata observada |
| 17 | 33 | Fechada. Simulador de frota, 17 serviços de avaliação e script do `k6`. Com 1.000 serviços simulados, duas execuções, com o coletor e os workers parados no meio: nenhuma perda, duplicata ou mensagem morta. Fila em memória e tudo em um processo, então não prova a queda de um processo nem o SQS |

O coletor e o analisador trocam mensagens no cluster local. Para repetir, use `DOCKER_CONTEXT=colima-brasa deploy/helm/flow-test.sh`. O teste começa a contar no envio e não cobre falha dos emuladores nem AWS.

[Frota com emuladores](results/2026-12-29-simulated-fleet/), PR 42. Duas execuções com 1.000 serviços simulados cada, Moto e DynamoDB Local novos. Em ambas, 1.250 ocorrências esperadas e encontradas, 8 reentregas, nenhuma perda, duplicata ou mensagem morta. O coletor e os workers param dentro de um só processo, sem SIGKILL. Na passagem interrompida de cada execução, 3 envios cancelados pelo cliente chegaram à fila.

## Pronto na onda 4

| Issue | PR | Situação |
|---|---|---|
| 10 | 30 | Fechada. Patches fixos e do Gemini |
| 11 | 28 | Fechada. Abriu o primeiro PR real em 28/12/2026; repetir o comando não duplicou |
| 12 | 29 | Fechada. Passa no DynamoDB Local; nada rodou na AWS |
| 13 | 27 | Fechada. Em um cluster k3d de 3 nós, coletou CPU e memória de 5 serviços. Com o nó do líder congelado, outra réplica assumiu em 16 s e coletou dos 5. O líder antigo voltou e parou. Duas execuções |

`brasa propose` e `brasa publish` ligam proposta, trava e PR.

O primeiro PR real tem o patch do `gemini-3.6-flash` para o `address-intake`. No commit `1731ec2` do `brasa-examples`, duas medições deram -80,78% e -80,85% de tempo no `BenchmarkParse`. O PR mostra a segunda. As duas foram com o Mac na bateria.

Em 27/12/2026, nos dois serviços de exemplo com defeito corrigível, os dois patches fixos e os dois do `gemini-3.6-flash` passaram na trava. Foi uma execução de cada, com o Mac na bateria: prova que o caminho funciona e não serve como resultado publicado. O modelo padrão, `gemini-3.8-flash`, respondeu 503 nas duas execuções tentadas.

## Calibração

Issue 34 fechada: limites refeitos com perfis de contêiner Linux, pela conta de `docs/calibracao.md`. `regex-hot` e `concat-loop` foram de 5% para 2%, e `gc-pressure` de 10% para 15%. A segunda avaliação (issue 35, fechada), com 17 serviços novos, em Linux, deu **11 de 12, sem alarme falso**: meta atingida. A primeira, no macOS, deu 5 de 12. Os limites antigos dariam a mesma nota na segunda; leia as ressalvas em `docs/results/2026-12-29-rules-2/`. Dados em `docs/results/2026-12-29-calibration/`.

O [controle de chaves curtas](results/2026-12-29-stock-total/) deu alarme falso nas três coletas. A `concat-loop` agora exige acumulação no laço, com o mesmo limite de 2% (decisão 63). Sem alertas nos três perfis após a correção. As 12 coletas originais continuam certas e as notas não mudaram.

O [PR 40](https://github.com/salmoriadev/brasa/pull/40) corrigiu a regressão do PR 39 em somas de várias linhas. A regra voltou a detectar a acumulação com o custo em qualquer uma das três linhas testadas. Os achados de `eval` e `eval2` não mudaram.

## Próximo passo

1. Arthur revisa o [primeiro PR real](https://github.com/salmoriadev/brasa-examples/pull/1) e decide sobre o merge.
2. O repositório é público desde 29/12/2026: [`revisao-publicacao.md`](revisao-publicacao.md).

## Esperando o Arthur

- Tirar do App as permissões Actions, Checks e Code quality, que ele não usa. A instalação já está limitada ao `brasa-examples`.
- Conferir a classificação dos dois alertas dos projetos abertos.

## Cuidados para quem assumir

- Só o Arthur faz merge de PR no `brasa-examples`.
- Docker: use só o perfil `brasa` do Colima (`colima start brasa --activate=false`) com `DOCKER_CONTEXT=colima-brasa`. O perfil `default` é de outro projeto: ligá-lo sobe contêineres que não são do Brasa.
- O GitHub App já existe, e a chave dele está em `~/.config/brasa/github-app.pem`, fora do repositório. O `brasa-examples` é privado e não tem o texto que revela os defeitos: não o copie para lá.
- A chave do Gemini está no Keychain, com o nome `brasa-gemini`. Passe em `GEMINI_API_KEY` só para o comando que a usa.
- O teste do coletor em cluster leva cerca de 2 minutos e apaga o que cria: `ALLOW_IMAGE_PULLS=1 DOCKER_CONTEXT=colima-brasa deploy/helm/cluster-test.sh`. Os serviços ficam sem carga, então ele prova a coleta e não a detecção.
- O teste dos limites de CPU em cluster é `deploy/helm/throttling-test.sh`, com as mesmas variáveis. Não rode os dois ao mesmo tempo: a carga de um atrapalha o outro.
- O teste do DynamoDB só roda com `BRASA_DYNAMODB_ENDPOINT`. Sem ela, é pulado.
- Os números das issues no GitHub são os mesmos do plano. Os PRs vêm depois do 19.
