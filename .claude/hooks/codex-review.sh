#!/usr/bin/env bash
MAX=3
CONT=".claude/.review_rounds"

# Se não há mudanças pendentes, não revisa (ex.: o Claude só respondeu uma pergunta)
if git diff --quiet HEAD 2>/dev/null && [ -z "$(git ls-files --others --exclude-standard)" ]; then
  rm -f "$CONT"; exit 0
fi

N=$(cat "$CONT" 2>/dev/null || echo 0)
if [ "$N" -ge "$MAX" ]; then
  rm -f "$CONT"; exit 0   # atingiu o limite: deixa o Claude parar
fi
echo $((N+1)) > "$CONT"

ERRLOG=$(mktemp)
# O modelo fixado em ~/.codex/config.toml pode sair do catálogo da conta; CODEX_REVIEW_MODEL permite trocar.
# </dev/null evita que o JSON que o Claude Code manda no stdin do hook vire parte do prompt.
REVIEW=$(codex exec -m "${CODEX_REVIEW_MODEL:-gpt-6.1-terra}" --sandbox workspace-write "Você é o revisor/QA. NÃO edite arquivos do projeto.
Revise as mudanças não commitadas (git diff HEAD e arquivos novos).
Rode a suíte de testes. Procure bugs, casos de borda e problemas de segurança.
Se não houver problemas críticos ou importantes, responda APROVADO na primeira linha.
Caso contrário, liste os problemas numerados, com arquivo e linha, do mais grave ao menos grave." </dev/null 2>"$ERRLOG")

if [ -z "$REVIEW" ]; then
  echo "O Codex não devolveu review (rodada $((N+1)) de $MAX). Erro:" >&2
  tail -n 20 "$ERRLOG" >&2
  rm -f "$ERRLOG"
  exit 2
fi
rm -f "$ERRLOG"

if echo "$REVIEW" | grep -m1 . | grep -q "^APROVADO"; then
  rm -f "$CONT"; exit 0
fi

echo "Review do Codex (rodada $((N+1)) de $MAX). Corrija os pontos críticos e importantes; sugestões cosméticas podem ser ignoradas com justificativa:" >&2
echo "$REVIEW" >&2
exit 2   # exit 2 bloqueia a parada e manda a review para o Claude
