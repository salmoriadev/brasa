# Laboratório de armazenamento

Em 29/12/2026 a preparação e os testes são **somente locais**. Nenhum
login ou recurso da AWS é necessário para os emuladores. Os links abaixo
são da documentação oficial consultada nessa data.

## Antes de abrir uma conta

Se você já teve conta AWS, mesmo encerrada, pare aqui. Segundo as
[perguntas sobre o plano Free](https://aws.amazon.com/free/free-tier-faqs/),
o plano e os créditos de entrada são para clientes novos. Outra conta
ou outro e-mail não resolve. Continue com Moto e DynamoDB Local. Se houver
dúvida sobre o histórico, peça à AWS que esclareça a elegibilidade.
Uma conta paga com créditos fica fora deste teste.

Só se for elegível e decidir prosseguir, abra uma conta independente só
para o Brasa. No cadastro confira o [plano Free](https://docs.aws.amazon.com/awsaccountbilling/latest/aboutv2/free-tier-plans.html)
e não aceite um upgrade. O plano termina em até seis meses ou quando
acabarem os créditos. Não crie nem entre em uma AWS Organization, nem
ative Control Tower. Isso pode converter o plano para pago automaticamente.
Confira no console de faturamento que o plano continua Free e ativo, com
saldo em dólares e validade suficientes até a limpeza. Um alerta de orçamento
pode chegar tarde. Se não conseguir confirmar, pare.

Proteja o [usuário raiz com MFA](https://docs.aws.amazon.com/IAM/latest/UserGuide/enable-mfa-for-root.html),
guarde a recuperação fora do projeto e não gere chaves de acesso. Use um
usuário IAM separado com MFA para o laboratório e permissões restritas
aos recursos da execução. Não use a raiz para rodar o teste.

## Login temporário, somente na fase autorizada

O [login da AWS CLI](https://docs.aws.amazon.com/cli/latest/userguide/cli-configure-sign-in.html)
a partir da versão 2.32.0 aceita uma sessão de console de usuário IAM.
A política [SignInLocalDevelopmentAccess](https://docs.aws.amazon.com/aws-managed-policy/latest/reference/SignInLocalDevelopmentAccess.html)
autoriza operações de OAuth do serviço de login. Esse fluxo dispensa
Organizations e IAM Identity Center. Não configure SSO organizacional.
Confira a versão instalada. Se faltar a ferramenta, pare.

```sh
aws --version
aws login --profile brasa
```

Selecione o usuário IAM da conta dedicada no navegador com MFA.
Use apenas esse perfil, sem variáveis de chave permanente ou outros
provedores. Não cole credenciais em arquivo do projeto, terminal
compartilhado, chat ou PR. Depois da conferência da limpeza, encerre
a sessão com `aws logout --profile brasa`.

## Onde medir

O [CloudShell](https://aws.amazon.com/cloudshell/pricing/) permite usar
um terminal na região sem taxa adicional pelo terminal. Recursos usados
continuam sujeitos aos seus preços. Os [limites de sessão](https://docs.aws.amazon.com/cloudshell/latest/userguide/limits.html)
incluem 1 GB persistente por região no ambiente padrão e encerramento após
20 a 30 minutos sem interação humana, mesmo com processos em execução.
Isso pode interromper a limpeza. O laboratório usa o Mac. Não comprovamos
acesso ao CloudShell pelo plano Free, compatibilidade com o ambiente de
compilação ou tempos de dentro da região. O tempo por pedido inclui rede,
espera do servidor e atendimento. Ele não isola o tempo da internet.

## Rodar e conferir

Na raiz do Brasa, com Python 3, Go e as imagens locais já disponíveis,
use um diretório de saída novo. Estes comandos usam só emuladores.

```sh
scripts/aws-pilot.sh 10 .tmp/local-10
scripts/aws-pilot.sh 1000 .tmp/local-1000
```

O script confere o destino, cria os recursos, executa a carga, apaga e
confere os quatro nomes de novo. Nos emuladores o coletor e um worker
rodam em processos filhos na primeira rodada parcial. O simulador mata
o coletor após metade dos envios e mata o worker entre gravar e confirmar.
Depois retoma no processo principal com as interrupções habituais.

Leia `report.txt` para perdas, duplicatas e tempos do sistema. Veja em
`latency.csv` a média por serviço até os cabeçalhos ou erro, incluindo
a espera longa do SQS. Os pedidos se sobrepõem. Não subtraia essa média
do tempo do sistema. Veja em `usage.json` as tentativas, bytes, tempos
em nanossegundos e a [estimativa](../internal/cloudlimit/README.md).
O relatório de memória cobre apenas o processo principal.

### Somente depois de autorização para a fase real

Use um identificador diferente para cada execução, gerado com
`python3 -c 'import secrets; print(secrets.token_hex(8))'`. Substitua
RUN_ID e ACCOUNT_ID na [política](../deploy/aws/policy.json) pelos
valores exatos. Restrinja o usuário IAM a essa execução e ao login.
Use sempre o mesmo Mac e usuário. Não altere o relógio ou os arquivos
de contagem em `~/.brasa/runs`. A estimativa tem teto de US$ 1, incluindo
US$ 0,10 reservados à limpeza. A cobrança zero depende do plano Free.

Depois do login, numa sessão sem depuração do shell, use a
[exportação temporária da CLI](https://docs.aws.amazon.com/cli/latest/reference/configure/export-credentials.html)
em um subshell sem imprimir nem salvar a saída. Não execute o comando de
exportação sozinho. O SDK usa o primeiro provedor da cadeia padrão e
recusa chaves permanentes. Troque ACCOUNT_ID e RUN_ID antes de executar.

```sh
(
  set +x
  unset AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN AWS_PROFILE
  session=$(aws configure export-credentials --profile brasa --format env) || exit 1
  eval "$session"
  unset session
  scripts/aws-pilot.sh 10 .tmp/pilot-10 --aws --region us-east-1 --account ACCOUNT_ID --run RUN_ID
)
```

O primeiro teste real usa 10 serviços simulados. Para 1.000 serviços
simulados aguarde outra autorização, troque o identificador, a política,
o tamanho e a pasta. No modo real as interrupções são dentro de um processo.

## Se algo falhar

Em erro, Ctrl+C ou tempo esgotado, espere o script concluir a limpeza.
Confira `cleanup.txt`. O sucesso exige os quatro nomes ausentes.
SIGKILL no próprio script impede a limpeza automática. Primeiro pare
qualquer filho que ainda esteja trabalhando. Para emuladores use apenas
os IDs exibidos pelo script com `docker --context colima-brasa rm -fv ID`.
Para AWS use o comando mostrado antes da criação, na mesma sessão
temporária ou renovando o login e a exportação acima. No subshell,
substitua a linha do piloto por:

```sh
go run ./cmd/awslab destroy -aws -account ACCOUNT_ID -region us-east-1 -run RUN_ID
```

A limpeza pode ser repetida em outro dia e não depende do plano nem do saldo.
Se a conta ou a propriedade não puderem ser provadas, ou os pedidos reservados
para a limpeza acabarem, pare e confira no console os nomes e etiquetas
antes de remover manualmente qualquer sobra. Não faça upgrade.
