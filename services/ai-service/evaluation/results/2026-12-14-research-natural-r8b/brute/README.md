Brute-force check of the 3 problems fixed by revision in R8b (no model call).

    python3 brute/make.py
    docker run --rm --network none -v "$PWD/brute/work":/w -v "$PWD/brute/run.sh":/run.sh algobloom-eval-sandbox sh /run.sh
    python3 brute/compare.py

Result on 15/12: sample outputs all correct; reference matches brute force on 303/303 (fft), 303/303 (2-sat, any valid assignment accepted), 302/302 (geometry) tests.
