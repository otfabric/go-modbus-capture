// SPDX-License-Identifier: MIT

package capture

import (
	"errors"
	"fmt"
	"io"
)

// The default budget of the whole-capture operations (ReadAll, edit.Merge,
// mbcsv.WriteWide, and edit.Split for the request templates of its parts):
// about 16.8 million samples and 1 GiB.
const (
	DefaultMaxSamples = 1 << 24
	DefaultMaxBytes   = 1 << 30
)

// NoLimit as a field of a Budget turns that limit off.
const NoLimit = -1

// SampleCost is what a sample counts for in a budget besides its PDUs: the
// size of a Sample in memory on a 64-bit platform.
const SampleCost = 64

// ErrBudget is wrapped by the error of a whole-capture operation that would
// need more samples or bytes than its Budget allows. The operation returns
// it before it allocates for them.
var ErrBudget = errors.New("capture: over the memory budget")

// Budget bounds what a whole-capture operation holds in memory: the number
// of samples, and the bytes they take, counted as SampleCost plus the length
// of the request and response PDUs of each sample (Sample.Cost). A file
// stores repeated samples in a few bytes, so a small file can hold a capture
// far larger than itself: the budget bounds the capture, not the file.
//
// A zero field takes its default (DefaultMaxSamples, DefaultMaxBytes), and
// NoLimit, or any negative value, turns that limit off. The zero Budget is
// the default.
type Budget struct {
	// MaxSamples is the most samples the operation holds.
	MaxSamples int64
	// MaxBytes is the most bytes the samples the operation holds count for.
	MaxBytes int64
}

// limit resolves a field of a Budget: the default for 0, -1 for no limit.
func limit(v, def int64) int64 {
	switch {
	case v == 0:
		return def
	case v < 0:
		return NoLimit
	}
	return v
}

// Limits returns the limits of b with the defaults filled in; NoLimit stands
// for a limit that is off.
func (b Budget) Limits() (maxSamples, maxBytes int64) {
	return limit(b.MaxSamples, DefaultMaxSamples), limit(b.MaxBytes, DefaultMaxBytes)
}

// Check returns nil when samples and bytes fit b, and otherwise an error
// wrapping ErrBudget that names the limit they exceed.
func (b Budget) Check(samples, bytes int64) error {
	maxSamples, maxBytes := b.Limits()
	if maxSamples != NoLimit && samples > maxSamples {
		return fmt.Errorf("%w: more than %d samples", ErrBudget, maxSamples)
	}
	if maxBytes != NoLimit && bytes > maxBytes {
		return fmt.Errorf("%w: more than %d bytes", ErrBudget, maxBytes)
	}
	return nil
}

// Cost returns what s counts for in a Budget: SampleCost plus the length of
// its PDUs.
func (s *Sample) Cost() int64 {
	return SampleCost + int64(len(s.Request)) + int64(len(s.Response))
}

// Cost returns what c counts for in a Budget: its samples, and the sum of
// their costs (Sample.Cost). Targets and streams are not counted: a file
// stores each of them in full, so they take memory in proportion to the file.
func (c *Capture) Cost() (samples, bytes int64) {
	for i := range c.Samples {
		bytes += c.Samples[i].Cost()
	}
	return int64(len(c.Samples)), bytes
}

// ReadAllBudget reads every record of r, as ReadAll does, within b. Before it
// keeps a sample that would take the capture beyond b, it returns the
// capture read so far with an error wrapping ErrBudget. It grows the array of
// samples by about a quarter at a time, never beyond the samples b allows.
func ReadAllBudget(r Reader, b Budget) (*Capture, error) {
	maxSamples, maxBytes := b.Limits()
	// The most samples the array may hold: each costs at least SampleCost.
	room := int64(-1)
	if maxSamples != NoLimit {
		room = maxSamples
	}
	if maxBytes != NoLimit && (room == NoLimit || maxBytes/SampleCost < room) {
		room = maxBytes / SampleCost
	}
	c := &Capture{Header: r.Header()}
	var bytes int64
	for {
		rec, err := r.Next()
		if err == io.EOF {
			return c, nil
		}
		if err != nil {
			return c, err
		}
		s, ok := rec.(Sample)
		if !ok {
			c.add(rec)
			continue
		}
		n, cost := int64(len(c.Samples))+1, s.Cost()
		if err := b.Check(n, bytes+cost); err != nil {
			return c, err
		}
		bytes += cost
		if len(c.Samples) == cap(c.Samples) {
			grown := make([]Sample, len(c.Samples), grow(int64(len(c.Samples)), room))
			copy(grown, c.Samples)
			c.Samples = grown
		}
		c.Samples = append(c.Samples, s)
	}
}

// grow returns the capacity for an array of samples that is full at n: about
// a quarter more, at least 64, and no more than room unless room is NoLimit.
func grow(n, room int64) int {
	next := n + n/4 + 64
	if room != NoLimit && next > room {
		next = room
	}
	return int(next)
}
