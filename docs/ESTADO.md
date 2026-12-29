# Estado

- **Com quem está:** Claude
- **Onda:** 5, com as issues 14 e 15 prontas. A 17 também. Falta a 16 (AWS)
- **Atualizado em:** 29/12/2026

## Pronto na onda 5

| Issue | PR | Situação |
|---|---|---|
| 14 | 31 | Fechada. Analisador e relatório da frota, testados com armazenamento em memória e arquivos |
| 15 | 32 | Fechada. No k3d com carga, acusou os dois serviços limitados (76,4% e 99,7% dos períodos), não acusou o que tem folga (0,0%) e respondeu "dados insuficientes" para o sem limite. É uma execução, que prova o funcionamento e não calibra a regra |
| 17 | 33 | Fechada. Simulador de frota, 17 serviços de avaliação e script do `k6`. Com 1.000 serviços simulados, duas execuções, com o coletor e os workers parados no meio: nenhuma perda, duplicata ou mensagem morta. Fila em memória e tudo em um processo, então não prova a queda de um processo nem o SQS |

O analisador já usa `cpu-throttled`. O coletor e ele ainda não trocam mensagens: a fila de verdade vem na issue 16.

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

Issue 34 fechada: limites refeitos com perfis de contêiner Linux, pela conta de `docs/calibracao.md`. `regex-hot` e `concat-loop` foram de 5% para 2%, e `gc-pressure` de 10% para 15%. Isso ainda não tem nota: falta a issue 35. Dados em `docs/results/2026-12-29-calibration/`.

## Próximo passo

1. Arthur revisa o [primeiro PR real](https://github.com/salmoriadev/brasa-examples/pull/1) e decide sobre o merge.
2. **Issue 35, parte A:** criar o conjunto de avaliação novo. Use uma conversa **nova**, com o prompt "Criar os serviços da segunda avaliação" de `docs/prompts-passagem.md`. Quem cria não pode ler as regras.
3. **Issue 35, parte B:** depois do merge da A, a coordenadora coleta em Linux e avalia uma única vez, com a saída em commit **antes** de abrir o `ANSWERS.md` novo. Publica a nota ao lado da primeira, que foi 5 de 12. Nenhuma regra ou limite muda entre a A e a B.
4. Medir o peso da coleta com `test/load/overhead/run.sh`, com o Mac na tomada e livre: piloto de 20 pares, fixar o número de pares e só então a medição que vale.
5. Issue 16 (AWS), que precisa da autorização do Arthur.

## Esperando o Arthur

- Tirar do App as permissões Actions, Checks e Code quality, que ele não usa. A instalação já está limitada ao `brasa-examples`.
- Issue 16: conta e orçamento da AWS, e instalar o Terraform.

## Cuidados para quem assumir

- Só o Arthur faz merge de PR no `brasa-examples`.
- Docker: use só o perfil `brasa` do Colima (`colima start brasa --activate=false`) com `DOCKER_CONTEXT=colima-brasa`. O perfil `default` é de outro projeto: ligá-lo sobe contêineres que não são do Brasa.
- O GitHub App já existe, e a chave dele está em `~/.config/brasa/github-app.pem`, fora do repositório. O `brasa-examples` é privado e não tem o texto que revela os defeitos: não o copie para lá.
- A chave do Gemini está no Keychain, com o nome `brasa-gemini`. Passe em `GEMINI_API_KEY` só para o comando que a usa.
- O teste do coletor em cluster leva cerca de 2 minutos e apaga o que cria: `ALLOW_IMAGE_PULLS=1 DOCKER_CONTEXT=colima-brasa deploy/helm/cluster-test.sh`. Os serviços ficam sem carga, então ele prova a coleta e não a detecção.
- O teste dos limites de CPU em cluster é `deploy/helm/throttling-test.sh`, com as mesmas variáveis. Não rode os dois ao mesmo tempo: a carga de um atrapalha o outro.
- O teste do DynamoDB só roda com `BRASA_DYNAMODB_ENDPOINT`. Sem ela, é pulado.
- Os números das issues no GitHub são os mesmos do plano. Os PRs vêm depois do 19.
