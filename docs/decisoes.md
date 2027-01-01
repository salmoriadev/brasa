# Decisões

## Tomadas

| # | Decisão | Motivo |
|---|---|---|
| 1 | Só serviços em Go | `pprof` nativo e benchmarks na ferramenta padrão |
| 2 | Verificador antes da IA | Se a trava não for confiável, o resto não tem valor |
| 3 | A IA não escreve testes nem benchmarks | Quem propõe não pode escrever a própria prova |
| 4 | Sem benchmark existente, sem PR | Prefere perder um ganho a afirmar um que não foi medido |
| 5 | Dois níveis de agrupamento | Biblioteca comum pede um PR; padrão repetido pede vários |
| 6 | Interfaces locais primeiro, AWS na etapa 5 | Desenvolvimento rápido e sem custo |
| 7 | DynamoDB para achados | Consultas conhecidas e escrita condicional |
| 8 | SQS com DLQ | Entrega pode repetir, então o consumo é idempotente |
| 9 | k3s em EC2, não EKS | Mais controle sobre o nó e sem a taxa por cluster |
| 10 | Repositório público desde 29/12/2026 | Revisão em [revisao-publicacao.md](revisao-publicacao.md) |
| 11 | Testes de mutação no trecho alterado, primeiro como aviso | Teste verde pode não validar nada; ver `motivacao.md` |
| 12 | Contratos na `main` antes das sessões paralelas | Evita versões diferentes da mesma interface |
| 13 | Medição oficial só com a máquina livre | Outras sessões trabalhando distorcem o benchmark |
| 14 | Função em pacote `main` só agrupa entre serviços se o módulo for conhecido | No `pprof`, todo pacote principal aparece como `main.*`. Sem o módulo, serviços diferentes colidiriam |
| 15 | `concat-loop` exige o código-fonte | O perfil não mostra laço. Sem fonte, o resultado é "dados insuficientes" |
| 16 | Cada execução do verificador usa um contêiner novo, com só uma versão | Um patch não pode mexer no binário da outra versão |
| 17 | A lista de testes e benchmarks da versão original é a referência | Um patch que encerra o processo com código 0 não pode passar por "verde" |
| 18 | Patch não pode acrescentar importações perigosas (`net`, `os/exec`, `syscall`, `unsafe`, `testing` e parecidas) | Nenhuma das duas correções precisa delas, e a recusa vem antes de executar |
| 19 | `benchstat` e `govulncheck` entram como `tool` no `go.mod` | Versão fixa e nada instalado na máquina |
| 20 | Limite de ruído de 5%, fixado antes da primeira medição real | Na simulação com ruído de 6%, cai de 2,4% para 0,3% a taxa de aprovações falsas no A/A. Custo: com ruído de 3%, a detecção de um ganho de 20% cai de 100% para 88,5%. Ruído é o intervalo interquartil sobre a mediana do ns/op |
| 21 | A regra "sem troca ruim" não tem tolerância | Um ganho de 84% com 1% a mais em `allocs/op` seria recusado. É rígido de propósito: tolerância é um número a justificar, e ainda não há medição para isso |
| 22 | Diff aplicado sem tolerância de posição, com o mesmo leitor na checagem e na aplicação | O que foi julgado é exatamente o que roda. Diff com número de linha errado é recusado |
| 23 | O commit é lido dos objetos do git, sem `checkout` | Hooks e filtros do repositório não rodam |
| 24 | Importação nova só de uma lista permitida | Lista de proibidos sempre esquece alguém. Arquivo que já importa `os` ainda pode usá-lo: risco aceito, contido pelo isolamento |
| 25 | A impressão digital usa a pilha só entre a chamada cara e a função a corrigir | Trocar o roteador HTTP não cria achado novo |
| 26 | Em perfil de memória, `concat-loop` compara a linha que alocou com o código-fonte | O Go esconde `runtime.concatstring*` nesse perfil |
| 27 | Sem correção para vários benchmarks | Corrigir esconderia pioras. O custo é recusar alguns patches bons por acaso |
| 28 | Limites das regras: 5% para `regex-hot` e `concat-loop`, 10% para `gc-pressure` | Calibrados com quatro serviços de exemplo no macOS. O serviço limpo ficou em 3,0% de GC e o menor sintoma real em 17,4%. Base pequena: rever com perfis de Linux |
| 29 | `brasa analyze` exige `-service` | Sem o nome, achados do processo inteiro de serviços diferentes teriam a mesma impressão digital |
| 30 | `brasa verify` só sai com código 0 para patch aprovado; recusa sai com 3 | Nenhum script confunde falha do verificador com aprovação |
| 31 | Se a versão original também falha no build, no `vet` ou nos testes, o motivo é `baseline_unreliable` | A culpa não é do patch, e sem referência não há decisão |
| 32 | Subteste cujo nome muda a cada execução é comparado por quantidade | Só vale se uma segunda execução da versão original também não tiver o nome |
| 33 | O cache de build passa da versão original para a corrigida, nunca o contrário, e só comandos que não executam o patch escrevem nele | Poupa a recompilação sem deixar um patch alterar o binário da outra versão |
| 34 | Risco aceito: um patch que forje toda a saída dos testes e saia com 0 não é distinguido no passo de testes | As importações necessárias são recusadas no escopo, e ele ainda teria de forjar o benchmark |
| 35 | Mutador próprio, e não o Gremlins v0.10.2 | O Gremlins roda os testes ao lado dos próprios arquivos, então o patch poderia alterar o resultado, e não tem o operador que fixa uma condição. Avaliado pela documentação e pelo código, sem executar |
| 36 | A mutação não vê regra apagada, e os mutantes rodam sem `-race` | Limites conhecidos do aviso. Chamadas a `Grow` não são mutadas, porque sempre sobreviveriam |
| 37 | Ganho claro dispensa a recusa por ruído: amostras sem nenhum cruzamento e ganho de pelo menos 5 vezes o ruído | A primeira validação recusou ganhos de 96% por ruído de 7,5% a 10%. Entre versões iguais, a separação total de 10 contra 10 a favor do patch tem chance de 1 em 184.756. O fator 5 é julgamento, não medição: afasta ganhos parecidos com o ruído e, como o ganho nunca passa de 100%, não aceita ruído acima de 20%. **A regra nasceu dos dados da primeira validação**, então foi escrita antes da segunda e testada também com cinco patches novos |
| 38 | Gemini, na cota gratuita, atrás da interface `propose.Proposer` | Escolha do Arthur, pelo custo zero. Na cota gratuita, o Google usa o que é enviado para melhorar produtos, e pessoas podem ler ([termos](https://aistudio.google.com/docs/terms)). Por isso só vai trecho de repositório de exemplo ou aberto, nunca código privado de terceiros. O custo é registrado pelo preço pago, para comparar |
| 39 | Gemini e GitHub por HTTP, com a biblioteca padrão | São poucas chamadas, e assim o teto de gasto controla cada tentativa, sem repetição escondida em SDK |
| 40 | `client-go` e SDK da AWS entram como dependências | Eleição de líder e assinatura de requisições são difíceis de acertar à mão |
| 41 | A posse de um achado tem um código que muda a cada aquisição | Um processo que ficou parado e voltou não consegue alterar o trabalho de quem assumiu |
| 42 | O PR parte do commit medido, e é recusado se a branch principal mudou os mesmos arquivos | O que foi medido é exatamente o que é publicado |
| 43 | `brasa propose` propõe e verifica; `brasa publish` abre o PR, em outro processo | A credencial do GitHub nunca está no processo que testa o patch, e uma pessoa pode ler o resultado entre os dois |
| 44 | `brasa propose` sai com 3 quando a IA recusa, responde errado ou não tem correção, e com 1 quando o provedor falha ou o orçamento acaba | Não ter patch é resultado e entra na estatística. Falha do provedor, não |
| 45 | Modelo padrão `gemini-3.8-flash`, com teto de 3 chamadas e US$ 0,25 por execução. Outro modelo exige informar os preços | Está na cota gratuita. O preço usado é o que vale a partir de 01/01/2027, então antes disso o custo registrado sai maior que o real |
| 46 | PR fechado ou mesclado conta como existente | Uma pessoa já decidiu. O Brasa não insiste, e só uma pessoa reabre |
| 47 | Branch do Brasa com outro conteúdo e sem PR é erro, nunca sobrescrita | Pode ter trabalho de alguém. Uma pessoa precisa apagá-la |
| 48 | Gravar uma coleta não é uma transação única: ocorrência, achado e, por último, a marca de coleta feita | Um achado de toda a frota faria os serviços disputarem o mesmo item. Se cair no meio, a mensagem repetida completa o resto |
| 49 | `k3d` para o cluster local | Usa k3s, como na AWS, e aplica NetworkPolicy sem instalar mais nada |
| 50 | O coletor só tem armazenamento de teste (`-test-storage`) até a issue 16 | S3 e SQS entram lá. As mensagens do modo de teste ficam na memória do pod, então o analisador não as lê |
| 51 | O desperdício de CPU é medido em núcleos: parcela do perfil × uso de CPU do pod × réplicas prontas | Só a parcela não serve para ordenar a frota: 30% de um serviço parado vale menos que 5% de um serviço grande. Supõe que os pods são parecidos |
| 52 | `cpu-throttled` compara duas leituras dos contadores do mesmo contêiner, entre rodadas de coleta | O kubelet atualiza essas métricas a cada vários segundos, então ler antes e depois de um perfil de 5 s não serve. Depois de trocar o líder, a primeira rodada não tem resposta |
| 53 | `gc-pressure` e `cpu-throttled` aparecem à parte, fora da soma do desperdício | O primeiro é quase sempre sintoma de outro achado, e somar contaria a mesma CPU duas vezes. O segundo não mede tempo de CPU |
| 54 | Para cada regra e serviço, o relatório da frota só conta a coleta mais recente que teve achado | Uma função renomeada contaria duas vezes. O total pode sair menor que o real, nunca dobrado |
| 55 | Ler os limites de CPU fica desligado por padrão no Helm | Exige `nodes/metrics` no cluster inteiro, porque um nó não tem namespace |
| 56 | `cpu-throttled` acusa a partir de 25% dos períodos, com pelo menos 100 períodos | 25% é o padrão do alerta `CPUThrottlingHigh`, do kubernetes-mixin. Não foi calibrado aqui |
| 57 | Mensagem que falha volta com espera crescente e vai para as mortas depois de 5 tentativas | A fila não tem como recusar uma mensagem, e uma estragada não pode travar as outras |
| 58 | Os 17 serviços de avaliação ficam em um só módulo Go, um pacote por serviço | O `make check` roda cinco passos por módulo. Só o serviço escolhido roda, então os outros não aparecem no perfil dele |
| 59 | `concat-loop` não olha o laço de quem chama a função. É um limite declarado | Acusaria funções corretas que só montam um texto curto. A primeira avaliação perdeu um defeito por isso (`receipts`) |
| 60 | Limites das regras por uma conta escrita antes da coleta, em `calibracao.md` | Quem calibra já viu a primeira avaliação, e escolher o número à mão seria ajustar às respostas |
| 61 | `regex-hot` e `concat-loop` em 2%, `gc-pressure` em 15% | Saíram da conta da decisão 60, com 12 coletas em contêiner Linux |
| 62 | Revisão de 29/12/2026. Moto e DynamoDB Local continuam como padrão (64). Só após autorização expressa, permitir S3, SQS e DynamoDB em conta dedicada com [plano Free](https://docs.aws.amazon.com/awsaccountbilling/latest/aboutv2/free-tier-plans.html) ativo, créditos suficientes e sem cobrança. Sem Terraform, EKS, EC2 ou outra máquina | [GetAccountPlanState](https://docs.aws.amazon.com/aws-cost-management/latest/APIReference/API_freetier_GetAccountPlanState.html) informa plano, validade e saldo. Recusar na dúvida. Até US$ 1 em créditos por execução, incluindo limpeza. Piloto e carga maior precisam de autorizações separadas. Substitui as decisões 6 e 9 para o laboratório |
| 63 | `concat-loop` mantém 2% e exige que a atribuição no laço reutilize o texto do destino, inclusive em campo ou valor de mapa | Antes, a regra acusou as três coletas de [chaves independentes](results/2026-12-29-stock-total/). O custo da concatenação por si só não mostra que o texto cresce |
| 64 | Moto 5.2.7 para S3 e SQS, DynamoDB Local para achados. SDK Go com credenciais falsas e destino HTTP fixo em IP privado ou de loopback, com porta explícita | Um [servidor Moto](https://docs.getmoto.org/en/latest/docs/server_mode.html) cobre os dois protocolos. O cliente recusa outro destino mesmo se o SDK mudar a URL. Substitui a limitação da decisão 50 |
| 65 | Quem publica o PR confere também o ruído, com a mesma função e o limite padrão da trava. Subteste que a segunda execução ignorou tem nome estável e não pode sumir. Perfil com mais de 1.048.576 frames somados é recusado | Comentários de revisão dos PRs 28, 26 e 20, reproduzidos com testes. Um perfil de 165 bytes fazia o analisador alocar 1,3 GB. O maior perfil guardado no repositório tem 15.478 frames |
| 66 | Licença Apache-2.0 | Permite uso amplo e inclui concessão de patentes. Todas as dependências, diretas e indiretas, têm licenças permissivas: Apache-2.0, MIT, BSD e ISC |
| 67 | O nome é Brasa | Em 29/12/2026, uma busca no GitHub, npm, PyPI, crates.io, Homebrew e na web não achou outro Brasa que analise desempenho de código. O nome não é exclusivo: a [brasa.ai](https://github.com/brasa-ai) tem ferramentas em Go. O registro de marcas não foi consultado |
| 68 | A compilação guarda os arquivos temporários no disco do espaço de trabalho, e `-memory` aumenta a memória dos contêineres | Em 30/12/2026 a trava não conseguiu compilar o Thanos: o espaço temporário padrão, de 1 GB na memória, acabou. Compilar não executa código do módulo. Isolamento, testes exigidos e critério de ganho não mudam |
| 69 | `-tags` passa as etiquetas de compilação do projeto para as duas versões, e o resultado e o PR mostram quais foram | O Thanos só é testado com `slicelabels`; sem ela, a versão original falha. A opção é de quem roda a trava, nunca do patch |
| 70 | Com ganho claro e válido no alvo, dobrar o limite de ruído dos demais tempos e dividir o alfa de piora pelo número deles. Sempre vetar mediana fora do alvo pelo menos 5% mais lenta e mostrar incertezas. Substitui em parte 20, 21 e 27 | [Simulação](results/2026-12-30-noise-rule/): 3 aprovações falsas em 16.000 nas duas regras, 8.046 ganhos detectados contra 5.754. Nenhuma piora de 20% passou em 12.000, mas passaram 731 de 5% contra 28. Não garante o mesmo risco em dados reais |
| 71 | Compilar o módulo e todos os testes e rodar vet nas duas versões. Executar com `-race` a união dos pacotes alterados e de quem os importa direta ou indiretamente, inclusive só por testes internos ou externos. Usar `go list` isolado com as mesmas etiquetas em ambas. Se faltar o arquivo ativo, houver cgo local ou `go:embed` do arquivo, executar tudo. Sem inventário confiável, recusar | Uma falha alheia à mudança pode impedir a avaliação, como no Thanos. A união impede o patch de reduzir a lista. O grafo não revela testes que leem fontes ou executam um binário sem importar o pacote. Uma regressão pode escapar. Mostrar os pacotes incluídos e excluídos para revisão. A mutação continua local ao pacote, como aviso conservador, pois um dependente pode detectar uma mudança que o teste local deixa passar |
| 72 | Coletar 24 serviços ao mesmo tempo, e não 8, e avisar no log quando a rodada passar do intervalo | [Medição](results/2026-12-31-collector-memory/): uma rodada simulada de 1.000 serviços cai de 12 min 56 s para 4 min 34 s, com intervalo de 5 min. No pior caso encontrado, a memória foi de no máximo 379 MiB, de 512 |
| 73 | O limite de registros de um perfil conta também o que está dentro de amostras e localizações, antes de interpretar | Um perfil pequeno com milhões de linhas vazias em uma só localização passava pela contagem e usava 706 MiB só para ser recusado, o bastante para derrubar o coletor |
| 74 | `analyzer -resend-dead N` devolve à fila até N mensagens mortas e termina. Quem decide quando é uma pessoa, depois de corrigir a causa. Continuam 5 tentativas. A cópia é enviada antes de apagar a morta | Uma queda do armazenamento de mais de cerca de 7,5 minutos mandava mensagens boas para as mortas e ninguém as devolvia. Enviar antes de apagar pode duplicar, nunca perder, e gravar a mesma coleta de novo não muda nada. Reenviar sozinho faria uma mensagem estragada circular para sempre. O `StartMessageMoveTask` do SQS não aceita limite e continua depois que o comando termina |
| 75 | Guardar, por serviço, a última resposta completa de cada regra. `analyzer -report` lê o armazenamento e tira do desperdício atual o que foi corrigido (a regra respondeu pelo menos 15 min depois e não achou) e o que não foi visto (nenhuma resposta há mais de 1 h) | Uma coleta sem achado não deixava rastro, então "corrigido" e "parou de ser coletado" pareciam iguais. São 3 rodadas porque um perfil curto pode não pegar código perto do limiar. "Corrigido" também pode ser código menos chamado, e o relatório diz isso. Resposta parcial, como sem o perfil de heap, não conta. Custa uma escrita a mais por coleta |
| 76 | Quando o código lento está em uma closure, o patch e a conferência do benchmark usam a função em volta dela | O perfil mostra `format.func1`, que não existe como função no código, e a trava recusava qualquer autor. Depois da correção, o patch fixo passou de 5 para 6 dos [16 casos](results/2026-12-31-ai-hard-cases/). O benchmark precisa executar a closure ou a função em volta |

## Em aberto

| Pergunta | Recomendação | Até |
|---|---|---|
| Por que o benchmark do `invoice-export` varia tanto | Investigar o coletor de lixo. Até lá, ganho pequeno nesse serviço é recusado | Etapa 6 |
| Dois programas do mesmo módulo com `main.handler` têm a mesma impressão digital | Incluir a pasta do pacote principal | Etapa 6 |
| Isolamento além de contêiner | Só se rodar código de terceiros | Etapa 6 |
