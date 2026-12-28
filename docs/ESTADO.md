# Estado

- **Com quem está:** Claude
- **Onda:** 5, com as issues 14 e 15 prontas. Faltam a 16, a 17 e, da onda 4, o primeiro PR real
- **Atualizado em:** 27/12/2026

## Pronto na onda 5

| Issue | PR | Situação |
|---|---|---|
| 14 | 31 | Fechada. Analisador e relatório da frota, testados com armazenamento em memória e arquivos |
| 15 | 32 | Fechada. No k3d com carga, acusou os dois serviços limitados (76,4% e 99,7% dos períodos), não acusou o que tem folga (0,0%) e respondeu "dados insuficientes" para o sem limite. É uma execução, que prova o funcionamento e não calibra a regra |

O analisador já usa `cpu-throttled`. O coletor e ele ainda não trocam mensagens: a fila de verdade vem na issue 16.

## Pronto na onda 4

| Issue | PR | Situação |
|---|---|---|
| 10 | 30 | Fechada. Patches fixos e do Gemini |
| 11 | 28 | Fechada. Testada só com servidor falso |
| 12 | 29 | Fechada. Passa no DynamoDB Local; nada rodou na AWS |
| 13 | 27 | Fechada. Em um cluster k3d de 3 nós, coletou CPU e memória de 5 serviços. Com o nó do líder congelado, outra réplica assumiu em 16 s e coletou dos 5. O líder antigo voltou e parou. Duas execuções |

`brasa propose` e `brasa publish` ligam proposta, trava e PR.

Em 27/12/2026, nos dois serviços de exemplo com defeito corrigível, os dois patches fixos e os dois do `gemini-3.6-flash` passaram na trava. Foi uma execução de cada, com o Mac na bateria: prova que o caminho funciona e não serve como resultado publicado. O modelo padrão, `gemini-3.8-flash`, respondeu 503 nas duas execuções tentadas.

## Próximo passo

1. Instalar o App `brasa-salmoria` no `salmoriadev/brasa-examples` e abrir o primeiro PR real com `brasa publish`. O patch do Gemini para `address.Parse` já passou na trava sobre o commit `1731ec2` desse repositório (-80,78% de tempo; uma execução, com o Mac na bateria).
2. Issue 16 (AWS) e issue 17 (simulador de frota), que ainda precisam da autorização do Arthur.

## Esperando o Arthur

- Tirar do App as permissões Actions, Checks e Code quality, que ele não usa, e instalá-lo só no `brasa-examples`.
- Issue 16: conta e orçamento da AWS, e instalar o Terraform.
- Issue 17: instalar o `k6`.

## Cuidados para quem assumir

- Docker: use só o perfil `brasa` do Colima (`colima start brasa --activate=false`) com `DOCKER_CONTEXT=colima-brasa`. O perfil `default` é de outro projeto: ligá-lo sobe contêineres que não são do Brasa.
- O GitHub App já existe, e a chave dele está em `~/.config/brasa/github-app.pem`, fora do repositório. O `brasa-examples` é privado e não tem o texto que revela os defeitos: não o copie para lá.
- A chave do Gemini está no Keychain, com o nome `brasa-gemini`. Passe em `GEMINI_API_KEY` só para o comando que a usa.
- O teste do coletor em cluster leva cerca de 2 minutos e apaga o que cria: `ALLOW_IMAGE_PULLS=1 DOCKER_CONTEXT=colima-brasa deploy/helm/cluster-test.sh`. Os serviços ficam sem carga, então ele prova a coleta e não a detecção.
- O teste dos limites de CPU em cluster é `deploy/helm/throttling-test.sh`, com as mesmas variáveis. Não rode os dois ao mesmo tempo: a carga de um atrapalha o outro.
- O teste do DynamoDB só roda com `BRASA_DYNAMODB_ENDPOINT`. Sem ela, é pulado.
- Os números das issues no GitHub são os mesmos do plano. Os PRs vêm depois do 19.
