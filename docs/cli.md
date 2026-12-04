# mbcapctl

`mbcapctl` works with capture files: it inspects, verifies, converts, combines, splits, filters, trims
and repairs them. It **never opens a Modbus connection**. Recording from devices and replaying captures
are done by other tools, such as [`modbusctl`](https://github.com/otfabric/modbusctl).

## Install

See [Install mbcapctl](../README.md#install-mbcapctl) in the README: a one-line installer for Linux,
macOS and Windows.

## Common behaviour

- **Any encoding in.** Inputs are detected from their content: `.mbcap`, `.mbcap.jsonl` and `.mbcap.csv`
  all work, whatever their name. `-` reads standard input.
- **Encoding out by name.** The output encoding follows the file extension (`.mbcap`, `.jsonl`, `.csv`,
  `.wide.csv`), or `--format mbcap|jsonl|csv|wide-csv`. `-` writes standard output (JSON Lines unless
  `--format` says otherwise).
- **Safe outputs.** Outputs are written to a temporary file next to the destination and renamed into place
  only when the command succeeds. An output that is also an input is refused.
- **Provenance.** `cat`, `merge`, `split`, `filter` and `trim` add their command and flags (not file names)
  to the `provenance` header tag, for example `mbcapctl 0.0.1 filter --fc=3 --to=2s`. `convert` and
  `repair` copy the capture as it is.
- **Flags anywhere.** Flags may come before or after the file arguments.
- **Times** are offsets from the capture start: a Go duration (`90s`, `1m30s`, `250ms`) or an exact number
  of ticks with a `t` suffix (`1234t`).
- **Function codes** are decimal, as in "FC43" (`--fc 3,4,43`), or hex with `0x` (`--fc 0x2b`).
- **Exit codes**: 0 success, 1 failure (for example an invalid file), 2 usage error, 3 over the memory
  budget (see below).

Options for binary output, on every command that writes files:

| Flag | Default | Meaning |
|---|---|---|
| `--format` | from the extension | `mbcap`, `jsonl`, `csv` or `wide-csv` |
| `--compression` | `deflate` | data block compression: `deflate` or `none` |
| `--block-samples` | `256` | samples per data block (at most 65 536; a larger number is taken as 65 536) |

### Memory budget

`cat`, `merge` and `convert` to wide CSV hold whole captures in memory, and memory follows the number of
samples, not the size of the file: a binary file of 8 KiB can hold a million samples that take about
320 MiB. These commands have a memory budget, the library's default, which they apply to every capture
they hold together. `split` counts the request templates of its parts against `--max-bytes` (see
[split](#split)):

| Flag | Default | Meaning |
|---|---|---|
| `--max-samples` | `16777216` | the most samples the command holds, or `none` |
| `--max-bytes` | `1GiB` | the most bytes its samples take, counted as 64 bytes per sample plus its PDUs, with a `KiB`, `MiB`, `GiB` or `TiB` suffix, or `none` |

A command that needs more stops before it holds it, writes nothing, and exits with 3:

```
$ mbcapctl merge -o site.mbcap big.mbcap
mbcapctl merge: big.mbcap: capture: over the memory budget: more than 1073741824 bytes
mbcapctl merge: the capture needs more memory than --max-samples=16777216 and --max-bytes=1GiB allow: raise them, or set them to none
```

Raise the budget for a capture you know to be large (`--max-bytes 8GiB`). The flags do not go into the
`provenance` tag. The other commands work record by record and have no budget.

## info

```
mbcapctl info [--json] FILE
```

Summarises a capture: header, mode, end, sample counts, function mix, targets, and per stream the sample
count, distinct requests, time span, median interval between two samples of the same request, and
functions. `stat` is the same command.

```
$ mbcapctl info example.mbcap
File:         example.mbcap (mbcap)
Producer:     modbusctl 3.0.0
Start:        2026-10-14T13:14:24.701149Z
Tick:         1µs
Mode:         full capture
End:          4.0008s
Samples:      5 (0 exception responses), first at 0s, last at 3.5s
Data blocks:  1

Functions:
  FC03 (0x03)  Read Holding Registers                               4
  FC43 (0x2b)  Encapsulated Interface (Read Device Identification)  1

Targets:
  1  "Inverter A"  tcp 192.168.2.201:502  unit 21

Streams:
  id  target  role      label              samples  requests  first  last     interval  functions
  1   1       poll      "holding 4096 x2"  4        1         0s     3.0009s  1.00045s  03
  2   1       identity  -                  1        1         3.5s   3.5s     -         2b
```

`--json` prints the same summary as JSON, for scripts and GUIs (times in ticks). A truncated file is
summarised up to where it ends, and `info` says so.

`info` and `dump` print the strings of a capture (producer, tags, labels, roles, hosts, serial devices) as
text. Labels are always quoted. Any other string is printed as it is when all its characters are
printable, and as a quoted Go string with escapes (`"a\x1b[2Jb\n"`) when it holds a control character, a
line break or another character that is not printable. Error messages of every command are printed on one
line with the same escapes, and `info --json` writes such characters as `\u` escapes.

## verify

```
mbcapctl verify FILE...
```

Reads every file completely and checks block checksums, structure, the index, and every rule of the model.
Prints one line per file and fails if any file fails.

```
$ mbcapctl verify example.mbcap truncated.mbcap
example.mbcap: ok (mbcap, 5 samples, end at 4000800 ticks)
truncated.mbcap: FAIL: mbcap: offset 220: capture: truncated: input ends inside a block (run mbcapctl repair)
mbcapctl verify: 1 of 2 files failed
```

## dump

```
mbcapctl dump [--wall] FILE
```

Lists every record. Sample times are shown as ticks and as an offset from the start, or with `--wall` as
wall-clock times.

```
$ mbcapctl dump example.mbcap
header  format=mbcap tick=1µs start=2026-10-14T13:14:24.701149Z producer="modbusctl 3.0.0"
target  1 "Inverter A" tcp 192.168.2.201:502 unit=21
stream  1 target=1 role=poll label="holding 4096 x2"
stream  2 target=1 role=identity label=-
sample             0             +0s  s1   0310000002               -> 0304000101a7
sample       1000450       +1.00045s  s1   0310000002               -> 0304000101a7
sample       2001100        +2.0011s  s1   0310000002               -> 0304000101a8
sample       3000900        +3.0009s  s1   0310000002               -> 0304000101a8
sample       3500000           +3.5s  s2   2b0e0100                 -> 2b0e0101000003000441434d45010258310203312e30
end          4000800        +4.0008s
```

## convert

```
mbcapctl convert [--format F] [--compression C] [--block-samples N] [--max-samples N] [--max-bytes SIZE] IN OUT
```

Converts between the lossless encodings, in any direction, or writes the wide CSV view.

```bash
mbcapctl convert capture.mbcap capture.mbcap.jsonl
```

```bash
mbcapctl convert capture.mbcap.csv capture.mbcap
```

```bash
mbcapctl convert capture.mbcap registers.wide.csv
```

The wide view covers FC01–04; `convert` reports how many exception or malformed samples it left out.
It holds the whole capture, within the [memory budget](#memory-budget), which also counts 16 bytes for
each FC01–04 sample and 128 for each column of the view. The lossless conversions stream and have no
budget.

## cat and merge

```
mbcapctl cat   [--max-samples N] [--max-bytes SIZE] -o OUT IN...
mbcapctl merge [--max-samples N] [--max-bytes SIZE] -o OUT IN...
```

Combine captures into one. Both rebase every input on the earliest wall-clock start (the output's tick
is chosen so that every time stays exact) and renumber targets and streams from 1 in input order.
`cat` keeps each input's samples together, in input order; `merge` interleaves all samples by time.

The output keeps the producer and header tags that all inputs share, lists the input file names in the
`source` tag, is change-only only if every input is, and records exceptions if any input does. Its end is
the latest input end, or unknown if any input has none.

Both hold every input in memory, within the [memory budget](#memory-budget): the inputs count together,
and the merged capture adds 64 bytes per sample.

```bash
mbcapctl merge -o site.mbcap inverter.mbcap meter.mbcap gateway.mbcap.jsonl
```

## split

```
mbcapctl split --by target|stream|fc [--dir DIR] [--format F] [--max-bytes SIZE] IN
```

Writes one capture per target, per stream, or per function code, named after the input:
`capture.target-1.mbcap`, `capture.stream-3.mbcap`, `capture.fc-03.mbcap`. Parts keep the input's ids,
header and end; each holds only the definitions its samples need. Prints the files it wrote.

Every part is an open file until the input ends, so a capture splits into at most 4 096 parts. With more
targets or streams than that, `split` fails and writes nothing: `filter` a selection first, and split
that. A binary part holds its open data block but no compressor: the parts share them, so a split holds
one at a time.

A part holds each distinct request of its samples, as a template and while its data block is open, so a
request shared by many parts is held many times. `split` counts each distinct request of each part twice
and each distinct request of the input once, as 64 bytes plus its length, against the
[memory budget](#memory-budget) (`--max-bytes`, 1 GiB by default; `--max-samples` does not apply), and
beyond it stops with exit code 3 and writes no part.

```bash
mbcapctl split --by stream --dir parts capture.mbcap
```

## filter

```
mbcapctl filter [--from T] [--to T] [--target IDS] [--stream IDS] [--fc FCS] IN OUT
```

Keeps part of a capture without changing anything that remains: same ids, same times, same wall-clock
start. All conditions must hold.

| Flag | Keeps |
|---|---|
| `--from T`, `--to T` | samples with `from ≤ at < to`; with `--to`, a later recorded end moves to `to` |
| `--target IDS` | these targets and their streams |
| `--stream IDS` | these streams, and only the targets they belong to |
| `--fc FCS` | samples of these function codes |

Lists are comma-separated and the flags may be repeated.

```bash
mbcapctl filter capture.mbcap identity.mbcap --fc 43
```

```bash
mbcapctl filter capture.mbcap morning.mbcap --target 2 --from 1h --to 3h
```

## trim

```
mbcapctl trim [--from T] [--to T] IN OUT
```

Cuts a capture to a time window and rebases it so that `--from` becomes time 0; the wall-clock start moves
with it, so every sample keeps its wall-clock time. Values sampled before the window are not carried into
it.

```bash
mbcapctl trim --from 10m --to 20m capture.mbcap ten-minutes.mbcap
```

## repair

```
mbcapctl repair IN OUT
```

Rewrites a truncated or damaged binary file as a complete one, with a new index and footer. It keeps every
complete block, skips blocks whose checksum fails, and stops at the point where the file is cut. The end
is kept if the old index survived, and unknown otherwise. The output is always `.mbcap`; convert it
afterwards if needed.

```
$ mbcapctl repair crashed.mbcap repaired.mbcap
repaired.mbcap: kept 4 samples, input was truncated, capture end unknown
```

## version

```
mbcapctl version [--json]
```

Prints one line: the version, tag (left out when the build has none), commit, build date, Go version and
platform. `--json` prints the same as one line of JSON, with the keys `name`, `version`, `tag`, `commit`,
`built`, `libraries`, `go` and `platform`. A build that is not a release (`go build`, `go run`) is `dev`;
`go install ...@vX.Y.Z` reports X.Y.Z.

```
$ mbcapctl version
mbcapctl 0.2.0 (tag v0.2.0, commit 1802d0f9afe8642d1e278120b76fcdfac967cb9e, built 2026-11-05T15:41:49Z, go1.26.10, linux/amd64)
$ mbcapctl version --json
{"name":"mbcapctl","version":"0.2.0","tag":"v0.2.0","commit":"1802d0f9afe8642d1e278120b76fcdfac967cb9e","built":"2026-11-05T15:41:49Z","libraries":[],"go":"go1.26.10","platform":"linux/amd64"}
```

## completion

```
mbcapctl completion bash|zsh|fish|powershell
```

Prints a shell completion script. How to install it: [Shell completion](../README.md#shell-completion).
