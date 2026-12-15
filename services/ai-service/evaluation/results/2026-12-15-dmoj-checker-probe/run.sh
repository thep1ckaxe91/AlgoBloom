#!/bin/sh
# Probe the Judge image's DMOJ checkers (no model call). Usage: sh run.sh [image]
# Expected: maxpos/last AC AC (a valid answer other than the reference), maxpos/wrong WA,
# broken (checker exits 3) InternalError, avg/avg AC (error 1e-8), avg/avgwrong WA.
set -eu
IMAGE=${1:-algobloom-e2e-judge-worker:latest}
HERE=$(cd "$(dirname "$0")" && pwd)
WORK=$(mktemp -d)
cp -R "$HERE/problems" "$WORK/"
for p in "$WORK"/problems/*; do (cd "$p" && python3 -c "import glob,zipfile;z=zipfile.ZipFile('data.zip','w');[z.write(f) for f in sorted(glob.glob('*.in')+glob.glob('*.out'))];z.close()"); done
chmod -R a+rX "$WORK"
printf 'submit maxpos PY3 /sub/last.py -tl 2 -ml 262144\nsubmit maxpos PY3 /sub/wrong.py -tl 2 -ml 262144\nsubmit broken PY3 /sub/last.py -tl 2 -ml 262144\nsubmit avg PY3 /sub/avg.py -tl 2 -ml 262144\nsubmit avg PY3 /sub/avgwrong.py -tl 2 -ml 262144\nquit\n' |
docker run --rm -i --network none --cap-add=SYS_PTRACE --security-opt seccomp=unconfined \
  -v "$WORK/problems":/data/problems:ro -v "$HERE/sub":/sub:ro -v "$HERE/judge.yml":/j.yml:ro \
  --entrypoint dmoj-cli "$IMAGE" -c /j.yml --no-ansi -e PY3 2>&1 | grep -E 'Start grading|Test case|InternalError'
rm -rf "$WORK"
