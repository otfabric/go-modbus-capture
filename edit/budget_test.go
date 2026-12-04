// SPDX-License-Identifier: MIT

package edit

import (
	"bytes"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/otfabric/go-modbus-capture/capture"
	"github.com/otfabric/go-modbus-capture/internal/dense"
	"github.com/otfabric/go-modbus-capture/mbcap"
)

// samplesCapture is a capture of n samples whose PDUs are shared, with a
// response of size bytes.
func samplesCapture(wall time.Time, n, size int) *capture.Capture {
	c := oneCapture(wall)
	resp := make([]byte, size)
	c.Samples = make([]capture.Sample, n)
	for i := range c.Samples {
		c.Samples[i] = capture.Sample{Stream: 1, At: capture.Ticks(i), Request: []byte{3, 0, 0, 0, 1}, Response: resp}
	}
	c.End.At = capture.Ticks(n)
	return c
}

// allocated returns the bytes f allocates.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// MergeBudget counts the inputs and the merged capture: a budget one sample
// or one byte too small is ErrBudget, returned before the merged capture is
// allocated or the output opened.
func TestMergeBudget(t *testing.T) {
	const n = 5000
	inputs := []Input{
		{Name: "a", Capture: samplesCapture(time.Unix(0, 0), n, 4)},
		{Name: "b", Capture: samplesCapture(time.Unix(10, 0), n, 4)},
	}
	const samples, bytes = 2 * n, 2 * n * (capture.SampleCost + 5 + 4 + capture.SampleCost)
	for _, tc := range []struct {
		b  capture.Budget
		ok bool
	}{
		{capture.Budget{MaxSamples: samples}, true},
		{capture.Budget{MaxSamples: samples - 1}, false},
		{capture.Budget{MaxBytes: bytes}, true},
		{capture.Budget{MaxBytes: bytes - 1}, false},
		{capture.Budget{MaxSamples: capture.NoLimit, MaxBytes: capture.NoLimit}, true},
	} {
		opened := false
		open := func(capture.Header) (capture.Writer, error) { opened = true; return &failWriter{}, nil }
		var st Stats
		var err error
		alloc := allocated(func() { st, err = MergeBudget(inputs, Interleave, "", open, tc.b) })
		if tc.ok {
			if err != nil || st.SamplesOut != samples {
				t.Errorf("%+v: %d samples, err %v", tc.b, st.SamplesOut, err)
			}
			continue
		}
		if !errors.Is(err, capture.ErrBudget) || opened {
			t.Errorf("%+v: err = %v, opened %v; want ErrBudget, not opened", tc.b, err, opened)
		}
		if alloc > 4<<10 {
			t.Errorf("%+v: allocated %d bytes before refusing; the merged samples take %d", tc.b, alloc, samples*capture.SampleCost)
		}
	}
}

// Merge holds at most the default budget: inputs that count for more than
// DefaultMaxBytes are ErrBudget, and MergeBudget raises the budget.
func TestMergeDefaultBudget(t *testing.T) {
	// 32 samples of 32 MiB each count for just over 1 GiB; the responses
	// share one buffer.
	inputs := []Input{
		{Name: "a", Capture: samplesCapture(time.Unix(0, 0), 16, 32<<20)},
		{Name: "b", Capture: samplesCapture(time.Unix(10, 0), 16, 32<<20)},
	}
	open := func(capture.Header) (capture.Writer, error) { return &failWriter{}, nil }
	if _, err := Merge(inputs, Concatenate, "", open); !errors.Is(err, capture.ErrBudget) {
		t.Fatalf("err = %v, want ErrBudget", err)
	}
	for _, b := range []capture.Budget{{MaxBytes: 2 << 30}, {MaxBytes: capture.NoLimit}} {
		if st, err := MergeBudget(inputs, Concatenate, "", open, b); err != nil || st.SamplesOut != 32 {
			t.Fatalf("%+v: %d samples, err %v", b, st.SamplesOut, err)
		}
	}
}

// A file of a few KiB that holds a large capture: reading it within a budget
// stops at the budget, and merging what was read with itself is refused
// before the merge allocates.
func TestMergeDenseFile(t *testing.T) {
	file, err := dense.File(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	budget := capture.Budget{MaxBytes: 4 << 20}
	r, err := mbcap.NewReader(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	c, err := capture.ReadAllBudget(r, budget)
	if !errors.Is(err, capture.ErrBudget) {
		t.Fatalf("reading: err = %v, want ErrBudget", err)
	}
	inputs := []Input{{Name: "a", Capture: c}, {Name: "b", Capture: c}}
	open := func(capture.Header) (capture.Writer, error) { return &failWriter{}, nil }
	alloc := allocated(func() { _, err = MergeBudget(inputs, Interleave, "", open, budget) })
	if !errors.Is(err, capture.ErrBudget) || alloc > 4<<10 {
		t.Fatalf("merging: err = %v after allocating %d bytes, want ErrBudget", err, alloc)
	}
}
