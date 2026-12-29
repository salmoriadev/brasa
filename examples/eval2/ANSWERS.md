# Expected results

Written on 2026-12-29, before any profile of these services was collected and
without reading the rules or running the analyzer or the gate. The author was
told not to read how the rules decide. **Do not change it after it is
committed**, not even to correct a mistake: publish the mistake.

Do not give this file to a tool that proposes patches.

## Services with a planted defect (12)

| Service | Rule | Function | Shape | Expected difficulty |
|---|---|---|---|---|
| `vitals` | `regex-hot` | `(*Reading).UnmarshalText` in `vitals/vitals.go` | A decoding method compiles the pattern for every value; `encoding/json` calls it, not the service | Medium |
| `customs` | `regex-hot` | `shape.check` in `customs/customs.go` | A method called through an interface compiles its own pattern | Medium |
| `recipes` | `regex-hot` | The closure in `Scale` in `recipes/recipes.go` | A global pattern is right, but the function that replaces each match compiles a second one | Medium: the good and the bad pattern are in the same function |
| `subtitles` | `regex-hot` | `newShifter` in `subtitles/subtitles.go`, called by `Shift` | A constructor compiles the same pattern once per request, next to the work on every line | Hard: only a part of the cost |
| `orgchart` | `concat-loop` | `(*Person).Outline` in `orgchart/orgchart.go` | A recursive method adds the text of each branch to its own | Medium |
| `timetable` | `concat-loop` | `Boards` in `timetable/timetable.go` | `+=` on the values of a map | Easy |
| `tracks` | `concat-loop` | `Path` in `tracks/tracks.go` | `+=` in a loop over an iterator, whose body may be a closure | Medium |
| `genes` | `concat-loop` | `Opposite` in `genes/genes.go`, called by `Locate` | The text grows from the start, one letter at a time, next to more expensive work | Hard: only a part of the cost |
| `subway` | `gc-pressure` | `Network.Trip` in `subway/subway.go` | The whole path is copied for every station visited | Easy |
| `weather` | `gc-pressure` | `Highest` in `weather/weather.go` | A whole CSV file becomes slices of texts to read one column; the allocations are in `encoding/csv` | Easy |
| `thumbnails` | `gc-pressure` | `average` in `thumbnails/thumbnails.go` | `image.Image.At` puts each pixel in an interface, a tiny object per pixel | Medium |
| `backups` | `gc-pressure` | `Fingerprints` in `backups/backups.go` | A new 16 KiB buffer per block, which could be reused | Hard: few and big objects without pointers |

## Clean services (5)

| Service | Why it looks suspicious | Why it is right |
|---|---|---|
| `plates` | A lot of CPU in `regexp`, and the patterns are compiled in a loop, inside a function called for every plate | `sync.OnceValue` compiles them only once |
| `logsearch` | `regexp.Compile` runs in every request | The user writes the expression, and one compilation serves thousands of lines |
| `calendars` | Builds a long document piece by piece in nested loops | Appends to one slice of bytes with the size reserved |
| `glossary` | `+=` with a text that grows in a loop | It runs once, with 400 entries, when the service starts; the requests only read the text |
| `wildfire` | Allocates two buffers per request and copies the forest | The two buffers serve all the steps, and the simulation is almost all of the cost |

## How to count

- **Found:** the rule of the table is reported for that service. For `regex-hot`
  and `concat-loop`, the function must be the one of the table or, in `subtitles`
  and `genes`, either of the two named. The suffix of a closure or of a generic
  may be missing, and a closure may have the name of the function it was inlined
  into, as long as the name of the table is in it. For `gc-pressure` the function
  is not checked.
- **Not found:** anything else, "insufficient data" included.
- **False alarm:** a clean service with at least one finding, of any rule.
- `gc-pressure` in a service planted with `regex-hot` or `concat-loop` is a true
  symptom, because both make garbage. It is neither a hit nor a false alarm.
- Any other extra finding in a service with a defect is listed apart.

The hard ones may well be missed. The goal is the one of the first evaluation: at
least 10 of 12 found and at most 1 false alarm.
