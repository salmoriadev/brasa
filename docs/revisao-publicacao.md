# Revisão antes de publicar, 29/12/2026

Publicado em 29/12/2026, com a autorização do Arthur, depois de repetir a busca abaixo no histórico, nos commits de todos os PRs, nas issues e nos comentários.

## O que foi conferido

Todos os objetos do histórico (1.055 arquivos e commits, incluindo o conteúdo dos 130 arquivos `.gz`), as issues, os PRs e os comentários.

| Item | Resultado |
|---|---|
| Chaves, tokens e chaves privadas | Nenhum. As quatro ocorrências da busca são valores falsos de teste, um nome de campo e o comando que lê a chave do Keychain |
| Caminhos da pasta pessoal | Nenhum, nem dentro dos perfis |
| E-mails | Só o de autoria dos commits e endereços de exemplo |
| Autoria | Todos os commits no nome do Arthur, sem rodapé de IA |
| Licença do projeto | [Apache-2.0](../LICENSE) |
| Dependências, diretas e indiretas | Apache-2.0, MIT, BSD e ISC, compatíveis com Apache-2.0 |
| Código de terceiros | Nenhum copiado. Os resultados dos projetos abertos têm perfis, com nomes de funções, e links |

A busca usa padrões conhecidos. Ela não garante que não exista um segredo em outro formato.

## Revisão automática

Seis comentários antigos estavam sem resposta. Cinco se confirmaram com testes e foram corrigidos no [PR 46](https://github.com/salmoriadev/brasa/pull/46). Dois tocavam a trava: ela podia aprovar um patch que deixou de rodar um subteste, e uma medição com ruído demais podia virar PR. O sexto, do PR 36, não ocorre no contêiner em que o script roda.

## O que mudou ao publicar

1. **O que ficou visível.** Issues, PRs e comentários de robôs de revisão também são públicos. As branches antigas foram apagadas. Os documentos de trabalho (`passagem.md`, `prompts-passagem.md`, `ESTADO.md`) citam nomes locais, como o do item do Keychain e o caminho da chave do App. Não são segredos.
2. **CI.** Voltou a rodar com o repositório público. Na [primeira execução](https://github.com/salmoriadev/brasa/actions/runs/52657499085), o `make check` passou e um teste do simulador falhou, por esperar só 2 s em uma máquina lenta.
