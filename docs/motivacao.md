# Por que este problema

O Brasa parte de um problema que o Mercado Livre descreveu em público, no próprio blog de engenharia. Fontes lidas em 27/12/2026.

## O que eles registraram

**1. O problema existe e se repete.** Em [Continuous profiling at Mercado Libre](https://medium.com/mercadolibre-tech/continuous-profiling-at-mercado-libre-turning-flamegraphs-into-fixes-2ee371c32bfd) (11/03/2026), o time de Performance Engineering conta que:

- cuida de cerca de 35 mil microsserviços e vê os mesmos padrões voltarem, como muita alocação de memória e coletor de lixo sem ajuste;
- considera provável que um problema achado em um serviço exista também em outros;
- descreve esses casos como "easy to fix but hard to detect";
- tem entre seus objetivos reduzir latência e custo de computação;
- percebeu que especialistas olhando flamegraphs não dão conta de milhares de serviços.

**2. Eles investiram nisso.** Segundo o mesmo artigo, coletam de 4 a 4,5 milhões de perfis por dia, cobrindo cerca de 90% dos microsserviços em Java e Go da Fury, a plataforma interna. Um motor procura padrões e, em alguns casos, a IA abre o PR sozinha.

**3. PR verde não basta.** Em [Mutation testing at Mercado Libre](https://medium.com/mercadolibre-tech/mutation-testing-at-mercado-libre-from-pilot-to-everyday-guardrail-2ffe0a273f0e) (14/01/2026), o Mercado Envios relata PRs aprovados e com alta cobertura que ainda assim quebraram a produção. A causa eram testes que executavam o código sem validar o comportamento. A resposta foi medir a força dos testes só no trecho alterado, primeiro como aviso e depois como bloqueio.

**4. Eficiência já gera ação automática.** Em [30.000 deployments per day](https://medium.com/mercadolibre-tech/30-000-deployments-per-day-heres-how-we-operate-without-losing-our-minds-0eddc0480fb9) (21/10/2025), contam que a plataforma refaz deploys sozinha quando encontra chance de reduzir recursos e custo.

## A pergunta que sobra

O artigo de profiling explica como o problema é achado e como o PR é aberto. **Não explica como se comprova que cada PR melhorou o serviço, nem o que acontece com a sugestão ruim.** Eles podem ter isso resolvido internamente; o texto só não conta.

Juntando os artigos, a pergunta do Brasa é:

> Quando a IA propõe uma otimização, que prova é suficiente para abrir o PR?

## O que já existe lá e o que o Brasa estuda

| Já descrito por eles | No Brasa |
|---|---|
| Coletar poucos segundos por vez, em um pod eleito | A mesma abordagem, em escala pequena e aberta |
| `pprof` como formato comum | Só Go, para ir fundo na verificação |
| Procurar padrões nos perfis | Agrupamento entre serviços, com as regras publicadas |
| IA abre PR para padrões conhecidos | Trava com testes, benchmark e recusa explicada |
| Testes de mutação no trecho alterado | O mesmo princípio aplicado a patches de IA |
| Não informado nos artigos | Taxa de acerto, recusas e custo publicados |

## Como falar disso

- "Inspirado em artigos públicos do Mercado Livre." Nunca "resolve um problema do Mercado Livre" nem "faz melhor".
- O que é inferência fica marcado como inferência.
- No README: "Independent project inspired by public engineering articles. Not affiliated with Mercado Libre."
- Citar o nome e os links pode. Usar logotipo, código, dado interno ou nome parecido, não.
