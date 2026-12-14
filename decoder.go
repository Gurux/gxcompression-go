// --------------------------------------------------------------------------
// Gurux Ltd
//
// Copyright (c) Gurux Ltd.
//
// This file is part of Gurux Device Framework.
//
// Commit: $Format:%H$
// Date:   $Format:%cI$
//
// This software is available under either of the following licenses:
//
// 1. GNU General Public License, version 2 only (GPL-2.0-only).
//    See the LICENSE file included with this distribution.
//
// 2. A commercial license granted by Gurux Ltd under a separate written
//    agreement. Use under this option requires a valid commercial license
//    and is governed by the terms of that agreement.
//
// If you have not obtained a commercial license from Gurux Ltd,
// use of this software is governed by GPL-2.0-only.
//
// Commercial licensing: https://www.gurux.fi/
//
// SPDX-License-Identifier: GPL-2.0-only OR LicenseRef-Gurux-Commercial
// --------------------------------------------------------------------------

package compression

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/bits"
)

// Decoder decompresses complete V.44 streams. Its zero value uses
// [DefaultOptions]. Reusing it starts a new independent stream each time.
// A Decoder must not be used concurrently; separate instances are independent.
type Decoder struct {
	options          Options
	initialized      bool
	history          []byte
	strings          []Entry
	previous         Operation
	previousCodeword int
	previousOrdinal  byte
	ordinalSize      int
	codewordSize     int
	diagnostics      bool
	// OnTrace optionally receives synchronous detached snapshots.
	OnTrace TraceFunc
}

// NewDecoder validates and copies options. Later caller changes cannot affect
// the decoder. Invalid settings return an error wrapping [ErrInvalidOptions].
func NewDecoder(options Options) (*Decoder, error) {
	if err := options.Validate(); err != nil {
		return nil, err
	}
	d := &Decoder{options: options, initialized: true}
	d.Reset()
	return d, nil
}

func (d *Decoder) initialize() {
	if !d.initialized {
		d.options = DefaultOptions()
		d.initialized = true
	}
}

// Reset discards history and the dictionary and restores configured widths.
// It preserves the configured options and callback.
func (d *Decoder) Reset() {
	d.initialize()
	clear(d.strings)
	d.strings = d.strings[:0]
	d.history = d.history[:0]
	d.previous = None
	d.previousCodeword = 0
	d.previousOrdinal = 0
	d.ordinalSize = d.options.DefaultOrdinalSize
	d.codewordSize = d.options.DefaultCodewordSize
	d.diagnostics = true
}

// OrdinalSize returns the current literal width, or its default before first use.
func (d *Decoder) OrdinalSize() int {
	d.initialize()
	if d.ordinalSize == 0 {
		return d.options.DefaultOrdinalSize
	}
	return d.ordinalSize
}

// CodewordSize returns the current dictionary code width.
func (d *Decoder) CodewordSize() int {
	d.initialize()
	if d.codewordSize == 0 {
		return d.options.DefaultCodewordSize
	}
	return d.codewordSize
}

// Strings returns a detached snapshot of the current dictionary.
func (d *Decoder) Strings() []Entry {
	result := append([]Entry(nil), d.strings...)
	for i := range result {
		e := &result[i]
		if d.diagnostics && e.StartPos() >= 0 && e.Position < len(d.history) {
			e.Value = diagnosticValue(d.history[e.StartPos():e.Position+1], d.options.Hex)
		}
	}
	return result
}

// ClearDiagnostics suppresses diagnostic values until the next Reset or decode.
// It preserves the working dictionary and history required for decoding.
func (d *Decoder) ClearDiagnostics() { d.diagnostics = false }

func (d *Decoder) notify(op Operation, value any, index int64, compressed string) error {
	if d.OnTrace == nil {
		return nil
	}
	return d.OnTrace(Trace{Operation: op, Value: value, Index: index, Compressed: compressed, Uncompressed: append([]byte(nil), d.history...), Strings: d.Strings()})
}

func (d *Decoder) appendHistory(value byte) error {
	if d.options.Mode == Stream && len(d.history) >= d.options.HistoryLimit {
		return invalidData("history limit exceeded without REINIT")
	}
	d.history = append(d.history, value)
	return nil
}

func (d *Decoder) addString(length, last int) {
	if length > d.options.MaximumStringLength || 4+len(d.strings) >= d.options.MaxCodewords {
		return
	}
	d.strings = append(d.strings, Entry{Codeword: 4 + len(d.strings), Position: last, Length: length})
}

func (d *Decoder) ordinal(value byte) error {
	if err := d.appendHistory(value); err != nil {
		return err
	}
	switch d.previous {
	case Ordinal:
		d.addString(2, len(d.history)-1)
	case Codeword:
		d.addString(d.strings[d.previousCodeword-4].Length+1, len(d.history)-1)
	}
	d.previous = Ordinal
	d.previousOrdinal = value
	return nil
}

func (d *Decoder) codeword(code int) error {
	next := 4 + len(d.strings)
	if code < 4 || code >= d.options.MaxCodewords || code > next {
		return invalidData("codeword out of range")
	}
	if code == next && (d.previous != Ordinal && d.previous != Codeword) {
		return invalidData("uncreated codeword requires preceding ordinal or codeword")
	}
	if code == next && d.previous == Codeword && d.strings[d.previousCodeword-4].Length >= d.options.MaximumStringLength {
		return invalidData("uncreated string exceeds maximum length")
	}
	outputStart := len(d.history)
	if code < next {
		entry := d.strings[code-4]
		for i := 0; i < entry.Length; i++ {
			if err := d.appendHistory(d.history[entry.StartPos()+i]); err != nil {
				return err
			}
		}
	} else if d.previous == Ordinal {
		if err := d.appendHistory(d.previousOrdinal); err != nil {
			return err
		}
		if err := d.appendHistory(d.previousOrdinal); err != nil {
			return err
		}
	} else {
		entry := d.strings[d.previousCodeword-4]
		for i := 0; i < entry.Length; i++ {
			if err := d.appendHistory(d.history[entry.StartPos()+i]); err != nil {
				return err
			}
		}
		if err := d.appendHistory(d.history[entry.StartPos()]); err != nil {
			return err
		}
	}
	switch d.previous {
	case Ordinal:
		d.addString(2, outputStart)
	case Codeword:
		d.addString(d.strings[d.previousCodeword-4].Length+1, outputStart)
	}
	d.previous = Codeword
	d.previousCodeword = code
	return nil
}

func (d *Decoder) extend(length int) error {
	if d.previous != Codeword || d.previousCodeword-4 >= len(d.strings) {
		return invalidData("extension requires an existing preceding codeword")
	}
	entry := d.strings[d.previousCodeword-4]
	if entry.Length+length > d.options.MaximumStringLength {
		return invalidData("extended string exceeds maximum length")
	}
	source := entry.Position + 1
	for i := 0; i < length; i++ {
		if source+i >= len(d.history) {
			return invalidData("extension source exceeds history")
		}
		if err := d.appendHistory(d.history[source+i]); err != nil {
			return err
		}
	}
	d.addString(entry.Length+length, len(d.history)-1)
	d.previous = StringExtension
	return nil
}

// Decompress decodes a complete byte slice. Malformed input returns an error
// wrapping [ErrInvalidData]; no partial result is returned. Input is not retained.
func (d *Decoder) Decompress(input []byte) ([]byte, error) {
	var output bytes.Buffer
	traceBits := ""
	if d.OnTrace != nil {
		traceBits = bitString(input, int64(len(input))*8)
	}
	if err := d.decode(context.Background(), &output, bytes.NewReader(input), traceBits); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

// Decompress decodes input using default options.
func Decompress(input []byte) ([]byte, error) { var d Decoder; return d.Decompress(input) }

// DecodeBits decodes bits in transmission order. Spaces, CR, LF, dashes and
// braces are ignored; all other nonbinary characters return [ErrInvalidData].
// The final partial byte is padded with zero bits, as in the .NET API.
func (d *Decoder) DecodeBits(input string) ([]byte, error) {
	var output bytes.Buffer
	w := bitWriter{output: &output}
	for _, ch := range input {
		switch ch {
		case '0', '1':
			w.write(int(ch-'0'), 1)
		case ' ', '\r', '\n', '-', '{', '}':
		default:
			return nil, invalidData("invalid binary character")
		}
	}
	w.align()
	return d.Decompress(output.Bytes())
}

// Decode decompresses src into dst and leaves both open. Completed FLUSH or
// REINIT history windows may be written before an error. It propagates I/O,
// context and trace errors unchanged; malformed tokens wrap [ErrInvalidData].
// Cancellation is checked between tokens and reads; callers must arrange for
// cancellation of an already-blocked underlying Read or Write themselves.
// src and dst must be distinct. Total output is unbounded; use a limiting writer
// when processing untrusted input. Packet mode retains the entire decoded packet.
func (d *Decoder) Decode(ctx context.Context, dst io.Writer, src io.Reader) error {
	return d.decode(ctx, dst, src, "")
}

func (d *Decoder) decode(ctx context.Context, dst io.Writer, src io.Reader, traceBits string) (err error) {
	if ctx == nil || dst == nil || src == nil {
		return fmt.Errorf("compression: context, source and destination are required")
	}
	if sameStream(dst, src) {
		return fmt.Errorf("compression: source and destination must differ")
	}
	d.Reset()
	r := newBitReader(&checkedReader{ctx: ctx, input: src})
	r.ctx = ctx
	defer func() {
		if err != nil {
			_ = d.notify(Error, err, r.position, traceBits)
		}
	}()
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = d.notify(Start, nil, 0, traceBits); err != nil {
		return err
	}
	afterCodeword, endedWithFlush := false, false
	written := 0
	for {
		_, ok := r.peek()
		if !ok {
			break
		}
		endedWithFlush = false
		prefix := r.read(1)
		if afterCodeword && prefix == 0 {
			second := r.read(1)
			if second == 1 {
				length := r.extension(d.options.MaximumStringLength)
				if r.err != nil {
					return r.err
				}
				if err = d.extend(length); err != nil {
					return err
				}
				afterCodeword = false
				continue
			}
		}
		afterCodeword = false
		if prefix == 0 {
			value := r.read(d.ordinalSize)
			if r.err != nil {
				return r.err
			}
			if err = d.ordinal(byte(value)); err != nil {
				return err
			}
			continue
		}
		code := r.read(d.codewordSize)
		if r.err != nil {
			return r.err
		}
		switch code {
		case 0:
			return invalidData("transparent mode is unsupported")
		case 1:
			r.align()
			if r.err != nil {
				return r.err
			}
			if d.options.Mode == Packet {
				if _, ok := r.peek(); ok {
					return invalidData("trailing data after packet FLUSH")
				}
				if r.err != nil {
					return r.err
				}
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			if err = writeAll(dst, d.history[written:]); err != nil {
				return err
			}
			written = len(d.history)
			if err = d.notify(Flush, nil, r.position, traceBits); err != nil {
				return err
			}
			endedWithFlush = true
			if d.options.Mode == Packet {
				return d.notify(End, nil, r.position, traceBits)
			}
		case 2:
			next, ok := r.peek()
			if !ok {
				if r.err != nil {
					return r.err
				}
				return invalidData("STEPUP requires a following token")
			}
			op := StepUpCodeword
			if next == 0 {
				if d.ordinalSize == 8 {
					return invalidData("ordinal width exceeded")
				}
				d.ordinalSize++
				op = StepUpOrdinal
			} else {
				maxBits := max(d.options.DefaultCodewordSize, bits.Len(uint(d.options.MaxCodewords-1)))
				if d.codewordSize >= maxBits {
					return invalidData("codeword width exceeded")
				}
				d.codewordSize++
			}
			if err = d.notify(op, nil, r.position, traceBits); err != nil {
				return err
			}
		case 3:
			if d.options.Mode == Packet {
				return invalidData("REINIT is invalid in packet mode")
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			if err = writeAll(dst, d.history[written:]); err != nil {
				return err
			}
			written = 0
			d.Reset()
			if err = d.notify(ReInit, nil, r.position, traceBits); err != nil {
				return err
			}
		default:
			if err = d.codeword(code); err != nil {
				return err
			}
			afterCodeword = true
		}
	}
	if r.err != nil {
		return r.err
	}
	if !endedWithFlush {
		return invalidData("stream must end with FLUSH")
	}
	return d.notify(End, nil, r.position, traceBits)
}
