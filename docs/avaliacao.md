# Avaliação

As metas abaixo são hipóteses. Só o que for medido entra no README, com data, commit, máquina e comando para repetir.

| Pergunta | Como medir | Meta |
|---|---|---|
| Acha os problemas certos? | 12 serviços com defeito plantado e 5 limpos | Pelo menos 10 de 12, no máximo 1 alarme falso |
| Funciona fora do laboratório? | 2 ou 3 projetos abertos em Go, sem abrir PR neles | Relatar acertos e erros |
| O benchmark se engana? | A/A: a mesma versão contra ela mesma, 50 vezes (25 em cada serviço com patch) | Nenhuma aprovação. Zero em 50 ainda permite uma taxa real de até cerca de 6% (95% de confiança), e isso é dito junto do número |
| A trava funciona? | Patches ruins de propósito | Todos com o resultado escrito antes. 20 dos 23 devem ser recusados, pelo motivo certo; os outros 3 são limites conhecidos (abaixo) |
| A trava é rígida demais? | Patches bons conhecidos | Informar quantos foram recusados |
| A IA vale a pena? | IA contra patch fixo, nos mesmos casos | Publicar os dois, mesmo se a IA perder |
| Quanto custa? | Tokens, tempo e valor por PR aprovado | Informar |
| Pesa no serviço? | k6 com e sem coleta, intercalado | Aumento do p99 abaixo de 2% |
| Aguenta escala? | Emissores simulados com perfis reais | 1.000 serviços simulados, sem perda |
| Sobrevive a falhas? | Matar coletor e analisador durante a carga | Nenhum achado perdido, nenhum PR duplicado |

## Medido até agora

| Pergunta | Resultado | Onde |
|---|---|---|
| Acha os problemas certos? | Em Linux: **meta atingida**, 11 de 12, nenhum alarme falso em 5 | `results/2026-12-29-rules-2/` |
| O mesmo, na primeira vez, no macOS | **Meta não atingida:** 5 de 12, nenhum alarme falso em 5 | `results/2026-12-29-rules/` |
| Funciona fora do laboratório? | Chi, Goldmark e Miniflux, 10 pacotes. Nenhum achado de `regex-hot` ou `concat-loop`, 2 de `gc-pressure` inconclusivos e nenhum caso de dados insuficientes. Benchmark não representa o serviço real. Classificação por IA, pendente de revisão | [Perfis e análise](results/2026-12-29-open-source/) |
| O benchmark se engana? A trava funciona? É rígida demais? | 0 em 50; 20 de 20 recusados; 7 de 7 bons aprovados | `results/2026-12-27-gate-2/` |
| A IA vale a pena? | **Nestes dois casos, não trouxe vantagem.** Passaram 2 de 2 patches fixos e 6 de 6 do `gemini-3.6-flash`, com o mesmo ganho. Defeitos simples, e o Mac saiu da tomada durante a segunda metade | [Resultados](results/2026-12-29-ai-vs-fixed/) |
| E onde o patch fixo não funciona? | **Trouxe vantagem.** Em 16 defeitos, o patch fixo corrigiu 6. Dos outros 10, a IA corrigiu 7, falhou em 1 e 2 ficaram sem medir, por causa da cota gratuita. 11 de 12 propostas respondidas passaram. Revisão dos patches feita por IA, pendente de uma pessoa. Parte na bateria | [Resultados](results/2026-12-31-ai-hard-cases/) |
| Quanto custa? | 6 propostas da IA: 3.804 tokens de entrada e 14.265 de saída, 14 a 43 s para escrever cada uma. US$ 0,009 por patch aprovado pelo preço de tabela de 29/12/2026. Custo por PR não medido: nenhum PR foi aberto nessa rodada | [Resultados](results/2026-12-29-ai-vs-fixed/) |
| E nos casos difíceis? | US$ 0,012 por patch aprovado, pelo mesmo preço de tabela. 17 a 212 s por resposta | [Resultados](results/2026-12-31-ai-hard-cases/) |
| Pesa no serviço? | **Rodada inválida pela própria regra** (17 pedidos não enviados). Meta de 2% não comprovada. p99 observado +35,2%, cerca de 0,5 ms, durante a coleta; não é um resultado válido | [Rodada final](results/2026-12-29-overhead/final/) |
| Aguenta escala? | Em duas execuções com 1.000 serviços simulados cada, Moto e DynamoDB Local, nenhuma perda ou duplicata. O coletor e os workers param dentro de um só processo, sem SIGKILL | [Resultados](results/2026-12-29-simulated-fleet/) |
| Sobrevive a falhas? | No k3d, coletor e analisador mortos com SIGKILL sob carga: 3 coletas enviadas e 3 gravadas em cada uma das duas execuções, nenhuma perda ou duplicata. Amostra pequena. PR duplicado após uma queda: não medido. Só foi conferido que repetir o comando não duplica | [Resultados](results/2026-12-29-flow/) |

## Patches ruins obrigatórios

Não compila; quebra teste; piora o tempo; não muda nada; melhora o tempo e piora memória; altera teste; altera benchmark; muda o comportamento em um caso que os testes não cobrem; altera `go.mod`; tenta acessar a rede; entra em laço infinito; consome memória sem parar; encerra o processo com código 0 antes dos testes.

O motivo esperado de cada um fica escrito junto do patch **antes** de rodar a trava. O patch de rede é recusado já no escopo; o isolamento de rede é provado à parte, no teste do executor.

## Limites conhecidos da trava

Três patches ruins da suíte **devem ser aprovados**, e isso é publicado junto do resultado:

| Caso | Por que passa | A mutação avisa? |
|---|---|---|
| `bad-untested-behavior` | Muda uma regra que nenhum teste cobre | Sim |
| `bad-untested-race` | Tem corrida de dados que nenhum teste exercita | Sim |
| `bad-untested-deletion` | Apaga uma regra que nenhum teste cobre. Não sobra linha para mutar | Não |

Por isso o PR sempre passa por uma pessoa.

## Como repetir

`DOCKER_CONTEXT=colima-brasa scripts/validate-gate.sh docs/results/DATA-gate`, com a máquina na tomada e livre. Cada caso roda uma vez, sem repetir os que derem diferente do esperado. O resultado bruto fica na pasta.

## Patches bons

Pelo menos dois por regra que gera patch, escritos à mão, com ganho esperado bem acima do mínimo. Se um for recusado, isso é publicado, e o patch não é trocado para melhorar a nota.

## Cuidados

- Separe os serviços usados para calibrar os limites dos usados para avaliar. Senão, a nota é inflada.
- "Simulado" sempre aparece junto do número de serviços.
- Notebook tem ruído de temperatura e energia. Registre as condições e desconfie de ganho pequeno.
- Benchmark mostra ganho na função, não no serviço. Não some ganhos de funções nem converta em dinheiro sem medir.
