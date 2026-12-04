// SPDX-License-Identifier: MIT

// Package dense writes small binary files that hold large captures, for the
// tests of the memory budget. File repeats the same FC03 sample of 125
// registers in data blocks of 65 536 samples: about 8 bytes per 1 000 samples
// in the file, about 330 bytes per sample once read. Templates writes many
// streams that share long requests, which a split holds once per part.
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

// TemplateRequest returns request i of a Templates file: an FC08 request
// (sub-function 0, return query data) of capture.MaxPDULen bytes.
func TemplateRequest(i int) []byte {
	req := make([]byte, capture.MaxPDULen)
	req[0] = 0x08
	req[3], req[4], req[5], req[6] = byte(i>>24), byte(i>>16), byte(i>>8), byte(i)
	return req
}

// Templates returns a binary file of one target and streams streams, in
// which every stream reads each of requests requests (TemplateRequest) once,
// request after request. The requests are stored once in the file, as
// templates; split by stream, each part holds every one of them.
func Templates(streams, requests int) ([]byte, error) {
	var buf bytes.Buffer
	// The header is valid: NewWriter returns no error for it.
	w, _ := mbcap.NewWriter(&buf, capture.Header{TickNS: 1000, WallStart: time.Unix(1_700_000_000, 0).UTC()},
		&mbcap.Options{BlockSamples: 1 << 16, BlockBytes: mbcap.MaxBlockRaw})
	err := w.WriteTarget(capture.Target{ID: 1, Transport: capture.TransportTCP, Host: "h", Port: 502, Unit: 1})
	for i := 1; i <= streams && err == nil; i++ {
		err = w.WriteStream(capture.Stream{ID: uint32(i), Target: 1})
	}
	resp := []byte{0x08, 0x00, 0x00, 0x01}
	at := capture.Ticks(0)
	for r := 0; r < requests && err == nil; r++ {
		req := TemplateRequest(r)
		for i := 1; i <= streams && err == nil; i++ {
			err = w.WriteSample(capture.Sample{Stream: uint32(i), At: at, Request: req, Response: resp})
		}
		at++
	}
	err = errors.Join(err, w.Close(capture.End{Known: true, At: at}))
	return buf.Bytes(), err
}
