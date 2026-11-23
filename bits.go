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
	"bufio"
	"context"
	"fmt"
	"io"
)

// bitReader keeps the next transmitted bit in the least significant position.
// The first error is sticky; callers inspect it before using decoded values.
type bitReader struct {
	input     *bufio.Reader
	ctx       context.Context
	buffer    uint32
	available int
	position  int64
	err       error
}

func newBitReader(input io.Reader) *bitReader {
	return &bitReader{input: bufio.NewReader(input), ctx: context.Background()}
}

func (r *bitReader) peek() (int, bool) {
	if r.err != nil {
		return 0, false
	}
	if err := r.ctx.Err(); err != nil {
		r.err = err
		return 0, false
	}
	if r.available == 0 {
		b, err := r.input.ReadByte()
		if err == io.EOF {
			return 0, false
		}
		if err != nil {
			r.err = err
			return 0, false
		}
		r.buffer = uint32(b)
		r.available = 8
	}
	return int(r.buffer & 1), true
}

func (r *bitReader) read(count int) int {
	if r.err != nil {
		return 0
	}
	if err := r.ctx.Err(); err != nil {
		r.err = err
		return 0
	}
	for r.available < count {
		b, err := r.input.ReadByte()
		if err != nil {
			if err == io.EOF {
				err = fmt.Errorf("%w at bit %d: %w", ErrInvalidData, r.position+int64(r.available), io.ErrUnexpectedEOF)
			}
			r.err = err
			return 0
		}
		r.buffer |= uint32(b) << r.available
		r.available += 8
	}
	result := int(r.buffer & ((1 << count) - 1))
	r.buffer >>= count
	r.available -= count
	r.position += int64(count)
	return result
}

func (r *bitReader) align() {
	n := int((8 - r.position%8) % 8)
	if n != 0 && r.read(n) != 0 && r.err == nil {
		r.err = invalidData("nonzero FLUSH padding")
	}
}

func extensionWidth(maximum int) int {
	switch maximum {
	case 46:
		return 5
	case 78:
		return 6
	case 142:
		return 7
	default:
		return 8
	}
}

func (r *bitReader) extension(maximum int) int {
	if r.read(1) == 1 {
		return 1
	}
	if n := r.read(2); n != 0 {
		return n + 1
	}
	if r.read(1) == 0 {
		return r.read(3) + 5
	}
	n := r.read(extensionWidth(maximum)) + 13
	if n > maximum-2 && r.err == nil {
		r.err = invalidData("extension length exceeds negotiated maximum")
	}
	return n
}

// bitWriter emits LSB-first tokens and preserves the first output error.
type bitWriter struct {
	output    io.Writer
	buffer    uint32
	available int
	position  int64
	err       error
}

func (w *bitWriter) write(value, count int) {
	if w.err != nil {
		return
	}
	w.buffer |= uint32(value) << w.available
	w.available += count
	w.position += int64(count)
	for w.available >= 8 {
		var b = [1]byte{byte(w.buffer)}
		n, err := w.output.Write(b[:])
		if err != nil {
			w.err = err
			return
		}
		if n != 1 {
			w.err = io.ErrShortWrite
			return
		}
		w.buffer >>= 8
		w.available -= 8
	}
}

func (w *bitWriter) align() {
	if w.available != 0 {
		w.write(0, 8-w.available)
	}
}

func (w *bitWriter) extension(length, maximum int) {
	switch {
	case length == 1:
		w.write(1, 1)
	case length <= 4:
		w.write(0, 1)
		w.write(length-1, 2)
	case length <= 12:
		w.write(0, 4)
		w.write(length-5, 3)
	default:
		w.write(8, 4)
		w.write(length-13, extensionWidth(maximum))
	}
}

// writeAll rejects a short successful write rather than silently losing bytes.
func writeAll(dst io.Writer, data []byte) error {
	n, err := dst.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

// checkedReader checks cancellation between underlying reads and bounds retrying
// a Reader that repeatedly violates the usual nonempty-read progress contract.
type checkedReader struct {
	ctx        context.Context
	input      io.Reader
	emptyReads int
}

func (r *checkedReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.input.Read(p)
	if n == 0 && err == nil && len(p) != 0 {
		r.emptyReads++
		if r.emptyReads >= 100 {
			return 0, io.ErrNoProgress
		}
	} else {
		r.emptyReads = 0
	}
	return n, err
}
