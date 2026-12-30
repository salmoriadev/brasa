# IA contra patch fixo, 29/12/2026

**Todos os 8 patches passaram na trava: 2 de 2 fixos e 6 de 6 do
`gemini-3.6-flash`. O ganho foi o mesmo. Nestes dois casos, a IA não
trouxe vantagem:** fez a mesma correção, em 14 a 43 segundos e com custo de
tabela, enquanto o patch fixo sai na hora e de graça.

O [plano](PLAN.md) e o [script](run.sh) entraram em commit antes da rodada, que
foi feita uma única vez, no commit `b70bd12`. Nenhuma proposta foi inválida,
recusada ou refeita, e o provedor respondeu na primeira chamada em todas.

## Resultados

Mediana de 10 amostras por versão, no benchmark da função. Não é ganho do
serviço.

| Serviço | Autor | Trava | Tempo | Memória | Alocações | Tokens (entrada / saída) | Tempo para escrever | Custo de tabela |
|---|---|---|---:|---:|---:|---:|---:|---:|
| `address-intake` | [fixo](address-intake-fixed.txt) | aprovado | −80,69% | −98,05% | −93,76% | 0 | 0,0 s | 0 |
| `address-intake` | [IA 1](address-intake-ai-1.txt) | aprovado | −81,00% | −98,05% | −93,76% | 718 / 3.258 | 22,8 s | US$ 0,0128 |
| `address-intake` | [IA 2](address-intake-ai-2.txt) | aprovado | −81,48% | −98,05% | −93,76% | 718 / 2.108 | 43,0 s | US$ 0,0084 |
| `address-intake` | [IA 3](address-intake-ai-3.txt) | aprovado | −81,40% | −98,05% | −93,76% | 718 / 1.942 | 34,0 s | US$ 0,0078 |
| `invoice-export` | [fixo](invoice-export-fixed.txt) | aprovado | −96,04% | −99,32% | −78,70% | 0 | 0,0 s | 0 |
| `invoice-export` | [IA 1](invoice-export-ai-1.txt) | aprovado | −95,72% | −99,32% | −78,70% | 550 / 2.786 | 42,3 s | US$ 0,0109 |
| `invoice-export` | [IA 2](invoice-export-ai-2.txt) | aprovado | −96,03% | −99,32% | −78,70% | 550 / 2.533 | 23,6 s | US$ 0,0099 |
| `invoice-export` | [IA 3](invoice-export-ai-3.txt) | aprovado | −96,07% | −99,32% | −78,70% | 550 / 1.638 | 14,2 s | US$ 0,0066 |

As diferenças de tempo entre os autores são de menos de 1 ponto e vêm de
medições separadas. Não servem para dizer que um é melhor.

## Quanto custa

- As 6 propostas da IA somam 3.804 tokens de entrada e 14.265 de saída, com o
  raciocínio incluído: **US$ 0,056 pelo preço de tabela, ou US$ 0,009 por patch
  aprovado**. A partir de 01/01/2027, esse preço dobra.
- As chamadas foram feitas para a cota gratuita, sem gasto esperado. A conta de
  cobrança do provedor não foi consultada nesta medição.
- A trava levou de 44 a 48 segundos por patch, de qualquer autor.
- É o custo por patch aprovado na trava. Nenhum PR foi aberto nesta medição.

## Limites

- **O Mac saiu da tomada durante a segunda metade.** A checagem das 18h57
  ainda mostrava tomada e a das 19h02, bateria ([condições](conditions.txt)). As
  4 rodadas do `invoice-export` podem ter sido afetadas. As do `address-intake`
  terminaram na tomada. Cada rodada compara as duas versões na mesma sessão, e o
  ganho está muito acima do mínimo, mas o plano pedia tomada e isso não foi
  cumprido. A rodada não foi repetida.
- São dois defeitos simples e conhecidos, criados para este projeto, para os
  quais já existe um patch fixo. Não mede defeitos que o patch fixo não resolve,
  que é onde a IA poderia valer a pena.
- Três propostas por serviço não permitem estimar uma taxa de acerto.
- Passar na trava não prova que o patch está certo. Uma pessoa revisa cada PR.

## Arquivos

Os `.json` têm todas as amostras, os patches e o uso de tokens. Os `.txt` têm os
resumos. Os códigos de saída estão em [exits.txt](exits.txt).
