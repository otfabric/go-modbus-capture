# Limitations

What go-modbus-capture does not do, or does not yet promise. The non-goals in
full: [REQUIREMENTS.md](REQUIREMENTS.md) section 3.

## Scope not implemented

- **Capturing and replaying.** No recorder, replayer, Modbus client or server,
  and no network or serial I/O. These belong to
  [modbusctl](https://github.com/otfabric/modbusctl).
- **Writes.** Captures hold the read functions of the Modbus specification only.
  Write, vendor, user-defined and unknown function codes are invalid.
- **Decoding values.** Registers stay raw words, bits and PDUs. There is no
  decoded export and no export to third-party viewers.
- **Latency, retries, timeouts, link events and connection state** are not
  recorded.
- **MCAP v1** cannot be read.

## Format stability

- The format is draft 0.1: implemented, not frozen. It is frozen as 1.0 after
  the binary coding is calibrated on real captures, and 1.0 readers will not
  read 0.x files ([docs/FORMAT.md](docs/FORMAT.md)).
- The size numbers in [docs/SIZE-MODEL.md](docs/SIZE-MODEL.md) are from
  synthetic data ([REQUIREMENTS.md](REQUIREMENTS.md) section 15).
- Wide CSV is a one-way view. Binary, JSON Lines and long CSV round-trip
  losslessly.

## Input limits

Readers and writers refuse input beyond the limits in
[docs/FORMAT.md](docs/FORMAT.md) section 1, such as 4 MiB per JSON Lines line
or CSV row, 4 096 fields per CSV row and 65 536 samples per binary data block.

- **A binary file holds about 1.7 million data blocks.** Its index is one
  block of at most 32 MiB. With the default of 256 samples per block that is
  about 440 million samples; a recorder that calls `Flush` once per second
  fills the index in about 20 days. The writer returns an error for the sample
  that no longer fits and the file still closes. Continuing in a new file is
  up to the recorder: nothing here rotates files.
- **`edit.Split` and `mbcapctl split` write at most 4 096 parts.** A capture
  with more targets or streams than that is split in steps, a selection at a
  time (`edit.Filter`, `mbcapctl filter`). The number is fixed: there is no
  option for it.
- **The format version** of a binary file has a minor version of at most
  2^31-1.

## Memory

- A binary reader holds one decoded data block at a time: up to 65 536
  samples, each with its own request and response PDU, which is about 40 MiB
  when every PDU has the largest size. The size of the block in the file says
  little about it: repeated responses take a few bytes there.
- Whole-capture operations have a memory budget. `capture.ReadAll`,
  `edit.Merge` and `mbcsv.WriteWide` hold a whole capture, and so do
  `mbcapctl merge`, `mbcapctl cat` and `mbcapctl convert` to wide CSV: memory
  in proportion to the number of samples and the size of their PDUs, not to
  the size of the file. A binary file of 8 KiB can hold a million samples
  that take about 320 MiB once read. The budget bounds them: by default 16 777 216
  samples (`capture.DefaultMaxSamples`) and 1 GiB (`capture.DefaultMaxBytes`),
  where a sample counts for 64 bytes (`capture.SampleCost`) plus its PDUs.
  The operation returns an error wrapping `capture.ErrBudget` before it holds
  more. `capture.ReadAllBudget`, `edit.MergeBudget` and `mbcsv.WriteWideBudget`
  take another `capture.Budget`, with a limit raised or turned off
  (`capture.NoLimit`); `mbcapctl` has `--max-samples` and `--max-bytes`.
- What the budget counts: `ReadAll` the capture it reads. `Merge` its inputs
  and the merged capture, whose samples share their PDUs with the inputs (64
  bytes a sample). `WriteWide` the capture and its view: 16 bytes for each
  FC01–04 sample and 128 for each column. `mbcapctl` counts every capture a
  command holds against one budget. Targets and streams are not counted: a
  file stores each of them in full. Memory in use can exceed the budget by
  what the reader and the runtime hold besides, such as one decoded data
  block.
- The other operations and commands work record by record.
- `edit.Split` keeps every part open until the input ends: up to 4 096
  writers, and in `mbcapctl split` as many open files. A binary part holds
  its open data block (with the default options at most 256 samples or about
  64 KiB), its request templates and a 4 KiB output buffer. It holds no
  compressor: binary writers share their compressors (about 1 MiB each) and
  hold one only while they compress a data block, so a split holds one at a
  time. A split into 4 096 parts of small blocks holds about 6 KiB a part. A
  closed part holds nothing.
- A request that the samples of many parts share is held by each of those
  parts: as a template, and as the key of its last response while the data
  block is open. A file of 1.5 MiB in which 4 096 streams share 200 requests
  of 253 bytes would make a split by stream hold several hundred MiB. Split
  has the same memory budget: it counts each distinct request of each part
  twice, and each distinct request of the input once, as 64 bytes plus its
  length, against `MaxBytes` (1 GiB by default; `MaxSamples` does not apply),
  and returns an error wrapping `capture.ErrBudget` before it writes the
  sample that would exceed it. `edit.SplitBudget` takes another budget, and
  `mbcapctl split` has `--max-bytes`. Parts in a text encoding, which keep no
  templates, count the same.

## Verification

- Tested with this repository's own golden files, unit tests and fuzz targets.
  No independent implementation of MBCAP exists to test against.
- Certification: none. MBCAP is an OT Fabric format, not a standard of any body.
