# Etapas

**Estado atual:** ondas 0 a 5 prontas. O [fluxo local](results/2026-12-29-flow/) passou com reinício dos dois processos sob carga. O primeiro PR real está aberto no `brasa-examples`, à espera de revisão. O coletor passou no teste em um cluster local. Na segunda validação, a trava recusou os 20 patches ruins que devia, pelo motivo certo, aprovou os 7 bons e não aprovou nada falso em 50 comparações A/A. Um dos serviços continua com benchmark ruidoso. Ver `results/2026-12-27-gate-2/README.md`.

As etapas dizem o que precisa funcionar. A ordem do trabalho e a divisão entre sessões estão em `plano-paralelo.md`.

| # | Etapa | Pronto quando | Depende do Arthur |
|---|---|---|---|
| 1 | Regras locais | `brasa analyze` lê um `.pprof` e acerta `regex-hot`, `concat-loop` e `gc-pressure` em perfis reais de serviços de exemplo, sem alarme no serviço limpo | Nada |
| 2 | Verificador | `brasa verify` aprova um patch bom, recusa os ruins de `avaliacao.md` pelo motivo certo, avisa quando os testes são fracos e passa no teste A/A | Docker ligado (já há Colima) |
| 3 | Proposta por IA | `brasa propose` gera um patch real que passa na trava e vira PR em repositório de exemplo. Comparado com o patch fixo | Chave da API, limite de gasto, GitHub App e repositório de exemplo |
| 4 | Coleta no Kubernetes local | Coleta de 5 serviços, um líder por vez, queda do líder sem parar a coleta, `cpu-throttled` funcionando e mensagem repetida sem achado duplicado | Autorizar a instalação do `kind` ou `k3d` |
| 5 | Fluxo completo no cluster local | Um comando cria o cluster, liga coletor, fila e analisador, confere o resultado e apaga tudo | Emuladores locais de S3 e SQS |
| 6 | Frota e carga | Agrupamento nos dois níveis e tabela de `avaliacao.md` preenchida com números medidos | Autorizar o gasto do teste e a instalação do `k6` |
| 7 | Apresentação | README com a motivação e as fontes, demo de 3 minutos, decisões revisadas, custo real e repositório público | Revisar e autorizar a publicação |

## Pontos de decisão

- **Fim da etapa 2:** se o benchmark não separar com segurança patch bom de patch ruim, pare e converse. A ideia toda depende disso.
- **Fim da etapa 3:** já dá para mostrar. Vale publicar uma primeira versão antes da etapa 5.

## Ao fim de cada etapa

1. Rode testes com `-race`, `go vet`, linter e `govulncheck`.
2. Demonstre o "pronto quando" com a saída real dos comandos.
3. Atualize o estado acima e `decisoes.md`.
4. Explique ao Arthur as decisões principais e faça de 3 a 5 perguntas de revisão sobre elas.

## Demo final

O serviço sob carga, o mesmo achado em três serviços, o PR com a tabela do benchmark e um patch ruim sendo recusado.
