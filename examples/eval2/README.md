# Second evaluation services

17 small HTTP services used to **grade** the detection rules **once**. They were
written by someone who did not know how the rules decide. Some have a planted
defect and some are clean. The expected result of each one is only in
`ANSWERS.md`.

- **Never use them to calibrate.** Do not change a rule, a limit or a service
  because of what a rule says here.
- Who works on the rules must not read this directory before the evaluation.
- Do not give `ANSWERS.md` to a tool that proposes patches, and do not change it.
- Do not collect profiles before the evaluation. They are not committed, except
  as the raw data of a published evaluation.

They are packages of one Go module, like the ones in [`../eval`](../eval/README.md).
`eval2 -service <name>` runs a single one: the others are linked in the program
but never started, so they are not in its profile.

| Service | What it does |
|---|---|
| `backups` | Finds which parts of a file changed |
| `calendars` | Exports events to calendar programs |
| `customs` | Checks the declarations of parcels |
| `genes` | Finds where a piece of DNA fits |
| `glossary` | Finds terms by the words that explain them |
| `logsearch` | Finds log lines that match an expression |
| `orgchart` | Prints who reports to whom |
| `plates` | Tells the country of license plates |
| `recipes` | Changes a recipe to serve more people |
| `subtitles` | Moves the subtitles of a video in time |
| `subway` | Finds the trip with the fewest stops |
| `thumbnails` | Makes small versions of pictures |
| `timetable` | Prints the departures of a bus terminal |
| `tracks` | Draws the path of a run |
| `vitals` | Summarizes blood pressure readings |
| `weather` | Finds the highest measure of a weather station |
| `wildfire` | Simulates a fire in a forest |

## Commands

From the root of the repository. The second one is for the evaluation only:

```sh
go -C examples/eval2 test -race ./...
DOCKER_CONTEXT=colima-brasa examples/eval2/collect-linux.sh <new directory>
```

The script collects one CPU and one heap profile of each service in Linux
containers, one service at a time, under the conditions of
`examples/collect-linux.sh`, and writes `<new directory>/conditions.txt` and
`<new directory>/<service>/{cpu.pb.gz,heap.pb.gz,load.txt}`. The fixed load of
each service is in its `testdata/requests.txt`, sent by `../load`.

To try the script without touching these services, use one of the first set:

```sh
MODULE=eval DOCKER_CONTEXT=colima-brasa examples/eval2/collect-linux.sh <new directory> tariffs
```
