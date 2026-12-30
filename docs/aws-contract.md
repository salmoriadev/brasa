# Contrato do laboratório

Fase 1 somente local. A [identidade do STS](https://docs.aws.amazon.com/STS/latest/APIReference/API_GetCallerIdentity.html)
e o [estado do plano](https://docs.aws.amazon.com/aws-cost-management/latest/APIReference/API_freetier_GetAccountPlanState.html)
foram consultados na documentação em 29/12/2026. O módulo STS já era
indireto. O único módulo novo é o cliente Free Tier para provar saldo,
validade e plano. MAC e Linux usam um diretório persistente por execução
na mesma máquina. Não repartir uma execução entre máquinas ou usuários.

- `internal/cloudlab` define Target, Budget, Usage e Verify. O identificador
  são 16 dígitos hexadecimais aleatórios. Bucket, tabela e fila usam Name(),
  fila de mortas acrescenta `-dlq`. Etiqueta brasa-run igual ao identificador.
  Somente us-east-1. Limites são propostas a validar com a carga local.
- #54 fornece `cloudlimit.Open(t cloudlab.Target, cleanup bool) (*Meter, error)`,
  `(*Meter).Wrap(next aws.HTTPClient) aws.HTTPClient` e
  `(*Meter).Usage() ([]cloudlab.Usage, error)` com os dois orçamentos.
  `cloudlimit.CostUSD([]cloudlab.Usage) float64` arredonda para cima.
  Somar por execução entre processos, incluindo novas tentativas.
- #53 fornece `aws.Connect(ctx context.Context, t cloudlab.Target, cleanup bool) (*Session, error)`
  em internal/store/aws. Session exporta S3, SQS e Dynamo (ponteiros para os
  clientes do SDK), Meter (*cloudlimit.Meter) e
  `Open(ctx context.Context) (store.Profiles, store.Queue, store.Findings, error)`.
  Usar Wrap também nos emuladores do laboratório. Em modo real, usar a configuração
  devolvida por Verify, sem redirecionamento, proxy ou endpoint alternativo.
  Só o caminho de remoção e conferência usa cleanup. Open apenas abre.
- #55 usa Connect para `awslab check|create|list|destroy`. #56 chama esses
  comandos e usa Connect e Open no simulador. Flags comuns do laboratório
  `-run ID -moto-endpoint URL -dynamodb-endpoint URL` ou, após autorização,
  `-run ID -aws -account ID -region us-east-1`. O simulador sem -run mantém
  os modos anteriores. Um alvo incompleto, misturado ou sem identificação
  nunca dá acesso real. A conferência final fica no destroy.
