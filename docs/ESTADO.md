# Estado

- **Com quem está:** Claude
- **Onda:** 1, em andamento
- **Atualizado em:** 27/12/2026

## Em andamento

| Issue | Branch | PR | O que falta |
|---|---|---|---|
| 2 | `issue-2-example-services` | | Tudo |
| 3 | `issue-3-profile-rules` | | Tudo |
| 4 | `issue-4-sandbox-scope` | | Tudo |
| 5 | `issue-5-bench-comparison` | | Tudo |

## Próximo passo

Revisar e integrar os PRs das issues 2, 3, 4 e 5. Depois, onda 2.

## Esperando o Arthur

Nada.

## Cuidados para quem assumir

- Docker: use só o perfil `brasa` do Colima (`colima start brasa --activate=false`) com `DOCKER_CONTEXT=colima-brasa`. O perfil `default` é de outro projeto: ligá-lo sobe contêineres que não são do Brasa.
- Os números das issues no GitHub são os mesmos do plano. Os PRs vêm depois do 19.
