# Avaliação

As metas abaixo são hipóteses. Só o que for medido entra no README, com data, commit, máquina e comando para repetir.

| Pergunta | Como medir | Meta |
|---|---|---|
| Acha os problemas certos? | 12 serviços com defeito plantado e 5 limpos | Pelo menos 10 de 12, no máximo 1 alarme falso |
| Funciona fora do laboratório? | 2 ou 3 projetos abertos em Go, sem abrir PR neles | Relatar acertos e erros |
| O benchmark se engana? | A/A: a mesma versão contra ela mesma, 50 vezes | Nenhuma aprovação. Zero em 50 ainda permite uma taxa real de até cerca de 6% (95% de confiança), e isso é dito junto do número |
| A trava funciona? | Patches ruins de propósito | 100% recusados, pelo motivo certo. O caso sem cobertura de teste gera aviso de mutação |
| A trava é rígida demais? | Patches bons conhecidos | Informar quantos foram recusados |
| A IA vale a pena? | IA contra patch fixo, nos mesmos casos | Publicar os dois, mesmo se a IA perder |
| Quanto custa? | Tokens, tempo e valor por PR aprovado | Informar |
| Pesa no serviço? | k6 com e sem coleta, intercalado | Aumento do p99 abaixo de 2% |
| Aguenta escala? | Emissores simulados com perfis reais | 1.000 serviços simulados, sem perda |
| Sobrevive a falhas? | Matar coletor e analisador durante a carga | Nenhum achado perdido, nenhum PR duplicado |

## Patches ruins obrigatórios

Não compila; quebra teste; piora o tempo; não muda nada; melhora o tempo e piora memória; altera teste; altera benchmark; muda o comportamento em um caso que os testes não cobrem; altera `go.mod`; tenta acessar a rede; entra em laço infinito; consome memória sem parar; encerra o processo com código 0 antes dos testes.

O motivo esperado de cada um fica escrito junto do patch **antes** de rodar a trava. O patch de rede é recusado já no escopo; o isolamento de rede é provado à parte, no teste do executor.

## Patches bons

Pelo menos dois por regra que gera patch, escritos à mão, com ganho esperado bem acima do mínimo. Se um for recusado, isso é publicado, e o patch não é trocado para melhorar a nota.

## Cuidados

- Separe os serviços usados para calibrar os limites dos usados para avaliar. Senão, a nota é inflada.
- "Simulado" sempre aparece junto do número de serviços.
- Notebook tem ruído de temperatura e energia. Registre as condições e desconfie de ganho pequeno.
- Benchmark mostra ganho na função, não no serviço. Não some ganhos de funções nem converta em dinheiro sem medir.
