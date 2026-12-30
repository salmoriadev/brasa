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
