// SPDX-License-Identifier: MIT

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/otfabric/go-modbus-capture/capture"
	"github.com/otfabric/go-modbus-capture/edit"
	"github.com/otfabric/go-modbus-capture/internal/format"
	"github.com/otfabric/go-modbus-capture/mbcap"
	"github.com/otfabric/go-modbus-capture/mbcsv"
)

// writeTo opens path as a capture output in its encoding and returns an
// edit.OpenFunc for it. finish commits the file once the operation succeeded,
// or removes it.
func (e *env) writeTo(path string, inputs ...string) (open edit.OpenFunc, finish func(error) error, err error) {
	f, err := outputFormat(path)
	if err != nil {
		return nil, nil, err
	}
	if f == format.WideCSV {
		return nil, nil, usageErr("wide-csv is a view: write it with mbcapctl convert")
	}
	if _, err := binaryOptions(); err != nil {
		return nil, nil, err
	}
	out, err := e.create(path, inputs...)
	if err != nil {
		return nil, nil, err
	}
	open = func(h capture.Header) (capture.Writer, error) { return writerFor(out, f, h) }
	finish = func(opErr error) error {
		if opErr != nil {
			out.abort()
			return opErr
		}
		return out.commit()
	}
	return open, finish, nil
}

func runConvert(e *env, _ *flag.FlagSet, args []string) error {
	if len(args) != 2 {
		return usageErr("convert takes an input and an output file")
	}
	src, dst := args[0], args[1]
	f, err := outputFormat(dst)
	if err != nil {
		return err
	}
	if f == format.WideCSV {
		c, err := e.readAll(src, &meter{b: budget()})
		if err != nil {
			return err
		}
		out, err := e.create(dst, src)
		if err != nil {
			return err
		}
		st, err := mbcsv.WriteWideBudget(out.w, c, budget())
		if err != nil {
			out.abort()
			return err
		}
		if st.Skipped > 0 {
			_, _ = fmt.Fprintf(e.stderr, "mbcapctl convert: left out %d exception or malformed FC01-04 samples\n", st.Skipped)
		}
		return out.commit()
	}
	in, err := e.open(src)
	if err != nil {
		return err
	}
	defer in.close()
	open, finish, err := e.writeTo(dst, src)
	if err != nil {
		return err
	}
	// Conversion is lossless: the header, producer and tags stay as they are.
	w, err := open(in.r.Header())
	if err != nil {
		return finish(err)
	}
	return finish(capture.Copy(w, in.r))
}

func convertFlags(fs *flag.FlagSet) {
	outputFlags(fs)
	budgetFlags(fs)
}

var mergeOut string

func mergeFlags(fs *flag.FlagSet) {
	outputFlags(fs)
	budgetFlags(fs)
	mergeOut = ""
	pathVar(fs, &mergeOut, "o", "", "output file (required)", captureExts...)
}

func runCat(e *env, _ *flag.FlagSet, args []string) error {
	return runMergeMode(e, args, edit.Concatenate)
}

func runMerge(e *env, _ *flag.FlagSet, args []string) error {
	return runMergeMode(e, args, edit.Interleave)
}

func runMergeMode(e *env, args []string, mode edit.MergeMode) error {
	if mergeOut == "" || len(args) == 0 {
		return usageErr("need -o OUT and at least one input")
	}
	// The inputs count together against the budget, and the merge counts
	// them with the merged capture.
	m := &meter{b: budget()}
	var inputs []edit.Input
	for _, path := range args {
		c, err := e.readAll(path, m)
		if err != nil {
			return err
		}
		inputs = append(inputs, edit.Input{Name: filepath.Base(path), Capture: c})
	}
	open, finish, err := e.writeTo(mergeOut, args...)
	if err != nil {
		return err
	}
	_, err = edit.MergeBudget(inputs, mode, e.step, open, m.b)
	return finish(err)
}

var (
	splitBy  string
	splitDir string
)

func splitFlags(fs *flag.FlagSet) {
	outputFlags(fs)
	budgetFlags(fs)
	splitBy, splitDir = "", ""
	choiceVar(fs, &splitBy, "by", "", "split per target, stream or fc (required)", "target", "stream", "fc")
	dirVar(fs, &splitDir, "dir", ".", "directory for the parts")
}

func runSplit(e *env, _ *flag.FlagSet, args []string) error {
	if len(args) != 1 {
		return usageErr("split takes one input file")
	}
	var by edit.SplitBy
	switch splitBy {
	case "target":
		by = edit.ByTarget
	case "stream":
		by = edit.ByStream
	case "fc", "function":
		by = edit.ByFunction
	default:
		return usageErr("--by must be target, stream or fc")
	}
	src := args[0]
	in, err := e.open(src)
	if err != nil {
		return err
	}
	defer in.close()

	// Parts are named after the input: capture.mbcap → capture.stream-1.mbcap.
	f := in.format
	if outOpts.format != "" {
		if f, err = format.Parse(outOpts.format); err != nil {
			return usageErr("%v", err)
		}
	}
	if f == format.WideCSV {
		return usageErr("wide-csv is a view: convert the parts afterwards")
	}
	base, ext := splitName(filepath.Base(src), f)
	outs := map[string]*output{}
	_, err = edit.SplitBudget(in.r, by, e.step, func(key string, h capture.Header) (capture.Writer, error) {
		out, err := e.create(filepath.Join(splitDir, base+"."+key+ext), src)
		if err != nil {
			return nil, err
		}
		outs[key] = out
		return writerFor(out, f, h)
	}, budget())
	for _, key := range sortedKeys(outs) {
		out := outs[key]
		if err != nil {
			out.abort()
			continue
		}
		if cerr := out.commit(); cerr != nil {
			err = cerr
		}
		_, _ = fmt.Fprintln(e.stdout, out.path)
	}
	return err
}

// splitName returns the base name of src without its capture extension, and
// the extension of the parts.
func splitName(src string, f format.Format) (string, string) {
	base := src
	for _, ext := range []string{".mbcap.jsonl", ".mbcap.csv", ".mbcap", ".jsonl", ".csv"} {
		if b, ok := strings.CutSuffix(strings.ToLower(base), ext); ok {
			base = base[:len(b)]
			break
		}
	}
	switch f {
	case format.JSONL:
		return base, ".mbcap.jsonl"
	case format.CSV:
		return base, ".mbcap.csv"
	default:
		return base, ".mbcap"
	}
}

var filterOpts struct {
	from, to                    timeFlag
	targets, streams, functions listFlag
}

func filterFlags(fs *flag.FlagSet) {
	outputFlags(fs)
	filterOpts.from, filterOpts.to = timeFlag{}, timeFlag{}
	filterOpts.targets = listFlag{bits: 32}
	filterOpts.streams = listFlag{bits: 32}
	filterOpts.functions = listFlag{bits: 8}
	fs.Var(&filterOpts.from, "from", "keep samples at or after this time since the start (duration such as 90s, or ticks such as 1234t)")
	fs.Var(&filterOpts.to, "to", "keep samples before this time since the start")
	fs.Var(&filterOpts.targets, "target", "keep these target ids (comma-separated, repeatable)")
	fs.Var(&filterOpts.streams, "stream", "keep these stream ids (comma-separated, repeatable)")
	fs.Var(&filterOpts.functions, "fc", "keep these function codes, decimal as in FC43, or 0x-prefixed hex (comma-separated, repeatable)")
}

func runFilter(e *env, _ *flag.FlagSet, args []string) error {
	if len(args) != 2 {
		return usageErr("filter takes an input and an output file")
	}
	in, err := e.open(args[0])
	if err != nil {
		return err
	}
	defer in.close()
	h := in.r.Header()
	sel := edit.Selection{
		Targets:   filterOpts.targets.u32(),
		Streams:   filterOpts.streams.u32(),
		Functions: filterOpts.functions.u8(),
		From:      filterOpts.from.resolve(h),
		To:        filterOpts.to.resolve(h),
	}
	open, finish, err := e.writeTo(args[1], args[0])
	if err != nil {
		return err
	}
	st, err := edit.Filter(in.r, sel, e.step, open)
	if err == nil {
		_, _ = fmt.Fprintf(e.stderr, "mbcapctl filter: kept %d of %d samples\n", st.SamplesOut, st.SamplesIn)
	}
	return finish(err)
}

var trimOpts struct{ from, to timeFlag }

func trimFlags(fs *flag.FlagSet) {
	outputFlags(fs)
	trimOpts.from, trimOpts.to = timeFlag{}, timeFlag{}
	fs.Var(&trimOpts.from, "from", "start of the window, which becomes time 0 (duration such as 90s, or ticks such as 1234t)")
	fs.Var(&trimOpts.to, "to", "end of the window (exclusive)")
}

func runTrim(e *env, _ *flag.FlagSet, args []string) error {
	if len(args) != 2 {
		return usageErr("trim takes an input and an output file")
	}
	if !trimOpts.from.set && !trimOpts.to.set {
		return usageErr("trim needs --from and/or --to")
	}
	in, err := e.open(args[0])
	if err != nil {
		return err
	}
	defer in.close()
	h := in.r.Header()
	open, finish, err := e.writeTo(args[1], args[0])
	if err != nil {
		return err
	}
	_, err = edit.Trim(in.r, trimOpts.from.resolve(h), trimOpts.to.resolve(h), e.step, open)
	return finish(err)
}

func runRepair(e *env, _ *flag.FlagSet, args []string) error {
	if len(args) != 2 {
		return usageErr("repair takes an input and an output file")
	}
	src, dst := args[0], args[1]
	f, err := outputFormat(dst)
	if err != nil {
		return err
	}
	if f != format.Binary {
		return usageErr("repair writes mbcap; convert the repaired file afterwards")
	}
	opts, err := binaryOptions()
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := e.create(dst, src)
	if err != nil {
		return err
	}
	rep, err := mbcap.Repair(out.w, in, opts)
	if err != nil {
		out.abort()
		return fmt.Errorf("%s: %w", src, err)
	}
	if err := out.commit(); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(e.stdout, "%s: kept %d samples", dst, rep.Samples)
	if rep.SkippedBlocks > 0 {
		_, _ = fmt.Fprintf(e.stdout, ", skipped %d damaged blocks", rep.SkippedBlocks)
	}
	if rep.Truncated {
		_, _ = fmt.Fprint(e.stdout, ", input was truncated")
	}
	if rep.Stopped != nil {
		_, _ = fmt.Fprintf(e.stdout, ", stopped at: %s", printable(rep.Stopped.Error()))
	}
	if rep.End.Known {
		_, _ = fmt.Fprintln(e.stdout, ", capture end kept")
	} else {
		_, _ = fmt.Fprintln(e.stdout, ", capture end unknown")
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
