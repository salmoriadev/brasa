# Estado

- **Com quem está:** Claude
- **Onda:** 4, em andamento
- **Atualizado em:** 27/12/2026

## Em andamento

| Issue | Branch | PR | O que falta |
|---|---|---|---|
| 10 | `issue-10-propose` | | Tudo |
| 11 | `issue-11-github` | | Tudo |
| 12 | `issue-12-store` | | Tudo |
| 13 | `issue-13-collector` | | Tudo |

## Próximo passo

Revisar e integrar os PRs. Depois ligar proposta, trava e publicação em `cmd/brasa/propose.go`.

## Esperando o Arthur

- Chave do Gemini no Keychain, com o nome `brasa-gemini`.
- GitHub App e repositório de exemplo, para o primeiro PR real.
- Autorizar `kind` ou `k3d` e a imagem do DynamoDB Local, para os testes de integração das issues 12 e 13.

## Cuidados para quem assumir

- Docker: use só o perfil `brasa` do Colima (`colima start brasa --activate=false`) com `DOCKER_CONTEXT=colima-brasa`. O perfil `default` é de outro projeto: ligá-lo sobe contêineres que não são do Brasa.
- Os números das issues no GitHub são os mesmos do plano. Os PRs vêm depois do 19.
