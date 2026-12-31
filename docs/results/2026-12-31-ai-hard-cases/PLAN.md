# The AI where the fixed patch does not work

Written before any call to the AI for these cases. The [first
comparison](../2026-12-29-ai-vs-fixed/README.md) used two simple defects that the
fixed patch solves, and the AI had no advantage. This one asks what happens in
the others.

## Cases

All the 16 `regex-hot` and `concat-loop` defects of the two evaluations of the
rules, `examples/eval` and `examples/eval2`. They were written on 28 and 29
December for another question, with their tests and benchmarks, and none is left
out or changed. [findings](findings/) has what goes in:

- 11 are what the rules reported in those evaluations.
- 5 (`auditlog`, `contacts`, `coupons`, `receipts`, `routing`) were not found
  there, because of the short macOS profiles. Their function comes from the list
  of planted defects. The AI does not see that list.

Already known when this was written: the fixed patch, which is deterministic,
refused 11 of the 16. Two of them, `coupons` and `recipes`, were refused for any
author, because the slow code is in a closure and Brasa did not look for the
function around it. That was corrected before this run.

## Steps

1. The fixed patch, once in each of the 16.
2. The AI, 3 proposals in each case without an accepted fixed patch. They go in
   rounds: the first proposal of every case, then the second, then the third. If
   the free quota ends, the complete rounds still compare all the cases.

Both go through the same gate with its default limits. One at a time, each once.
An invalid answer, "no safe fix" or a patch refused by the gate is a failure of
the author, and nothing replaces it. A call refused because of the quota or an
unavailable provider, after at most 3 attempts, is "not measured".

Model: `gemini-3.6-flash`, the one of the first comparison, only on the free tier
and only with example code. Cost at the paid price of 2026-12-29: US$ 0.75 and
US$ 3.75 per million input and output tokens.

## What is published

- In how many of the cases at least one proposal was accepted, and how many of
  the proposals were.
- The reason of every failure.
- A review of each accepted patch, because the gate only knows what the tests
  cover. It looks for a cache that grows without a limit, a change of behavior
  that no test covers, and changes that were not needed. The review is made by an
  AI assistant and says so, until a person confirms it.
- In a case with no accepted proposal, a reference patch is written afterwards,
  to see whether the gate would accept any. It does not count for the AI.

Three proposals per case show what happened here. They are not a success rate.

```sh
DOCKER_CONTEXT=colima-brasa docs/results/2026-12-31-ai-hard-cases/run.sh .tmp/ai-hard-cases
```

## Second run, written after the first

The [first run](run-1/) got an answer in 9 of the 30 proposals. The other 21
were refused by the provider before any patch: 18 by the quota, 2 because it was
unavailable and 1 by a timeout. The first run stays as it is.

[complete.sh](complete.sh) asks once more only for those 21, in the same order,
with the same model, limits and gate. None of them had shown a result, so this
does not choose between results. A proposal that had an answer is never asked
again, accepted or not.

After a refusal by the quota or an unavailable provider, it waits 2 minutes and
goes on with the next one. It passes over the list at most 3 times and stops
after 100 minutes. What is left then is "not measured" for good.
