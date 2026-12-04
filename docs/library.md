# Go library

```bash
go get github.com/otfabric/go-modbus-capture
```

Standard library only; Go 1.26 or later. API reference:
[pkg.go.dev/github.com/otfabric/go-modbus-capture](https://pkg.go.dev/github.com/otfabric/go-modbus-capture).

| Package | Use it to |
|---|---|
| [`capture`](https://pkg.go.dev/github.com/otfabric/go-modbus-capture/capture) | work with the model: `Header`, `Target`, `Stream`, `Sample`, `End`; the `Reader` and `Writer` interfaces; `ReadAll`, `Copy`, `Diff`; the rule `Checker` |
| [`mbcap`](https://pkg.go.dev/github.com/otfabric/go-modbus-capture/mbcap) | read and write binary `.mbcap` files; `ReadIndex`; `Repair` |
| [`jsonl`](https://pkg.go.dev/github.com/otfabric/go-modbus-capture/jsonl) | read and write JSON Lines |
| [`mbcsv`](https://pkg.go.dev/github.com/otfabric/go-modbus-capture/mbcsv) | read and write long CSV; write the wide CSV view |
| [`edit`](https://pkg.go.dev/github.com/otfabric/go-modbus-capture/edit) | filter, trim, split and merge captures |

Every encoding implements the same two interfaces, so code written against `capture.Reader` and
`capture.Writer` works with all of them:

```go
type Reader interface {
	Header() Header
	Next() (Record, error) // Target, Stream, Sample or End; io.EOF after the last one
}

type Writer interface {
	WriteTarget(t Target) error
	WriteStream(s Stream) error
	WriteSample(s Sample) error
	Close(end End) error // End{} when the end is unknown
}
```

## Writing a capture

A recorder creates the writer with the header, defines its targets and streams, writes one sample per
answered request, and closes with the capture end.

```go
start := time.Now() // wall-clock start; time.Since(start) below uses the monotonic clock
h := capture.Header{TickNS: capture.DefaultTickNS, WallStart: start, Producer: "my-recorder 1.0"}

f, err := os.Create("site.mbcap")
if err != nil {
	return err
}
defer f.Close()

w, err := mbcap.NewWriter(f, h, nil) // nil: deflate, 256 samples per data block
if err != nil {
	return err
}
if err := w.WriteTarget(capture.Target{ID: 1, Label: "Inverter A", Transport: capture.TransportTCP,
	Host: "192.168.2.201", Port: 502, Unit: 21}); err != nil {
	return err
}
if err := w.WriteStream(capture.Stream{ID: 1, Target: 1, Role: capture.RolePoll}); err != nil {
	return err
}

// For every answered request: the raw PDUs, at the time the response arrived.
err = w.WriteSample(capture.Sample{
	Stream:   1,
	At:       h.Ticks(time.Since(start)),
	Request:  []byte{0x03, 0x10, 0x00, 0x00, 0x02},
	Response: []byte{0x03, 0x04, 0x00, 0x01, 0x01, 0xa7},
})

// ...

return w.Close(capture.End{Known: true, At: h.Ticks(time.Since(start))})
```

- **Times** are ticks since the start. Use `h.Ticks(time.Since(start))`: Go's `time.Since` reads the
  monotonic clock, so wall-clock steps do not distort the capture.
- **Definitions first.** Write a target before its streams and a stream before its samples. New targets and
  streams may be added at any point, for example when a scan finds a new unit.
- **What gets dropped.** A writer silently drops exception responses unless `Header.Exceptions` is set, and
  in a change-only capture (`Header.ChangeOnly`) every response equal to the previous response to the same
  request of the same stream. Anything else that breaks a rule (a write function, an undefined stream, a
  PDU longer than 253 bytes) is an error wrapping `capture.ErrCorrupt`.
- **Live capture.** Call `w.Flush()` on a timer: it ends the open data block and flushes it, after which
  the file is readable up to there. For low-latency live capture pass
  `&mbcap.Options{Compression: mbcap.NoCompression}`.
- **Long recordings.** A binary file holds about 1.7 million data blocks, because its index is one block
  of at most 32 MiB: with a `Flush` every second that is about 20 days. `WriteSample` returns an error
  wrapping `capture.ErrCorrupt` for the sample that no longer fits. The writer stays usable: `Close` it, and
  continue in a new file.
- **Close once.** `Close` completes the capture; a second `Close` and a write after it are errors. A `Close`
  that refuses its end (an end before a sample) leaves the writer open, so it can be called again.
- **The writer copies.** Once a call has returned, the PDUs and tag maps passed to it are yours again.
- **Not concurrent.** A writer is not safe for concurrent use. Serialise calls, for example by funnelling
  samples from all poll goroutines through one channel.
- `jsonl.NewWriter(w, h)` and `mbcsv.NewWriter(w, h)` work the same way, without options.

## Reading a capture

```go
f, err := os.Open("site.mbcap")
if err != nil {
	return err
}
defer f.Close()

r, err := mbcap.NewReader(f) // jsonl.NewReader, mbcsv.NewReader for the text encodings
if err != nil {
	return err
}
h := r.Header()
for {
	rec, err := r.Next()
	if err == io.EOF {
		break
	}
	if errors.Is(err, capture.ErrTruncated) {
		break // cut short, for example by a crash: everything before is valid, the end is unknown
	}
	if err != nil {
		return err // capture.ErrCorrupt: not a valid capture
	}
	switch v := rec.(type) {
	case capture.Target:
		// a device: v.ID, v.Label, v.Transport, v.Host, v.Port, v.Serial, v.Unit
	case capture.Stream:
		// how its data was acquired: v.ID, v.Target, v.Role
	case capture.Sample:
		fmt.Printf("%v stream %d: % x -> % x\n", h.Duration(v.At), v.Stream, v.Request, v.Response)
	case capture.End:
		// the capture end: values hold until h.Duration(v.At)
	}
}
```

- Records come in file order. Definitions always precede the samples that use them; the `End`, if any, is
  last. Sample times may go back slightly (concurrent streams).
- Readers check every rule of the model as they go. A record a reader returns is valid; you do not need to
  validate it again.
- Readers bound every length and count, and are fuzzed: they are safe on untrusted files.
- What a reader returns is yours: the header and every record are copies, with their own PDUs and tag maps.
- Stop at the first error, as the loop above does. After an error the binary reader returns the same error
  from every later `Next`; the JSON Lines and CSV readers go on with the line or row after the one in error.
- A reader is not safe for concurrent use.
- `capture.ReadAll(r)` loads a whole capture into a `*capture.Capture` (header, targets, streams, samples,
  end). It returns what it read so far together with the error. A loaded capture takes memory in proportion
  to its samples, whatever the size of the file: a compressed binary file can be far smaller. The loop above
  holds one data block at a time (at most 65 536 samples).
- Whole-capture operations have a memory budget. `ReadAll` stops with an error wrapping `capture.ErrBudget`
  before it holds more than 16 777 216 samples (`capture.DefaultMaxSamples`) or 1 GiB
  (`capture.DefaultMaxBytes`), counting 64 bytes (`capture.SampleCost`) plus the PDUs of each sample.
  `edit.Merge` and `mbcsv.WriteWide` have the same default, and `edit.Split` counts the request templates
  its parts hold against it. To raise a limit or turn it off, pass a
  `capture.Budget` to `capture.ReadAllBudget`, `edit.MergeBudget`, `edit.SplitBudget` or `mbcsv.WriteWideBudget`; a zero field
  is its default and `capture.NoLimit` turns it off:

  ```go
  c, err := capture.ReadAllBudget(r, capture.Budget{MaxSamples: 100 << 20, MaxBytes: 8 << 30})
  if errors.Is(err, capture.ErrBudget) {
  	// larger than 100 Mi samples or 8 GiB: stream it with Next instead
  }
  ```

## Errors

| Error | Meaning | What to do |
|---|---|---|
| `io.EOF` from `Next` | the capture ended normally | done |
| wraps `capture.ErrTruncated` | the input ended early: inside a record or block, or a binary file without its index | use what was read; the end is unknown. `mbcap.Repair` rewrites a binary file |
| wraps `capture.ErrCorrupt` | not a valid encoding, a checksum mismatch, or a record that breaks a rule | reject the file; `mbcap.Repair` can salvage a binary file with damaged blocks |
| wraps `capture.ErrBudget` | a whole-capture operation would hold more than its `capture.Budget` | work record by record with `Next`, or raise the budget for a capture you trust |

Error messages name the line (text encodings) or byte offset (binary) where the problem is.

## Converting

`capture.Copy` streams any reader into any writer, so conversion is two constructors and one call:

```go
r, err := jsonl.NewReader(in)
if err != nil {
	return err
}
w, err := mbcap.NewWriter(out, r.Header(), nil)
if err != nil {
	return err
}
return capture.Copy(w, r) // closes w with the capture end
```

Conversion between the lossless encodings is exact. `capture.Equal(a, b)` and `capture.Diff(a, b)`
compare two loaded captures.

## Working with values

The library never decodes register contents, but it splits FC01–04 responses into raw per-address
values, which is what a consumer needs to build per-address timelines:

```go
if av, ok := capture.SplitAddresses(&sample); ok {
	for i, v := range av.Values {
		// av.Function (1-4), address int(av.Start)+i, raw value v:
		// 0/1 for coils and discrete inputs, an unsigned 16-bit word for registers
	}
}
```

It returns false for other functions, exception responses, and responses whose size does not match the
request. For a chart-ready table, `mbcsv.WriteWide(w, c)` writes the [wide CSV view](encodings.md#wide-csv-view).

## Editing captures

The `edit` package derives new captures. Each operation takes an `edit.OpenFunc`, which opens the writer
for the result once the operation knows the result's header, and a provenance step that is appended to
the header's `provenance` tag.

```go
open := func(h capture.Header) (capture.Writer, error) { return mbcap.NewWriter(out, h, nil) }

// Keep FC03 samples of target 2 between 1 h and 3 h.
from, to := h.Ticks(time.Hour), h.Ticks(3*time.Hour)
sel := edit.Selection{Targets: []uint32{2}, Functions: []uint8{0x03}, From: &from, To: &to}
stats, err := edit.Filter(r, sel, "my-tool filter", open)
```

| Function | Does |
|---|---|
| `Filter(src, sel, step, open)` | keeps a selection; ids, times and wall-clock start unchanged |
| `Trim(src, from, to, step, open)` | keeps a window and rebases it to tick 0 (the wall-clock start moves with it) |
| `Split(src, by, step, open)` | writes one capture per target (`ByTarget`), stream (`ByStream`) or function code (`ByFunction`); `open` gets the part's key. Every part stays open until `src` ends; at most 4 096 parts |
| `Merge(inputs, mode, step, open)` | combines loaded captures, rebased exactly on their wall-clock starts, ids renumbered; `Interleave` by time or `Concatenate`. The inputs are not changed; the samples written share their PDUs with them |

An operation that returns an error has not closed the writers it opened: their output is incomplete, and the
caller discards it (as `mbcapctl` does with its temporary files).

## Binary file extras

- `mbcap.ReadIndex(r io.ReaderAt, size)` reads the index of a complete file from its end, without reading
  the data: the capture end and, per data block, its offset, time range and streams.
- `mbcap.Repair(dst, src, opts)` rewrites a truncated or damaged file with a new index and reports what it
  kept (`RepairReport`).
- `Reader.SkipCorrupt = true` makes a reader skip blocks with a bad checksum instead of failing.
- `mbcap.Options` sets the compression (`Deflate`, `NoCompression`) and the block size (`BlockSamples`,
  at most 65 536, and `BlockBytes`, at most 16 MiB).

## Testing your code

`testdata/` in the repository holds small, hand-checkable captures in all three encodings: every read
function, several targets, a paged FC43 read, exceptions, change-only, and damaged binary files (truncated,
checksum error, unknown block type). They make good fixtures for code that consumes captures.
