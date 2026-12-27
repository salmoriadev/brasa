#!/usr/bin/env bash
# Mostra o estado real do trabalho. Só lê: não altera nada.
cd "$(dirname "$0")/.." || exit 1
raiz=$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null) || { echo "Ainda não é um repositório git."; exit 1; }
cd "$(dirname "$raiz")" || exit 1
lim() { perl -e 'alarm 20; exec @ARGV' "$@"; }
pend=0
lim git fetch --quiet --all 2>/dev/null || echo "AVISO: não consegui atualizar do GitHub; os dados remotos podem estar velhos."

echo "== Worktrees"
while IFS= read -r p; do
  if [ ! -d "$p" ]; then echo "- $p: pasta não existe mais"; continue; fi
  b=$(git -C "$p" branch --show-current); n=$(git -C "$p" status --porcelain | wc -l | tr -d ' ')
  echo "- ${b:-sem branch} | $p | não salvos: $n"
  if [ "$n" -gt 0 ]; then pend=1; git -C "$p" status --short | head -15 | sed 's/^/    /'; fi
  d=$(git -C "$p" rev-parse --path-format=absolute --git-dir)
  for x in MERGE_HEAD rebase-merge rebase-apply CHERRY_PICK_HEAD; do
    if [ -e "$d/$x" ]; then pend=1; echo "    ATENÇÃO: operação pela metade ($x)"; fi
  done
done < <(git worktree list --porcelain | sed -n 's/^worktree //p')

echo "== Commits que só existem neste computador"
so=0
while IFS= read -r b; do
  n=$(git rev-list --count "$b" --not --remotes)
  if [ "$n" -gt 0 ]; then so=1; pend=1; echo "- $b: $n"; fi
done < <(git for-each-ref --format='%(refname:short)' refs/heads)
[ $so = 0 ] && echo "nenhum"
s=$(git stash list); if [ -n "$s" ]; then pend=1; echo "== Stash"; echo "$s"; fi

echo "== PRs abertos"
lim gh pr list --json number,title,headRefName,isDraft --jq '.[]|"- PR \(.number) [\(.headRefName)]\(if .isDraft then " rascunho" else "" end): \(.title)"' || echo "não consegui ler"
echo "== Issues abertas"
lim gh issue list -L 50 --json number,title,milestone --jq 'sort_by(.number)|.[]|"- \(.number): \(.title) (\(.milestone.title // "sem marco"))"' || echo "não consegui ler"
echo "== Últimos commits da main"
git log --oneline -5 main 2>/dev/null || echo "sem commits na main"
echo
if [ $pend = 0 ]; then echo "PRONTO PARA PASSAR: tudo salvo e enviado."; else echo "AINDA NÃO: há trabalho que só existe neste computador."; exit 2; fi
