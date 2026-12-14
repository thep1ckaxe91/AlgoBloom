set -e
for p in fft-convolution-2800 2-sat-2800 geometry-sweep-3100; do
  g++ -O2 -std=c++17 -o /w/$p.bin /w/$p.cpp
  for f in /w/t/$p/*.in; do timeout 5 /w/$p.bin < $f > ${f%.in}.out 2>/dev/null || echo "RE $f"; done
done
