// SPDX-License-Identifier: MIT

package mbcsv

import (
	"bytes"
	"runtime"
	"testing"

	"github.com/otfabric/go-modbus-capture/capture"
)

// coils is a capture of n FC01 samples of 2000 coils each, at the start
// address of every sample from starts, one tick apart. The PDUs are shared.
func coils(n int, starts ...uint16) *capture.Capture {
	c := &capture.Capture{Header: header(), Targets: []capture.Target{{ID: 1}}, Streams: []capture.Stream{{ID: 1, Target: 1}}}
	resp := append([]byte{0x01, 250}, bytes.Repeat([]byte{0x55}, 250)...)
	reqs := make([][]byte, len(starts))
	for i, a := range starts {
		reqs[i] = []byte{0x01, byte(a >> 8), byte(a), 0x07, 0xd0}
	}
	for i := range n {
		c.Samples = append(c.Samples, capture.Sample{Stream: 1, At: capture.Ticks(i), Request: reqs[i%len(reqs)], Response: resp})
	}
	return c
}

// heapOnWrite measures the live heap on its first write: WriteWide writes
// the column names once it has gone through every sample.
type heapOnWrite struct{ heap uint64 }

func (h *heapOnWrite) Write(p []byte) (int, error) {
	if h.heap == 0 {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		h.heap = m.HeapAlloc
	}
	return len(p), nil
}

// The view holds a few bytes for each sample, not the values of the sample:
// 2000 coils would take 4000 bytes.
func TestWriteWideHoldsLittlePerSample(t *testing.T) {
	const n = 5000
	c := coils(n, 0)
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	h := &heapOnWrite{}
	if _, err := WriteWide(h, c); err != nil {
		t.Fatal(err)
	}
	runtime.KeepAlive(c)
	held := int64(h.heap) - int64(m.HeapAlloc)
	// 16 bytes for each sample and 128 for each column, with room for the
	// growth of the arrays.
	if per := held / n; per > 64+2000*128/n {
		t.Fatalf("the view holds %d bytes for each of %d samples", per, n)
	}
}
