// SPDX-License-Identifier: MIT

package dense

import (
	"bytes"
	"io"
	"testing"

	"github.com/otfabric/go-modbus-capture/capture"
	"github.com/otfabric/go-modbus-capture/mbcap"
)

// A dense file is small and reads back as the samples it was written with.
func TestFile(t *testing.T) {
	const n = 70_000
	b, err := File(n)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > 2<<10 {
		t.Errorf("%d samples take %d bytes", n, len(b))
	}
	r, err := mbcap.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	samples := 0
	for {
		rec, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if s, ok := rec.(capture.Sample); ok {
			if !bytes.Equal(s.Request, Request) || !bytes.Equal(s.Response, Response) || s.At != capture.Ticks(samples) {
				t.Fatalf("sample %d: %+v", samples, s)
			}
			samples++
		}
	}
	if samples != n {
		t.Fatalf("%d samples, want %d", samples, n)
	}
}
