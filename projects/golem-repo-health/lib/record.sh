#!/bin/sh
# record.sh VERDICT CHECK [RESULTS_FILE]
#
# Records one check's verdict and decides whether the calling check must fail.
#
# VERDICT is PASS, WARN, FAIL or INFO. CHECK is the name of the check.
#
# When RESULTS_FILE names a file, the verdict is appended for `summary` to
# total up and this exits 0. The aggregate run owns the exit status there:
# failing here would abort the checks that have not run yet and take the
# summary with them, so a run with one failure would report less than a run
# with none.
#
# When RESULTS_FILE is empty the check was invoked on its own — `gol
# validate repo-health yaml` — so no summary will follow and this process's
# exit status is the only channel the caller has. A FAIL therefore exits 1.
#
# Both halves matter. Recording a verdict and returning 0 unconditionally, which
# is what every check used to do inline, produces a plugin that prints ✗,
# counts the failure in its own summary, and cannot fail a pipeline.
set -u

verdict=${1:?record.sh: verdict required (PASS|WARN|FAIL|INFO)}
check=${2:?record.sh: check name required}
results_file=${3:-}

case "$verdict" in
PASS | WARN | FAIL | INFO) ;;
*)
    printf 'record.sh: unknown verdict %s for check %s\n' "$verdict" "$check" >&2
    exit 2
    ;;
esac

if [ -n "$results_file" ]; then
    # A failed append used to be swallowed by a trailing `|| true`, which meant
    # a verdict could vanish and the summary would total up whatever survived.
    if ! printf '%s %s\n' "$verdict" "$check" >>"$results_file"; then
        printf 'record.sh: cannot record %s for %s in %s\n' \
            "$verdict" "$check" "$results_file" >&2
        exit 2
    fi
    exit 0
fi

if [ "$verdict" = FAIL ]; then
    exit 1
fi

exit 0
