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
2. **Correções da revisão automática.** Seis comentários antigos estavam sem resposta. Cinco se confirmaram com testes e foram corrigidos no [PR 46](https://github.com/salmoriadev/brasa/pull/46), que precisa entrar antes de publicar. Dois tocavam a trava: ela podia aprovar um patch que deixou de rodar um subteste, e uma medição com ruído demais podia virar PR. O sexto, do PR 36, não ocorre no contêiner em que o script roda.
3. **O que ficaria visível.** Issues, PRs, comentários de robôs de revisão e as branches antigas também ficam públicos. Os documentos de trabalho (`passagem.md`, `prompts-passagem.md`, `ESTADO.md`) citam nomes locais, como o do item do Keychain e o caminho da chave do App. Não são segredos.
4. **CI.** O GitHub não roda os testes enquanto a cobrança da conta estiver bloqueada. Só o `make check` local foi usado.
5. **Nome.** Conferir conflitos com "Brasa".
