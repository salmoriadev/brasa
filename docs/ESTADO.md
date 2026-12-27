# Estado

- **Com quem está:** Claude
- **Onda:** 2, em andamento (a 1 está na `main`)
- **Atualizado em:** 27/12/2026

## Em andamento

| Issue | Branch | PR | O que falta |
|---|---|---|---|
| 6 | `issue-6-analyze` | | Tudo |
| 7 | `issue-7-verify` | | Tudo |
| 8 | `issue-8-patches-mutation` | | Tudo |

## Próximo passo

Revisar e integrar os PRs das issues 6, 7 e 8. Ligar a mutação da issue 8 no comando da 7. Depois, onda 3, com a máquina livre.

## Esperando o Arthur

Nada.

## Cuidados para quem assumir

- Docker: use só o perfil `brasa` do Colima (`colima start brasa --activate=false`) com `DOCKER_CONTEXT=colima-brasa`. O perfil `default` é de outro projeto: ligá-lo sobe contêineres que não são do Brasa.
- Os números das issues no GitHub são os mesmos do plano. Os PRs vêm depois do 19.
