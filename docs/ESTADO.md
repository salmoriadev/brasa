# Estado

- **Com quem está:** Claude
- **Onda:** 3, repetindo a validação com a regra do ganho claro
- **Atualizado em:** 27/12/2026

## Em andamento

Nada. Resultado da trava em `docs/results/2026-12-27-gate/README.md`.

## Próximo passo

Rodar `DOCKER_CONTEXT=colima-brasa scripts/validate-gate.sh docs/results/2026-12-27-gate-2` com o Mac na tomada e publicar, sem mudar regra nem motivo esperado depois. Em seguida, onda 4.

## Esperando o Arthur

O Mac na tomada e, depois, o início da onda 4.

## Cuidados para quem assumir

- Docker: use só o perfil `brasa` do Colima (`colima start brasa --activate=false`) com `DOCKER_CONTEXT=colima-brasa`. O perfil `default` é de outro projeto: ligá-lo sobe contêineres que não são do Brasa.
- Os números das issues no GitHub são os mesmos do plano. Os PRs vêm depois do 19.
