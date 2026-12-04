// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otfabric/go-modbus-capture/capture"
	"github.com/otfabric/go-modbus-capture/internal/dense"
)

// A file of a few KiB that holds a capture larger than the budget: cat,
// merge and convert to wide-csv stop with exit code 3 and say which flags
// raise the budget, and write nothing.
func TestMemoryBudgetExitCode(t *testing.T) {
	dir := t.TempDir()
	file, err := dense.File(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "dense.mbcap")
	if err := os.WriteFile(in, file, 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.mbcap")
	wide := filepath.Join(dir, "out.wide.csv")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"merge", "--max-bytes", "4MiB", "-o", out, in}, "--max-samples=16777216 and --max-bytes=4MiB allow"},
		{[]string{"cat", "--max-samples", "1000", "-o", out, in, in}, "--max-samples=1000 and --max-bytes=1GiB allow"},
		{[]string{"convert", "--max-samples", "1000", in, wide}, "more than 1000 samples"},
		{[]string{"convert", "--max-bytes=3000KiB", in, wide}, "more than 3072000 bytes"},
	} {
		r := mbcapctl(t, tc.args...)
		if r.code != exitBudget || !strings.Contains(r.stderr, "over the memory budget") || !strings.Contains(r.stderr, tc.want) {
			t.Errorf("%s: exit %d\n%s", strings.Join(tc.args, " "), r.code, r.stderr)
		}
		if !strings.Contains(r.stderr, "raise them, or set them to none") {
			t.Errorf("%s: no hint\n%s", strings.Join(tc.args, " "), r.stderr)
		}
		for _, p := range []string{out, wide} {
			if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s: %s written", strings.Join(tc.args, " "), p)
			}
		}
	}
}

// The flags raise the budget or turn it off; they apply to the inputs
// together and to the merge, and they do not go into the provenance tag.
func TestMemoryBudgetFlags(t *testing.T) {
	dir := t.TempDir()
	in := golden("example.mbcap") // 5 samples
	out := filepath.Join(dir, "m.mbcap")
	if r := mbcapctl(t, "merge", "--max-samples", "9", "-o", out, in, in); r.code != exitBudget {
		t.Fatalf("10 samples within 9: %+v", r)
	}
	for _, args := range [][]string{
		{"--max-samples", "10"},
		{"--max-samples", "none", "--max-bytes", "none"},
		{"--max-bytes", "1TiB"},
	} {
		mustRun(t, append([]string{"merge", "-o", out, in, in}, args...)...)
		m := load(t, out)
		if len(m.Samples) != 10 || strings.Contains(m.Header.Tags[capture.TagProvenance], "max-") {
			t.Fatalf("%v: %d samples, provenance %q", args, len(m.Samples), m.Header.Tags[capture.TagProvenance])
		}
	}
	wide := filepath.Join(dir, "v.wide.csv")
	mustRun(t, "convert", "--max-samples", "5", in, wide)
	if r := mbcapctl(t, "convert", "--max-samples", "4", in, wide); r.code != exitBudget {
		t.Fatalf("5 samples within 4: %+v", r)
	}
	// The defaults are the library's.
	r := mbcapctl(t, "merge", "-h")
	if !strings.Contains(r.stderr, "(default 16777216)") || !strings.Contains(r.stderr, "(default 1GiB)") {
		t.Fatalf("merge -h:\n%s", r.stderr)
	}
}

func TestMemoryBudgetFlagValues(t *testing.T) {
	in := golden("example.mbcap")
	out := filepath.Join(t.TempDir(), "m.mbcap")
	for _, tc := range []struct {
		flag, value, want string
	}{
		{"--max-samples", "0", "positive number"},
		{"--max-samples", "-1", "positive number"},
		{"--max-samples", "1KiB", "positive number"},
		{"--max-bytes", "0", "positive size"},
		{"--max-bytes", "2XB", "positive size"},
		{"--max-bytes", "8388608TiB", "positive size"},
	} {
		r := mbcapctl(t, "merge", tc.flag, tc.value, "-o", out, in)
		if r.code != exitUsage || !strings.Contains(r.stderr, tc.want) {
			t.Errorf("%s %s: %+v", tc.flag, tc.value, r)
		}
	}
	for v, want := range map[countFlag]string{
		{v: capture.NoLimit}:     "none",
		{v: 3 << 20, size: true}: "3MiB",
		{v: 5 << 40, size: true}: "5TiB",
		{v: 1536, size: true}:    "1536",
		{v: 1 << 20}:             "1048576",
	} {
		if got := v.String(); got != want {
			t.Errorf("%+v: %q, want %q", v, got, want)
		}
	}
}

// split counts the request templates of its parts against --max-bytes: a
// file in which 64 streams share 200 requests of 253 bytes needs about 8 MiB,
// so a budget of 1 MiB stops it with exit code 3 and no part written, and
// the default splits it.
func TestMemoryBudgetSplit(t *testing.T) {
	dir := t.TempDir()
	file, err := dense.Templates(64, 200)
	if err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "shared.mbcap")
	if err := os.WriteFile(in, file, 0o600); err != nil {
		t.Fatal(err)
	}
	parts := filepath.Join(dir, "parts")
	if err := os.Mkdir(parts, 0o700); err != nil {
		t.Fatal(err)
	}
	r := mbcapctl(t, "split", "--by", "stream", "--max-bytes", "1MiB", "--dir", parts, in)
	if r.code != exitBudget || !strings.Contains(r.stderr, "request templates") || !strings.Contains(r.stderr, "--max-bytes=1MiB") {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	if entries, _ := os.ReadDir(parts); len(entries) != 0 {
		t.Fatalf("%d files left in the parts directory", len(entries))
	}
	r = mustRun(t, "split", "--by", "stream", "--dir", parts, in)
	if n := strings.Count(r.stdout, "\n"); n != 64 {
		t.Fatalf("%d parts:\n%s", n, r.stdout)
	}
	if c := load(t, filepath.Join(parts, "shared.stream-1.mbcap")); len(c.Samples) != 200 ||
		strings.Contains(c.Header.Tags[capture.TagProvenance], "max-") {
		t.Fatalf("part 1: %d samples, provenance %q", len(c.Samples), c.Header.Tags[capture.TagProvenance])
	}
}
