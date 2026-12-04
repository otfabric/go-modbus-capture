// SPDX-License-Identifier: MIT

package mbcsv

import (
	"errors"
	"strings"
	"testing"

	"github.com/otfabric/go-modbus-capture/capture"
)

// WriteWideBudget counts the capture, each sample in the view and each
// column: one byte too few is ErrBudget, before anything is written.
func TestWriteWideBudget(t *testing.T) {
	c := coils(10, 0, 2000)
	samples, bytes := c.Cost()
	need := bytes + 10*wideUpdateCost + 4000*wideColumnCost
	for _, tc := range []struct {
		b  capture.Budget
		ok bool
	}{
		{capture.Budget{MaxBytes: need}, true},
		{capture.Budget{MaxBytes: need - 1}, false},
		{capture.Budget{MaxBytes: bytes}, false},
		{capture.Budget{MaxBytes: bytes - 1}, false},
		{capture.Budget{MaxSamples: samples - 1, MaxBytes: capture.NoLimit}, false},
		{capture.Budget{MaxSamples: capture.NoLimit, MaxBytes: capture.NoLimit}, true},
	} {
		var out strings.Builder
		st, err := WriteWideBudget(&out, c, tc.b)
		if tc.ok {
			if err != nil || st.Rows != 10 || st.Columns != 4000 {
				t.Errorf("%+v: %+v, err %v", tc.b, st, err)
			}
			continue
		}
		if !errors.Is(err, capture.ErrBudget) || out.Len() != 0 {
			t.Errorf("%+v: err = %v after writing %d bytes, want ErrBudget and nothing written", tc.b, err, out.Len())
		}
	}
	// WriteWide is the default budget.
	var a, b strings.Builder
	if _, err := WriteWide(&a, c); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteWideBudget(&b, c, capture.Budget{}); err != nil || a.String() != b.String() {
		t.Fatalf("WriteWide and WriteWideBudget with the zero budget differ, err %v", err)
	}
}
