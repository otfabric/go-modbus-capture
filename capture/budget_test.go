// SPDX-License-Identifier: MIT

package capture

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// A zero field of a Budget is its default, a negative one no limit, and Check
// refuses one sample or one byte beyond a limit, naming it.
func TestBudgetLimits(t *testing.T) {
	for _, tc := range []struct {
		b                    Budget
		maxSamples, maxBytes int64
	}{
		{Budget{}, DefaultMaxSamples, DefaultMaxBytes},
		{Budget{MaxSamples: 10}, 10, DefaultMaxBytes},
		{Budget{MaxBytes: 10}, DefaultMaxSamples, 10},
		{Budget{MaxSamples: NoLimit, MaxBytes: -5}, NoLimit, NoLimit},
	} {
		s, b := tc.b.Limits()
		if s != tc.maxSamples || b != tc.maxBytes {
			t.Errorf("%+v: limits %d, %d, want %d, %d", tc.b, s, b, tc.maxSamples, tc.maxBytes)
		}
	}
	for _, tc := range []struct {
		b              Budget
		samples, bytes int64
		limit          string // "" when within the budget
	}{
		{Budget{}, DefaultMaxSamples, DefaultMaxBytes, ""},
		{Budget{}, DefaultMaxSamples + 1, 0, "samples"},
		{Budget{}, 0, DefaultMaxBytes + 1, "bytes"},
		{Budget{MaxSamples: 3, MaxBytes: 100}, 3, 100, ""},
		{Budget{MaxSamples: 3, MaxBytes: 100}, 4, 100, "more than 3 samples"},
		{Budget{MaxSamples: 3, MaxBytes: 100}, 3, 101, "more than 100 bytes"},
		{Budget{MaxSamples: NoLimit, MaxBytes: NoLimit}, 1 << 62, 1 << 62, ""},
	} {
		err := tc.b.Check(tc.samples, tc.bytes)
		if tc.limit == "" {
			if err != nil {
				t.Errorf("%+v, %d samples, %d bytes: %v", tc.b, tc.samples, tc.bytes, err)
			}
			continue
		}
		if !errors.Is(err, ErrBudget) || !strings.Contains(err.Error(), tc.limit) {
			t.Errorf("%+v, %d samples, %d bytes: err = %v, want ErrBudget naming %q", tc.b, tc.samples, tc.bytes, err, tc.limit)
		}
	}
}

func TestSampleAndCaptureCost(t *testing.T) {
	s := Sample{Request: make([]byte, 5), Response: make([]byte, 7)}
	if got := s.Cost(); got != SampleCost+12 {
		t.Fatalf("sample cost %d", got)
	}
	c := &Capture{Targets: []Target{{ID: 1}}, Samples: []Sample{s, s, {}}}
	if n, b := c.Cost(); n != 3 || b != 3*SampleCost+24 {
		t.Fatalf("capture cost %d samples, %d bytes", n, b)
	}
}

// bigReader returns n samples whose response is one shared buffer of size
// bytes, so that each counts for that size without allocating it.
type bigReader struct {
	recs []Record
	err  error // after the records; io.EOF by default
}

func newBigReader(n, size int) *bigReader {
	resp := make([]byte, size)
	r := &bigReader{err: io.EOF}
	r.recs = append(r.recs, Target{ID: 1}, Stream{ID: 1, Target: 1})
	for i := range n {
		r.recs = append(r.recs, Sample{Stream: 1, At: Ticks(i), Request: []byte{3, 0, 0, 0, 1}, Response: resp})
	}
	r.recs = append(r.recs, End{Known: true, At: Ticks(n)})
	return r
}

func (r *bigReader) Header() Header { return Header{TickNS: 1000, WallStart: time.Unix(0, 0)} }
func (r *bigReader) Next() (Record, error) {
	if len(r.recs) == 0 {
		return nil, r.err
	}
	rec := r.recs[0]
	r.recs = r.recs[1:]
	return rec, nil
}

// ReadAll holds at most DefaultMaxBytes of samples: the sample that would
// take it beyond is not kept, and the error wraps ErrBudget. ReadAllBudget
// raises the budget or turns it off.
func TestReadAllDefaultBudget(t *testing.T) {
	const size = 32 << 20 // 32 samples of this size are just over 1 GiB
	c, err := ReadAll(newBigReader(40, size))
	if !errors.Is(err, ErrBudget) || !strings.Contains(err.Error(), "bytes") {
		t.Fatalf("err = %v, want ErrBudget", err)
	}
	if len(c.Samples) != 31 || len(c.Targets) != 1 || len(c.Streams) != 1 {
		t.Fatalf("kept %d samples, %d targets, %d streams", len(c.Samples), len(c.Targets), len(c.Streams))
	}
	if _, b := c.Cost(); b > DefaultMaxBytes {
		t.Fatalf("kept %d bytes", b)
	}
	for _, b := range []Budget{{MaxBytes: 2 << 30}, {MaxSamples: NoLimit, MaxBytes: NoLimit}} {
		c, err := ReadAllBudget(newBigReader(40, size), b)
		if err != nil || len(c.Samples) != 40 || !c.End.Known {
			t.Fatalf("%+v: %d samples, err %v", b, len(c.Samples), err)
		}
	}
}

// The array of samples grows by about a quarter, never beyond the samples
// the budget allows, whichever of its limits is the tighter one.
func TestReadAllBudgetGrowth(t *testing.T) {
	for _, tc := range []struct {
		b          Budget
		keep, room int
	}{
		{Budget{MaxSamples: 1000}, 1000, 1000},
		// Each sample counts for SampleCost and a request of 5 bytes.
		{Budget{MaxSamples: 5000, MaxBytes: 300 * SampleCost}, 300 * SampleCost / (SampleCost + 5), 300},
		{Budget{MaxSamples: 70}, 70, 70},
	} {
		c, err := ReadAllBudget(newBigReader(2000, 0), tc.b)
		if !errors.Is(err, ErrBudget) {
			t.Fatalf("%+v: err = %v", tc.b, err)
		}
		if len(c.Samples) != tc.keep || cap(c.Samples) > tc.room {
			t.Fatalf("%+v: %d samples in an array of %d, want %d in at most %d", tc.b, len(c.Samples), cap(c.Samples), tc.keep, tc.room)
		}
	}
	c, err := ReadAllBudget(newBigReader(2000, 0), Budget{MaxSamples: NoLimit, MaxBytes: NoLimit})
	if err != nil || len(c.Samples) != 2000 || cap(c.Samples) > 2000+2000/4+64 {
		t.Fatalf("no limit: %d samples in an array of %d, err %v", len(c.Samples), cap(c.Samples), err)
	}
}

// ReadAllBudget returns the error of the reader with what it read so far.
func TestReadAllBudgetReaderError(t *testing.T) {
	r := newBigReader(1, 4)
	r.recs = r.recs[:3] // no end
	r.err = errors.New("boom")
	c, err := ReadAllBudget(r, Budget{})
	if err != r.err || len(c.Samples) != 1 || c.End.Known {
		t.Fatalf("%d samples, err %v", len(c.Samples), err)
	}
}
