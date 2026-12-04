// SPDX-License-Identifier: MIT

// Package dense writes small binary files that hold large captures, for the
// tests of the memory budget: the same FC03 sample of 125 registers, repeated
// in data blocks of 65 536 samples, compresses to about 8 bytes per 1 000
// samples, while each sample takes about 330 bytes once read.
package dense

import (
	"bytes"
	"errors"
	"time"

	"github.com/otfabric/go-modbus-capture/capture"
	"github.com/otfabric/go-modbus-capture/mbcap"
)

// Request and Response are the PDUs of every sample of a dense file.
var (
	Request  = []byte{0x03, 0x00, 0x00, 0x00, 125}
	Response = append([]byte{0x03, 250}, make([]byte, 250)...)
)

// File returns a binary file of one target, one stream and n samples, one
// tick apart, with a known end.
func File(n int) ([]byte, error) {
	var buf bytes.Buffer
	// The header is valid: NewWriter returns no error for it.
	w, _ := mbcap.NewWriter(&buf, capture.Header{TickNS: 1000, WallStart: time.Unix(1_700_000_000, 0).UTC()},
		&mbcap.Options{BlockSamples: 1 << 16, BlockBytes: mbcap.MaxBlockRaw})
	err := errors.Join(
		w.WriteTarget(capture.Target{ID: 1, Transport: capture.TransportTCP, Host: "h", Port: 502, Unit: 1}),
		w.WriteStream(capture.Stream{ID: 1, Target: 1}))
	for i := 0; i < n && err == nil; i++ {
		err = w.WriteSample(capture.Sample{Stream: 1, At: capture.Ticks(i), Request: Request, Response: Response})
	}
	err = errors.Join(err, w.Close(capture.End{Known: true, At: capture.Ticks(n)}))
	return buf.Bytes(), err
}
