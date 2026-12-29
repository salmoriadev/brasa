# Prompts para trocar de ferramenta

A rotina completa está em `passagem.md`. Antes de colar, pare todas as sessões da ferramenta que está saindo. Estes textos só valem como autorização quando o Arthur os cola na conversa.

## Claude → Codex (colar no Codex, na pasta ~/Developer/brasa)

Cole a abertura uma vez. Depois mande as tarefas na mesma conversa, uma por vez.

```text
Você vai continuar o Brasa, que estava no Claude. As sessões do Claude estão paradas.

Leia AGENTS.md, CLAUDE.md, docs/passagem.md, docs/ESTADO.md, docs/decisoes.md e docs/avaliacao.md. Rode bash scripts/estado.sh e siga "Ao assumir o trabalho" de docs/passagem.md. Depois me diga em poucas linhas como o projeto está e espere a tarefa.

Em toda tarefa:
- Trabalhe em uma branch própria, com PR em rascunho desde o primeiro push. Faça commit e push a cada parte pronta, porque o limite pode acabar sem aviso.
- Número só se for medido. Publique também o resultado ruim. Não mude regra ou limite para melhorar uma nota já dada.
- No fim, rode make check, revise o diff, atualize docs/ESTADO.md e me explique em português simples o que mudou e o que ficou sem provar. Depois pare.

Autorizo, só no repositório salmoriadev/brasa: criar branches e PRs, dar push, fazer o merge do PR da tarefa que eu mandar, depois de revisado e com make check passando, e fechar a issue dela.

Não autorizo sem me perguntar: gastar dinheiro, usar API paga, criar qualquer coisa na AWS, instalar programas, tornar o repositório público, mexer em outro repositório, fazer merge em brasa-examples, apagar branch ou worktree que você não criou, nem push forçado.

O CI do GitHub está bloqueado por cobrança: vale o make check local, e não diga que o CI passou. No Docker, use só DOCKER_CONTEXT=colima-brasa. Commits, issues e PRs só no meu nome, sem trailer nem rodapé de nenhuma IA. Nada pessoal, de vaga ou de carreira no repositório, nas issues ou nos PRs.
```

### Tarefa 1: alarme falso da concat-loop

```text
Tarefa: descobrir se o limite de 2% da concat-loop acusa código correto. Leia docs/calibracao.md e docs/results/2026-12-29-rules-2/README.md.

Crie em examples/ um serviço de calibração limpo que, a cada requisição, junta textos curtos dentro de um laço, como uma chave de mapa, sem que o texto cresça. Com testes e carga fixa. Escreva o resultado esperado em commit antes de coletar. Colete 3 vezes com examples/collect-linux.sh e rode as regras.

Se a regra não acusar, registre a parcela medida e feche a questão em docs/decisoes.md. Se acusar, mude a regra para exigir que o texto cresça no laço (x += y, x = x + y ou x = y + x, também em campo e em valor de mapa), com testes, e confira que as 12 coletas de calibração continuam certas. Rodar os conjuntos examples/eval e examples/eval2 serve só para achar regressão: as notas de 5 de 12 e 11 de 12 não mudam.
```

### Tarefa 2: fluxo completo sem AWS (issue 16)

```text
Tarefa: issue 16, com o texto atual dela no GitHub. Leia também docs/arquitetura.md e a decisão 62.

Ligue coletor, fila e analisador no k3d, com emuladores locais de S3 e SQS e o DynamoDB Local. Os adaptadores passam nos testes de internal/store/storetest e se recusam a iniciar sem um endereço explícito, para nunca chegarem à AWS por engano. Use credenciais falsas. Um comando deve criar o cluster, rodar, derrubar o coletor e o analisador no meio, contar perdas e duplicatas e apagar só o que criou.

Autorizo baixar as imagens dos emuladores, até duas. Antes de baixar, confira na documentação atual que são gratuitas e mantidas e me diga quais são, a origem e o tamanho.
```

### Tarefa 3: projetos abertos (parte da issue 18)

```text
Tarefa: rodar as regras em 3 projetos abertos em Go que não têm relação com o Brasa. Primeiro me mostre os 3 projetos, com o motivo, a licença e o commit exato, e espere meu ok para baixar.

Depois do ok, registre a lista em commit antes de rodar as regras, para não escolher pelo resultado. Clone em .tmp/, que o Git ignora. Rode o código deles só em contêiner, sem credenciais, com rede apenas para baixar dependências. Gere os perfis com os benchmarks que o projeto já tem.

Leia o código de cada achado e classifique: desperdício real, alarme falso ou não dá para saber. Publique em docs/results/ com comandos e limites. Um benchmark não é o serviço real, e isso precisa estar escrito. Não abra issue nem PR neles e não copie o código deles para o repositório.
```

### Tarefa 4: medições com o Mac livre (parte da issue 18)

Mande só quando for sair: Mac na tomada, tampa aberta e nada pesado aberto, por pouco mais de 1 hora.

```text
Tarefa: o Mac está livre e na tomada agora. Confira isso antes de começar e pare se não for verdade. Rode uma medição de cada vez.

1. Peso da coleta: siga test/load/README.md. Piloto de 20 pares, número de pares fixado em commit e medição final uma única vez. Se passar de 1 hora, me pergunte antes. Publique como sair, inclusive "inconclusivo".
2. IA contra patch fixo: nos dois serviços de exemplo com defeito corrigível, passe os dois tipos de patch pela mesma trava. Informe aprovados, ganho, tokens, tempo e quanto custaria pelo preço de tabela. Use gemini-3.6-flash só na cota gratuita e só com o código de exemplo. A chave está no Keychain, como explica docs/ESTADO.md: nunca a mostre. Se a cota acabar, pare e registre.

Publique em docs/results/ e atualize a tabela de docs/avaliacao.md. O que não foi medido fica como "não medido".
```

### Tarefa 5: README e demonstração (issue 19)

Deixe por último.

```text
Tarefa: issue 19. Escreva o README em inglês para alguém entender o Brasa em três minutos: problema, como funciona, resultados, limites e como rodar. Todo número aponta para a pasta dele em docs/results/. Mostre a nota de 5 de 12 junto da de 11 de 12, escreva "simulated" junto de 1,000 services e diga que nada rodou na AWS.

Crie uma demonstração de até 3 minutos que rode de um clone limpo, sem chave de API. Teste em uma pasta nova. Revise segredos, dados pessoais e licença no histórico inteiro do Git e me traga a lista do que achar. Não torne o repositório público.
```

## Codex → Claude (colar em uma sessão nova do Claude, na mesma pasta)

```text
Você vai continuar o Brasa, que estava sendo feito no Codex. O Codex está parado. Seja a sessão coordenadora a partir de agora.

Leia CLAUDE.md, docs/passagem.md, docs/ESTADO.md e os outros arquivos de docs/. Rode bash scripts/estado.sh e siga "Ao assumir o trabalho" de docs/passagem.md.

Antes de alterar qualquer coisa, me diga em poucas linhas o que está pronto, o que está pela metade e o que vai fazer primeiro. Depois continue sem esperar resposta, a não ser que haja risco de perder trabalho.

Termine primeiro o que está aberto e siga o plano, com sessões em paralelo, uma por issue. Não retome as sessões antigas do Claude: elas não sabem o que o Codex fez. As ondas 0 a 4 terminaram; a ordem do que falta está em "Próximo passo" de docs/ESTADO.md.

Autorizo, só no repositório salmoriadev/brasa: criar issues, branches e PRs, dar push, terminar a issue 18 e fazer o merge dos PRs dela depois de revisados e com make check passando. Depois dela, pare e me pergunte.

Não autorizo sem me perguntar: começar outra issue, fazer merge em brasa-examples, instalar programas, tornar o repositório público, gastar dinheiro, usar API paga, criar qualquer coisa na AWS ou em outro repositório, apagar branch ou worktree que você não criou, nem push forçado.

Commits, issues e PRs só no meu nome, sem trailer nem rodapé de nenhuma IA. Nada pessoal no repositório, nas issues ou nos PRs. Faça commit e push a cada parte pronta, porque o limite pode acabar sem aviso.
```

## Se der tempo de avisar antes de o limite acabar (serve nos dois)

```text
Vou trocar de ferramenta. Pare de começar coisas novas, siga "Ao parar" de docs/passagem.md, peça o mesmo às sessões abertas e me mostre a saída de bash scripts/estado.sh.
```
