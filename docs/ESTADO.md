# Estado

- **Com quem está:** Claude
- **Onda:** 3, pronta para medir (0, 1 e 2 estão na `main`)
- **Atualizado em:** 27/12/2026

## Em andamento

| Issue | Branch | PR | O que falta |
|---|---|---|---|
| 9 | `main` | | Rodar `scripts/validate-gate.sh` e publicar em `docs/results/` |

## Próximo passo

Medir com o Mac na tomada e sem programas pesados: `DOCKER_CONTEXT=colima-brasa scripts/validate-gate.sh docs/results/2026-12-27-gate`. Leva cerca de uma hora. Não mudar motivos esperados nem limites depois de ver o resultado.

## Esperando o Arthur

Ligar o Mac na tomada. No fim da onda 3, decidir sobre a onda 4.

## Cuidados para quem assumir

- Docker: use só o perfil `brasa` do Colima (`colima start brasa --activate=false`) com `DOCKER_CONTEXT=colima-brasa`. O perfil `default` é de outro projeto: ligá-lo sobe contêineres que não são do Brasa.
- Os números das issues no GitHub são os mesmos do plano. Os PRs vêm depois do 19.
