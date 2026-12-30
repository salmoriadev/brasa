# Revisão antes de publicar, 29/12/2026

O repositório continua privado. Publicar depende da autorização do Arthur.

## O que foi conferido

Todos os objetos do histórico (1.055 arquivos e commits, incluindo o conteúdo dos 130 arquivos `.gz`), as issues, os PRs e os comentários.

| Item | Resultado |
|---|---|
| Chaves, tokens e chaves privadas | Nenhum. As quatro ocorrências da busca são valores falsos de teste, um nome de campo e o comando que lê a chave do Keychain |
| Caminhos da pasta pessoal | Nenhum, nem dentro dos perfis |
| E-mails | Só o de autoria dos commits e endereços de exemplo |
| Autoria | Todos os commits no nome do Arthur, sem rodapé de IA |
| Dependências diretas | Apache-2.0 e BSD, compatíveis com Apache-2.0 |
| Código de terceiros | Nenhum copiado. Os resultados dos projetos abertos têm perfis, com nomes de funções, e links |

A busca usa padrões conhecidos. Ela não garante que não exista um segredo em outro formato.

## Falta antes de publicar

1. **Licença.** O repositório não tem uma, e sem ela ninguém pode reutilizar o código. A recomendação é Apache-2.0.
2. **Seis comentários de revisão automática sem resposta.** O código citado ainda está igual. Nenhum foi reproduzido com um teste nesta revisão:

| PR | Assunto | Efeito, se confirmado |
|---|---|---|
| 26 | Subteste ignorado na segunda execução conta como nome instável | A trava pode aprovar um patch que deixou de rodar um subteste |
| 28 | A publicação não confere o limite de ruído | Um resultado medido com limite afrouxado pode virar PR |
| 20 | Perfil malformado pode expandir para muitos frames | Falta de memória no analisador |
| 25 | A base da mutação não respeita o tempo total | Passa do tempo previsto |
| 33 | O limite de 2% é comparado em escala logarítmica | Erro entre 2% e 2,02%. Não muda a rodada publicada |
| 36 | A espera da carga usa o número do job | A coleta pode abortar |

3. **O que ficaria visível.** Issues, PRs, comentários de robôs de revisão e as branches antigas também ficam públicos. Os documentos de trabalho (`passagem.md`, `prompts-passagem.md`, `ESTADO.md`) citam nomes locais, como o do item do Keychain e o caminho da chave do App. Não são segredos.
4. **CI.** O GitHub não roda os testes enquanto a cobrança da conta estiver bloqueada. Só o `make check` local foi usado.
5. **Nome.** Conferir conflitos com "Brasa".
