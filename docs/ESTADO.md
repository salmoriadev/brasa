# Estado

- **Com quem está:** Claude
- **Onda:** 4, com o código integrado e faltando provas que dependem do Arthur
- **Atualizado em:** 27/12/2026

## Pronto na onda 4

| Issue | PR | Situação |
|---|---|---|
| 10 | 30 | Fechada. Patches fixos e do Gemini |
| 11 | 28 | Fechada. Testada só com servidor falso |
| 12 | 29 | Fechada. Passa no DynamoDB Local; nada rodou na AWS |
| 13 | 27 | **Aberta.** Falta coletar de 5 serviços em um cluster e derrubar o líder |

`brasa propose` e `brasa publish` ligam proposta, trava e PR.

Em 27/12/2026, nos dois serviços de exemplo com defeito corrigível, os dois patches fixos e os dois do `gemini-3.6-flash` passaram na trava. Foi uma execução de cada, com o Mac na bateria: prova que o caminho funciona e não serve como resultado publicado. O modelo padrão, `gemini-3.8-flash`, respondeu 503 nas duas execuções tentadas.

## Próximo passo

1. Primeiro PR real, com o GitHub App.
2. Teste do coletor em cluster, com `deploy/helm/cluster-test.sh`. Antes, ligar um armazenamento em `cmd/collector/sink.go` e criar nos serviços de exemplo uma opção para o endereço do `pprof`, que hoje só abre em `127.0.0.1`.
3. Issues 14 (analisador) e 15 (`cpu-throttled`).

## Esperando o Arthur

- GitHub App instalado só no repositório de exemplo: Contents e Pull requests em leitura e escrita, sem webhook.
- Escolher o repositório de exemplo.
- Autorizar a instalação do `k3d`.

## Cuidados para quem assumir

- Docker: use só o perfil `brasa` do Colima (`colima start brasa --activate=false`) com `DOCKER_CONTEXT=colima-brasa`. O perfil `default` é de outro projeto: ligá-lo sobe contêineres que não são do Brasa.
- A chave do Gemini está no Keychain, com o nome `brasa-gemini`. Passe em `GEMINI_API_KEY` só para o comando que a usa.
- O teste do DynamoDB só roda com `BRASA_DYNAMODB_ENDPOINT`. Sem ela, é pulado.
- Os números das issues no GitHub são os mesmos do plano. Os PRs vêm depois do 19.
