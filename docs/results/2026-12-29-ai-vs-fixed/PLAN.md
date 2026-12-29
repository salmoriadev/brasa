# AI against the fixed patch

Fixed before any run. Both kinds of patch go through the same gate, with its
default limits, on the two example services that have a fixable defect.

| Service | Rule | Fixed patches | AI proposals |
|---|---|---:|---:|
| `address-intake` | `regex-hot` | 1 | 3 |
| `invoice-export` | `concat-loop` | 1 | 3 |

- Order in each service: fixed, then AI 1, 2 and 3. One at a time, each once.
- An invalid answer, a refusal by the model or a patch rejected by the gate
  counts as a failure of its author. No other proposal replaces it.
- Model: `gemini-3.6-flash`, only on the free tier and only with example code.
  When the provider is unavailable (HTTP 503 or quota), the command makes at
  most 3 calls. After that the proposal is "not measured". No other model.
- The cost is the paid price on the day, read on 2026-12-29 from
  <https://aistudio.google.com/docs/pricing>: US$ 0.75 per million input
  tokens and US$ 3.75 per million output tokens, thinking included. Both
  double on 2027-01-01.
- The time to write the patch and the time in the gate are separate numbers.
- Published for every run: accepted or not, the reason, the gain, the tokens,
  the time and the cost. A tie or a loss of the AI is published too.
- Nothing is published in `brasa-examples`.

Three proposals per service are too few to compare rates. They show what
happened in these cases.

```sh
DOCKER_CONTEXT=colima-brasa docs/results/2026-12-29-ai-vs-fixed/run.sh .tmp/ai-vs-fixed
```
