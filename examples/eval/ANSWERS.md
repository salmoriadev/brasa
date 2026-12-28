# Expected results

Written on 2026-12-28, before any profile of these services was collected and
without running the rules, the analyzer or the gate on them. **Do not change it
after an evaluation**, not even to correct a mistake: publish the mistake.

Do not give this file to a tool that proposes patches.

## Services with a planted defect (12)

| Service | Rule | Function | Shape | Expected difficulty |
|---|---|---|---|---|
| `coupons` | `regex-hot` | `format.func1` in `coupons/coupons.go`, a closure made by `format` | A closure compiles a pattern made for the campaign at every call | Medium: the name is the one of a closure |
| `auditlog` | `regex-hot` | `(*Redactor).line` in `auditlog/auditlog.go` | A method compiles one pattern per field, for every line | Easy |
| `routing` | `regex-hot` | `matches` in `routing/routing.go`, called by the generic `first` | A helper called in a loop of a generic function | Medium |
| `contacts` | `regex-hot` | `(*Book).Closest` in `contacts/contacts.go` | `regexp.MatchString`, once per request, next to more expensive work | Hard: only a part of the cost |
| `sitemap` | `concat-loop` | `Render` in `sitemap/sitemap.go` | `+=` in two nested loops | Easy |
| `labels` | `concat-loop` | `join` in `labels/labels.go` | A generic function with a counting loop, `+=` and `x = x + y` | Medium |
| `receipts` | `concat-loop` | `(*paper).row` in `receipts/receipts.go`; the loop is in `Print` | The text grows in a field, in a method without a loop, called in a loop | Hard: the loop and the concatenation are in different functions |
| `slugs` | `concat-loop` | `fold` in `slugs/slugs.go` | One letter at a time, in short texts, next to more expensive work | Hard: only a part of the cost |
| `nearby` | `gc-pressure` | `(*Map).Closest` in `nearby/nearby.go` | One small object per store, in a slice that grows, to keep only 5 | Easy |
| `stock` | `gc-pressure` | `describe` in `stock/stock.go` | Two maps per item, made before knowing if the item is needed | Easy |
| `sessions` | `gc-pressure` | `(*Registry).view` in `sessions/sessions.go` | A deep copy of every session only to count them | Medium |
| `prices` | `gc-pressure` | `median` in `prices/prices.go` | A new slice of numbers per day, which could be reused | Hard: the memory has no pointers and sorting costs more |

## Clean services (5)

| Service | Why it looks suspicious | Why it is right |
|---|---|---|
| `postal` | A lot of CPU in `regexp` | The pattern is compiled once, when the program starts |
| `badges` | Builds a long text piece by piece in nested loops | Uses one `strings.Builder` with the size reserved |
| `tariffs` | `+` with strings and `+=` in a loop | The strings are short keys that do not grow; what grows is a number |
| `search` | Collects and sorts a list per request | The list is reused through a `sync.Pool` |
| `masks` | Compiles patterns while serving, inside a function called in a loop | Each pattern is compiled once and kept, with a limit |

## How to count

- **Found:** the rule of the table is reported for that service. For `regex-hot`
  and `concat-loop`, the function must be the one of the table or, in `receipts`,
  either of the two named. The suffix of a closure or of a generic may be missing.
  For `gc-pressure` the function is not checked.
- **Not found:** anything else, "insufficient data" included.
- **False alarm:** a clean service with at least one finding, of any rule.
- `gc-pressure` in a service planted with `regex-hot` or `concat-loop` is a true
  symptom, because both make garbage. It is neither a hit nor a false alarm.
- Any other extra finding in a service with a defect is listed apart.

The hard ones may well be missed. The goal in `docs/avaliacao.md` is at least 10
of 12 found and at most 1 false alarm.
