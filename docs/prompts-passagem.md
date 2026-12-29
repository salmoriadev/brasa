# Prompts para trocar de ferramenta

A rotina completa está em `passagem.md`. Antes de colar, pare todas as sessões da ferramenta que está saindo. Estes textos só valem como autorização quando o Arthur os cola na conversa.

## Claude → Codex (colar no Codex, na pasta ~/Developer/brasa)

```text
Você vai continuar o Brasa, que estava sendo feito no Claude. As sessões do Claude estão paradas. Seja a coordenadora a partir de agora.

Leia AGENTS.md, CLAUDE.md, docs/passagem.md, docs/ESTADO.md e os outros arquivos de docs/. Rode bash scripts/estado.sh e siga "Ao assumir o trabalho" de docs/passagem.md.

Antes de alterar qualquer coisa, me diga em poucas linhas o que está pronto, o que está pela metade e o que vai fazer primeiro. Depois continue sem esperar resposta, a não ser que haja risco de perder trabalho.

Termine primeiro o que está aberto e siga o plano, uma issue por vez. Não recomece nem reescreva o que já está na main. As ondas 0 a 4 terminaram; a ordem do que falta está em "Próximo passo" de docs/ESTADO.md.

Autorizo, só no repositório salmoriadev/brasa: criar issues, branches e PRs, dar push, fechar as issues 34 e 35 e fazer o merge dos PRs delas depois de revisados e com make check passando. Depois delas, pare e me pergunte.

Não autorizo sem me perguntar: começar outra issue, fazer merge em brasa-examples, instalar programas, tornar o repositório público, usar API paga, mexer na AWS ou em outro repositório, apagar branch ou worktree que você não criou, nem push forçado.

Commits, issues e PRs só no meu nome, sem trailer nem rodapé de nenhuma IA. Nada pessoal no repositório, nas issues ou nos PRs. Faça commit e push a cada parte pronta, porque seu limite também pode acabar sem aviso.
```

## Codex → Claude (colar em uma sessão nova do Claude, na mesma pasta)

```text
Você vai continuar o Brasa, que estava sendo feito no Codex. O Codex está parado. Seja a sessão coordenadora a partir de agora.

Leia CLAUDE.md, docs/passagem.md, docs/ESTADO.md e os outros arquivos de docs/. Rode bash scripts/estado.sh e siga "Ao assumir o trabalho" de docs/passagem.md.

Antes de alterar qualquer coisa, me diga em poucas linhas o que está pronto, o que está pela metade e o que vai fazer primeiro. Depois continue sem esperar resposta, a não ser que haja risco de perder trabalho.

Termine primeiro o que está aberto e siga o plano, com sessões em paralelo, uma por issue. Não retome as sessões antigas do Claude: elas não sabem o que o Codex fez. As ondas 0 a 4 terminaram; a ordem do que falta está em "Próximo passo" de docs/ESTADO.md.

Autorizo, só no repositório salmoriadev/brasa: criar issues, branches e PRs, dar push, fechar as issues 34 e 35 e fazer o merge dos PRs delas depois de revisados e com make check passando. Depois delas, pare e me pergunte.

Não autorizo sem me perguntar: começar outra issue, fazer merge em brasa-examples, instalar programas, tornar o repositório público, usar API paga, mexer na AWS ou em outro repositório, apagar branch ou worktree que você não criou, nem push forçado.

Commits, issues e PRs só no meu nome, sem trailer nem rodapé de nenhuma IA. Nada pessoal no repositório, nas issues ou nos PRs. Faça commit e push a cada parte pronta, porque o limite pode acabar sem aviso.
```

## Se der tempo de avisar antes de o limite acabar (serve nos dois)

```text
Vou trocar de ferramenta. Pare de começar coisas novas, siga "Ao parar" de docs/passagem.md, peça o mesmo às sessões abertas e me mostre a saída de bash scripts/estado.sh.
```
