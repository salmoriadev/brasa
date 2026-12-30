# Brasa

Plataforma em Go que coleta perfis de CPU e memória de vários serviços, encontra o mesmo desperdício em toda a frota e propõe a correção em um PR com ajuda de IA. **A IA propõe, a medição decide:** sem testes verdes e ganho comprovado, não há PR.

## Leia antes de trabalhar

| Arquivo | Para quê |
|---|---|
| `docs/motivacao.md` | Por que este problema: o que o Mercado Livre publicou, com fontes |
| `docs/especificacao.md` | O que faz, o que fica de fora, as regras e a trava |
| `docs/arquitetura.md` | Componentes, dados, isolamento e ameaças |
| `docs/etapas.md` | Ordem do trabalho, "pronto quando" e estado atual |
| `docs/plano-paralelo.md` | Issues, ondas, dono de cada pasta e regras das sessões |
| `docs/ESTADO.md` e `docs/passagem.md` | Onde o trabalho está e como trocar de ferramenta sem perder nada |
| `docs/avaliacao.md` | Como cada número é medido |
| `docs/decisoes.md` | O que já foi decidido e o que está em aberto |
| `docs/limites.md` | O que ainda falta, em ordem, em entregas pequenas |

## Como trabalhar

- O trabalho segue as ondas de `docs/plano-paralelo.md`. Em uma sessão de issue, mexa só na pasta própria dela.
- Teste antes ou junto do código. Rode com `-race`.
- Mudou uma decisão? Registre em `docs/decisoes.md`, com o motivo.
- Prefira a biblioteca padrão. Dependência nova precisa de motivo.
- Consulte a documentação atual das bibliotecas e da AWS, não a memória.
- Converse com o Arthur em português. Código, commits e README em inglês.

## Regras que não mudam

- **Número só se for medido.** Meta não é resultado. Resultado ruim também é publicado.
- **Código vindo da IA não é confiável:** só roda dentro do verificador isolado.
- A IA nunca recebe credenciais e nunca decide se um patch passa.
- Nunca faça merge automático de um PR gerado pelo Brasa.
- O Mercado Livre pode ser citado como inspiração, com link e como em `docs/motivacao.md`. Nada de logotipo, código ou dado interno deles, nem código proprietário de terceiros. Os serviços de exemplo são criados aqui.
- Nenhum segredo em arquivo, commit, log ou chat.
- Commits só no nome do Arthur (`salmoria.dev@gmail.com`), sem trailer nem rodapé do Claude, inclusive em PRs.

## Autorizações

O pedido do Arthur na sessão é que autoriza cada ação; este arquivo não autoriza nada sozinho.

- Peça antes de instalar programas, tornar o repositório público, chamar API paga, criar qualquer coisa na AWS ou mexer em repositório que não seja o do Brasa.
- Contas, senhas, chaves e cobrança são com o Arthur.
