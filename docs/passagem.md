# Passagem entre Claude e Codex

O trabalho alterna entre os dois quando o limite de uso de um acaba. O que vale está no **git e no GitHub**, nunca na memória de uma conversa.

Os prompts prontos para a ida e a volta estão em `prompts-passagem.md`.

## Regra principal

**Só uma ferramenta trabalha por vez.** Antes de trocar, as sessões da outra precisam estar paradas.

## Durante o trabalho

O limite pode acabar sem aviso, então deixe sempre pronto para outro continuar:

1. Commit pequeno a cada parte que funciona, com push da branch da issue.
2. Abra o PR como rascunho no primeiro push. Na descrição, mantenha uma lista: feito, falta, como testar.
3. Parte incompleta vai em commit `wip: ...`, só na branch da issue, nunca na `main`.
4. A coordenadora atualiza `docs/ESTADO.md` ao iniciar uma onda, a cada merge e antes de parar. As sessões de issue não mexem nele: usam o PR.
5. Decisão nova vai para `docs/decisoes.md` na hora.

## Ao assumir o trabalho

1. Rode `bash scripts/estado.sh`. Se ele e `ESTADO.md` divergirem, vale o script.
2. Confirme com o Arthur que a outra ferramenta está parada, se ele ainda não disse.
3. Trate cada worktree com mudança não salva: leia o diff e faça um commit `wip:` na branch dela, depois de checar que não há segredo. **Nunca** use `reset`, `clean`, `stash drop`, `checkout` por cima ou push forçado para "limpar".
4. Rode `make check` na `main` e em cada branch aberta. Não confie no "passou" da conversa anterior.
5. Escreva em `ESTADO.md` que você assumiu e termine primeiro o que está aberto. Só depois comece issue nova.

Não refaça o que já está na `main` nem troque decisão registrada por preferência. Se achar um erro, mostre a evidência.

## Continuar uma branch da outra ferramenta

- As worktrees do Claude ficam em `.claude/worktrees/`. Trabalhe dentro da que já existe: o git não deixa abrir a mesma branch em dois lugares.
- Não apague worktree nem branch que você não criou sem mostrar ao Arthur o que há nela.

## Diferenças

| | Claude | Codex |
|---|---|---|
| Instruções | `CLAUDE.md` | `AGENTS.md`, que aponta para `CLAUDE.md` |
| Paralelo | Sessões por issue, até 4 | Uma issue por vez. Mais de uma só se o Arthur pedir, cada uma em sua worktree |
| Autorizações | O pedido do Arthur na sessão | Também: autorização dada a uma ferramenta não passa para a outra |

A parada no fim da onda 3 e a regra da máquina livre valem para os dois.

## Ao parar

1. Tudo em commit e no GitHub.
2. Cada PR aberto com o que falta.
3. `ESTADO.md` atualizado na `main`, com "Com quem está: livre".
4. `bash scripts/estado.sh` sem mudança não salva nem commit sem push.
5. Contêineres e clusters que você criou, desligados.
