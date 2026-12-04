// SPDX-License-Identifier: MIT

package edit

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"runtime"
	"testing"
	"time"

	"github.com/otfabric/go-modbus-capture/capture"
	"github.com/otfabric/go-modbus-capture/internal/dense"
	"github.com/otfabric/go-modbus-capture/mbcap"
)

// heapWriter is a binary part of a split that measures the live heap when
// the first part is closed, which is when every part is open.
type heapWriter struct {
	capture.Writer
	peak *uint64
}

func (w heapWriter) Close(end capture.End) error {
	if *w.peak == 0 {
		*w.peak = liveHeap()
	}
	return w.Writer.Close(end)
}

func liveHeap() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// A split into 4096 compressed binary parts, every one of which has written
// a data block, holds less than 16 KiB per part: the parts share their
// compressors. The open function measures the heap as the parts open and
// stops the split once it is over the budget, so that the test stays cheap
// when it fails.
func TestSplitManyPartsWithinBudget(t *testing.T) {
	const parts = maxSplitParts
	const budget = parts * 16 << 10
	src := &listReader{h: capture.Header{TickNS: 1000, WallStart: time.Unix(0, 0)}, err: io.EOF}
	src.recs = append(src.recs, capture.Target{ID: 1})
	for i := 1; i <= parts; i++ {
		src.recs = append(src.recs, capture.Stream{ID: uint32(i), Target: 1})
	}
	for round := range 2 {
		for i := 1; i <= parts; i++ {
			src.recs = append(src.recs, capture.Sample{Stream: uint32(i), At: capture.Ticks(round),
				Request: []byte{3, 0, 0, 0, 1}, Response: []byte{3, 2, byte(i >> 8), byte(i)}})
		}
	}
	base := liveHeap()
	var peak uint64
	opened := 0
	counts, err := Split(src, ByStream, "", func(_ string, h capture.Header) (capture.Writer, error) {
		opened++
		if opened%256 == 0 {
			if now := liveHeap(); now > base+budget {
				held := now - base
				return nil, fmt.Errorf("%d parts hold %d bytes, budget %d", opened-1, held, budget)
			}
		}
		// A data block a sample: each part compresses a block before the
		// next part opens.
		w, err := mbcap.NewWriter(io.Discard, h, &mbcap.Options{BlockSamples: 1})
		return heapWriter{w, &peak}, err
	})
	if err != nil || len(counts) != parts {
		t.Fatalf("%d parts, err %v", len(counts), err)
	}
	t.Logf("%d open parts hold %d bytes", parts, peak-min(base, peak))
	if held := peak - min(base, peak); held > budget {
		t.Fatalf("%d open parts hold %d bytes, budget %d", parts, held, budget)
	}
}

// The parts of a split are the bytes that a filter of each part writes: the
// parts sharing compressors changes nothing in what they write.
func TestSplitPartsMatchFilter(t *testing.T) {
	src := capture.Capture{Header: capture.Header{TickNS: 1000, WallStart: time.Unix(0, 0)}}
	for i := uint32(1); i <= 3; i++ {
		src.Targets = append(src.Targets, capture.Target{ID: i})
		src.Streams = append(src.Streams, capture.Stream{ID: i, Target: i})
	}
	for k := range 3000 {
		i := uint32(k%3 + 1)
		resp := []byte{3, 4, byte(k >> 8), byte(k), byte(i), byte(k % 7)}
		src.Samples = append(src.Samples, capture.Sample{Stream: i, At: capture.Ticks(k), Request: []byte{3, 0, byte(i), 0, 2}, Response: resp})
	}
	src.End = capture.End{Known: true, At: 3000}
	parts := map[string]*bytes.Buffer{}
	opts := &mbcap.Options{BlockSamples: 64}
	_, err := Split(reader(t, &src), ByStream, "", func(key string, h capture.Header) (capture.Writer, error) {
		parts[key] = &bytes.Buffer{}
		return mbcap.NewWriter(parts[key], h, opts)
	})
	if err != nil || len(parts) != 3 {
		t.Fatalf("%d parts, err %v", len(parts), err)
	}
	for i := uint32(1); i <= 3; i++ {
		var want bytes.Buffer
		if _, err := Filter(reader(t, &src), Selection{Streams: []uint32{i}}, "", func(h capture.Header) (capture.Writer, error) {
			return mbcap.NewWriter(&want, h, opts)
		}); err != nil {
			t.Fatal(err)
		}
		key := SplitKey(ByStream, i, i, 3)
		if !bytes.Equal(parts[key].Bytes(), want.Bytes()) {
			t.Fatalf("part %s differs from a filter of its stream", key)
		}
	}
}

// A file of about 1.5 MiB in which 4096 streams share 200 requests of
// 253 bytes: split by stream, every part would hold every request as a
// template, and in its open data block: several hundred MiB in all. Within a
// budget of 64 MiB, the split stops with ErrBudget, holding no more than the
// budget, the parts themselves and a data block of the reader.
func TestSplitTemplatesWithinBudget(t *testing.T) {
	const streams, requests = maxSplitParts, 200
	file, err := dense.Templates(streams, requests)
	if err != nil {
		t.Fatal(err)
	}
	if len(file) > 4<<20 {
		t.Fatalf("the file takes %d bytes", len(file))
	}
	const budget = 64 << 20
	r, err := mbcap.NewReader(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	var writers []capture.Writer
	base := liveHeap()
	_, err = SplitBudget(r, ByStream, "", func(_ string, h capture.Header) (capture.Writer, error) {
		w, err := mbcap.NewWriter(io.Discard, h, nil)
		writers = append(writers, w)
		return w, err
	}, capture.Budget{MaxBytes: budget})
	now := liveHeap()
	held := now - min(base, now)
	runtime.KeepAlive(writers)
	runtime.KeepAlive(r)
	t.Logf("%d-byte file, %d parts: %d bytes held, err %v", len(file), len(writers), held, err)
	if !errors.Is(err, capture.ErrBudget) || len(writers) != streams {
		t.Fatalf("%d parts, err = %v, want ErrBudget", len(writers), err)
	}
	// The budget, the parts (TestSplitManyPartsWithinBudget) and one data
	// block of the reader.
	if limit := uint64(budget + streams*16<<10 + 32<<20); held > limit {
		t.Fatalf("the split holds %d bytes, limit %d", held, limit)
	}
}

// SplitBudget counts each distinct request of the input once, and of each
// part twice, as capture.SampleCost plus its length: the exact budget splits, one byte
// less is ErrBudget before the part is written to, and Split (the default
// budget) and no limit split the same.
func TestSplitBudgetExact(t *testing.T) {
	const streams, requests = 16, 10
	file, err := dense.Templates(streams, requests)
	if err != nil {
		t.Fatal(err)
	}
	per := int64(capture.SampleCost + capture.MaxPDULen)
	need := requests*per + 2*streams*requests*per
	split := func(b capture.Budget) (map[string]int, error) {
		r, err := mbcap.NewReader(bytes.NewReader(file))
		if err != nil {
			t.Fatal(err)
		}
		return SplitBudget(r, ByStream, "", func(_ string, h capture.Header) (capture.Writer, error) {
			return mbcap.NewWriter(io.Discard, h, nil)
		}, b)
	}
	for _, b := range []capture.Budget{{MaxBytes: need}, {}, {MaxBytes: capture.NoLimit}} {
		if counts, err := split(b); err != nil || len(counts) != streams || counts["stream-1"] != requests {
			t.Fatalf("%+v: %v, err %v", b, counts, err)
		}
	}
	counts, err := split(capture.Budget{MaxBytes: need - 1})
	if !errors.Is(err, capture.ErrBudget) {
		t.Fatalf("one byte less: err = %v", err)
	}
	// The last sample is the one refused.
	total := 0
	for _, n := range counts {
		total += n
	}
	if total != streams*requests-1 {
		t.Fatalf("one byte less: %d samples written", total)
	}
}
