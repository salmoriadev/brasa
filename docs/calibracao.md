# Calibração das regras em Linux

Issue 34. **Este método foi escrito antes da coleta.** Quem o escreveu já tinha visto a primeira avaliação (5 de 12) e as respostas do `examples/eval`. Por isso os limites saem de uma conta fixa sobre os serviços de calibração, e a nota nova só vale com um conjunto que ninguém daqui viu (issue 35).

## Coleta

- Só `address-intake`, `invoice-export`, `product-search` e `shipping-quote`. O `examples/eval` não entra.
- Um serviço de cada vez, em contêiner Linux com 2 CPUs. A carga fica em outro contêiner, na mesma rede local, com o resto do comando igual ao do macOS: 8 conexões, 2 s de aquecimento e 5 s de CPU.
- 3 coletas de cada um. Nenhuma é descartada, a não ser por erro do comando.

## Conta

- **`gc-pressure`:** média geométrica entre a maior parcela do serviço saudável (`shipping-quote`) e a menor entre os três com defeito, arredondada para o inteiro mais próximo.
- **`regex-hot` e `concat-loop`:** se os serviços sem o defeito derem 0, não há de onde tirar a margem. O limite passa a ser a menor parcela que dá para medir: 16 amostras (erro de cerca de 25%) no menor perfil de CPU coletado, arredondada para o inteiro acima. Se algum serviço sem o defeito passar de 0, vale a mesma média geométrica do `gc-pressure`, se for maior.
- Se um limite novo deixar de acusar um defeito conhecido ou acusar um serviço sem ele, em qualquer das 3 coletas, a conta falhou. O limite antigo fica e isso é registrado.
- O mínimo de 200 amostras por perfil não muda.

## Laço em quem chama

A `concat-loop` não vê o laço que está em quem chama a função que concatena. Fica como **limite declarado**: aceitar qualquer concatenação chamada de dentro de um laço acusaria funções que só montam um texto curto, que são comuns e corretas.

## Controle adicional de concatenação

Antes da coleta, o resultado esperado para `stock-total` é **nenhum achado**
nas três execuções. Cada requisição soma o estoque de um depósito. A chave
`depósito + ":" + produto` é independente da anterior. Mesmo que consuma
2% ou mais, apontar `concat-loop` aqui é alarme falso.

Usar a carga fixa de `testdata/requests.txt` com os mesmos parâmetros Linux
acima, passando só `stock-total` a `examples/collect-linux.sh`. Guardar todas
as execuções e aplicar os limites atuais, sem recalcular a calibração original.
