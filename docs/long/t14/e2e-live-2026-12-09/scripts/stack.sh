#!/bin/zsh
# Live E2E stack (full Compose profile) with a USD cap on the OpenRouter key's usage delta.
# Needs OPENROUTER_API_KEY in the environment; the key is passed only to Compose, never printed.
# Run from the repository root (with a local .env: MOCK_AI=false, LLM_PROVIDER=openrouter).
# Usage: stack.sh up | watch | spent | logs | down
OUT=${E2E_DIR:-$PWD/e2e-out}; CAP=${E2E_CAP_USD:-1.00}; mkdir -p $OUT
KEY=${OPENROUTER_API_KEY:?set OPENROUTER_API_KEY}
usage() { curl -s https://openrouter.ai/api/v1/key -H "Authorization: Bearer $KEY" | python3 -c "import sys,json; print(json.load(sys.stdin)['data']['usage'])"; }
dc() { env -i PATH=$PATH HOME=$HOME OPENROUTER_API_KEY="$KEY" docker compose -p algobloom-e2e --profile full "$@"; }

case $1 in
  up) usage > $OUT/usage-start.txt; dc up -d --wait ;;
  watch)  # every 20 s: spent so far; stop ai-service past the cap
    U0=$(cat $OUT/usage-start.txt)
    while [[ ! -e $OUT/STOP_WATCH ]]; do
      d=$(python3 -c "print(round($(usage) - $U0, 4))")
      echo "$(date +%H:%M:%S) spent $d USD" >> $OUT/spend.log
      if python3 -c "import sys; sys.exit(0 if $d > $CAP else 1)"; then
        echo "CAP HIT: stopping ai-service" >> $OUT/spend.log; docker stop algobloom-ai-service; break
      fi
      sleep 20
    done ;;
  spent) python3 -c "print(round($(usage) - $(cat $OUT/usage-start.txt), 4))" ;;
  logs) dc logs --no-color --timestamps 2>&1 | sed -E 's/sk-or-v1-[A-Za-z0-9]+/sk-or-v1-…/g; s/AIza[0-9A-Za-z_-]+/AIza…/g' ;;
  down) dc down -v ;;
esac
