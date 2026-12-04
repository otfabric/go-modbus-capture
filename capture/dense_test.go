// SPDX-License-Identifier: MIT

package capture_test

import (
	"bytes"
	"errors"
	"runtime"
	"testing"

	"github.com/otfabric/go-modbus-capture/capture"
	"github.com/otfabric/go-modbus-capture/internal/dense"
	"github.com/otfabric/go-modbus-capture/mbcap"
)

// denseSamples is the number of samples of the dense file of the tests: in
// about 8 KiB, a capture of about 330 MiB once read.
const denseSamples = 1 << 20

// A file of a few KiB that holds a large capture: ReadAllBudget stops at its
// budget with ErrBudget, and allocates in proportion to the budget, not to
// the capture.
func TestReadAllBudgetOnADenseFile(t *testing.T) {
	file, err := dense.File(denseSamples)
	if err != nil {
		t.Fatal(err)
	}
	if len(file) > 16<<10 {
		t.Fatalf("the dense file takes %d bytes", len(file))
	}
	whole := denseSamples * (capture.SampleCost + int64(len(dense.Request)+len(dense.Response)))
	// The binary reader decodes a data block at a time, 65 536 samples
	// here: what it allocates for the first sample.
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	r, err := mbcap.NewReader(bytes.NewReader(file))
	for err == nil {
		var rec capture.Record
		if rec, err = r.Next(); rec != nil {
			if _, ok := rec.(capture.Sample); ok {
				break
			}
		}
	}
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	block := after.TotalAlloc - before.TotalAlloc
	for _, b := range []capture.Budget{{MaxBytes: 4 << 20}, {MaxSamples: 10_000}} {
		var c *capture.Capture
		runtime.ReadMemStats(&before)
		r, err := mbcap.NewReader(bytes.NewReader(file))
		if err == nil {
			c, err = capture.ReadAllBudget(r, b)
		}
		runtime.ReadMemStats(&after)
		if !errors.Is(err, capture.ErrBudget) {
			t.Fatalf("%+v: err = %v, want ErrBudget", b, err)
		}
		samples, bytes := c.Cost()
		if b.Check(samples, bytes) != nil || samples == 0 {
			t.Fatalf("%+v: kept %d samples, %d bytes", b, samples, bytes)
		}
		// The samples kept, the array that holds them as it grew, and one
		// decoded data block of the reader.
		alloc := after.TotalAlloc - before.TotalAlloc
		if limit := block + uint64(3*bytes); alloc > limit {
			t.Fatalf("%+v: allocated %d bytes for %d samples (%d bytes), limit %d; the whole capture is %d bytes",
				b, alloc, samples, bytes, limit, whole)
		}
	}
}
