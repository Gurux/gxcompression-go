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
	"bytes"
	"context"
	"fmt"
	"io"
	"math/bits"
	"reflect"
)

// encoderNode holds one segment after an implicit root byte or a parent segment.
// A newly added segment may reference one input byte not yet consumed; matches
// only become eligible when the complete segment lies in consumed history.
type encoderNode struct {
	Node
	diagnosticStart  int
	diagnosticLength int
}

// Encoder compresses complete V.44 streams. Its zero value uses
// [DefaultOptions]. Each call starts an independent stream. An Encoder must not
// be used concurrently; separate instances are independent.
type Encoder struct {
	options      Options
	initialized  bool
	roots        [256]int
	nodes        []encoderNode
	ordinalSize  int
	codewordSize int
	// diagnosticInput is borrowed only during an operation and copied before return.
	diagnosticInput  []byte
	diagnosticOffset int
	// OnTrace optionally receives synchronous detached snapshots.
	OnTrace TraceFunc
}

// NewEncoder validates and copies options. Invalid settings return an error
// wrapping [ErrInvalidOptions]. Later caller changes cannot affect the encoder.
func NewEncoder(options Options) (*Encoder, error) {
	if err := options.Validate(); err != nil {
		return nil, err
	}
	e := &Encoder{options: options, initialized: true}
	e.Reset()
	return e, nil
}

func (e *Encoder) initialize() {
	if !e.initialized {
		e.options = DefaultOptions()
		e.initialized = true
	}
}

// Reset clears the dictionary and diagnostics and restores configured widths.
// The configured options and callback are preserved.
func (e *Encoder) Reset() {
	e.initialize()
	clear(e.roots[:])
	clear(e.nodes)
	e.nodes = e.nodes[:0]
	e.ordinalSize = e.options.DefaultOrdinalSize
	e.codewordSize = e.options.DefaultCodewordSize
	e.diagnosticInput = nil
	e.diagnosticOffset = 0
}

// OrdinalSize returns the current literal width, or its default before first use.
func (e *Encoder) OrdinalSize() int {
	e.initialize()
	if e.ordinalSize == 0 {
		return e.options.DefaultOrdinalSize
	}
	return e.ordinalSize
}

// CodewordSize returns the current dictionary code width.
func (e *Encoder) CodewordSize() int {
	e.initialize()
	if e.codewordSize == 0 {
		return e.options.DefaultCodewordSize
	}
	return e.codewordSize
}

// Nodes returns a detached segment-tree snapshot in codeword order.
func (e *Encoder) Nodes() []Node {
	result := make([]Node, len(e.nodes))
	for i, n := range e.nodes {
		result[i] = n.Node
		start := n.diagnosticStart - e.diagnosticOffset
		if e.diagnosticInput != nil && start >= 0 && start+n.diagnosticLength <= len(e.diagnosticInput) {
			result[i].Value = diagnosticValue(e.diagnosticInput[start:start+n.diagnosticLength], e.options.Hex)
		}
	}
	return result
}

// Roots returns detached nonempty root links in ascending input-byte order.
func (e *Encoder) Roots() []Root {
	var result []Root
	for b, code := range e.roots {
		if code != 0 {
			result = append(result, Root{Byte: byte(b), Codeword: code})
		}
	}
	return result
}

// ClearDiagnostics releases retained diagnostic bytes without changing links,
// dictionary entries or widths. Future operations collect new diagnostics.
func (e *Encoder) ClearDiagnostics() { e.diagnosticInput = nil }

func (e *Encoder) notify(op Operation, value any, index int, w *bitWriter, compressed *bytes.Buffer, input []byte) error {
	if e.OnTrace == nil {
		return nil
	}
	trace := Trace{Compress: true, Operation: op, Value: value, Index: int64(index), Uncompressed: append([]byte(nil), input...), Nodes: e.Nodes()}
	if compressed != nil {
		data := append([]byte(nil), compressed.Bytes()...)
		if w.available != 0 {
			data = append(data, byte(w.buffer))
		}
		trace.Compressed = bitString(data, w.position)
	}
	return e.OnTrace(trace)
}

func (e *Encoder) writeOrdinal(w *bitWriter, ch byte, previous Operation) {
	if ch > 127 && e.ordinalSize == 7 {
		w.write(1, 1)
		w.write(2, e.codewordSize)
		e.ordinalSize++
	} else if previous == Codeword {
		w.write(0, 1)
	}
	w.write(0, 1)
	w.write(int(ch), e.ordinalSize)
}

func (e *Encoder) writeString(w *bitWriter, code, length int) {
	w.write(1, 1)
	for bits.Len(uint(code)) > e.codewordSize {
		w.write(2, e.codewordSize)
		e.codewordSize++
		w.write(1, 1)
	}
	w.write(code, e.codewordSize)
	if length > 0 {
		w.write(2, 2)
		w.extension(length, e.options.MaximumStringLength)
	}
}

func (e *Encoder) appendNode(position, length, diagnosticStart, diagnosticLength int, op Operation) int {
	index := len(e.nodes)
	e.nodes = append(e.nodes, encoderNode{Node: Node{Codeword: index + 4, Position: position, Length: length, Type: op}, diagnosticStart: diagnosticStart, diagnosticLength: diagnosticLength})
	return index
}

func (e *Encoder) linkSibling(head, code int) {
	index := head - 4
	for e.nodes[index].SideIndex != 0 {
		index = e.nodes[index].SideIndex - 4
	}
	e.nodes[index].SideIndex = code
}

func (e *Encoder) linkChild(parent, code int) {
	if e.nodes[parent].DownIndex == 0 {
		e.nodes[parent].DownIndex = code
		return
	}
	e.linkSibling(e.nodes[parent].DownIndex, code)
}

// longestMatch follows child/sibling links, accepting only complete segments
// within both the negotiated history window and the already consumed prefix.
func (e *Encoder) longestMatch(code int, input []byte, cursor, history, end int) (int, int) {
	best, tail, index := -1, 0, code-4
	for index >= 0 {
		match := -1
		for {
			node := e.nodes[index]
			if 1+tail+node.Length <= e.options.MaximumStringLength && cursor+node.Length <= end && node.Position+node.Length <= history && bytes.Equal(input[cursor:cursor+node.Length], input[node.Position:node.Position+node.Length]) {
				match = index
				break
			}
			if node.SideIndex == 0 {
				break
			}
			index = node.SideIndex - 4
		}
		if match < 0 {
			break
		}
		node := e.nodes[match]
		best = match
		tail += node.Length
		cursor += node.Length
		index = node.DownIndex - 4
	}
	if best < 0 {
		return -1, 0
	}
	return best, tail + 1
}

// Compress encodes a complete byte slice and returns independently owned bytes.
// Empty or nil input produces a FLUSH-only stream. Input is never modified or
// retained. Trace callback errors are returned without a partial result.
func (e *Encoder) Compress(input []byte) ([]byte, error) {
	var output bytes.Buffer
	w := bitWriter{output: &output}
	if err := e.compressBlock(context.Background(), &w, input, true, &output); err != nil {
		return nil, err
	}
	w.align()
	if w.err != nil {
		return nil, w.err
	}
	return output.Bytes(), nil
}

// Compress encodes input using default options.
func Compress(input []byte) ([]byte, error) { var e Encoder; return e.Compress(input) }

// Encode compresses src into dst, leaving both open. Packet mode buffers all
// input. Stream mode uses input blocks of
// min(HistoryLimit, 65536) bytes and REINIT between blocks. Consequently its
// output can differ from Compress when HistoryLimit exceeds 65536; both decode
// identically. It propagates I/O, context and trace errors without wrapping.
// Cancellation is checked between reads and tokens; callers must arrange for
// cancellation of an already-blocked underlying Read or Write themselves.
// src and dst must be distinct; partial output may precede an error.
func (e *Encoder) Encode(ctx context.Context, dst io.Writer, src io.Reader) error {
	if ctx == nil || dst == nil || src == nil {
		return fmt.Errorf("compression: context, source and destination are required")
	}
	if sameStream(dst, src) {
		return fmt.Errorf("compression: source and destination must differ")
	}
	e.initialize()
	if err := ctx.Err(); err != nil {
		return err
	}
	reader := bufio.NewReader(&checkedReader{ctx: ctx, input: src})
	output := bufio.NewWriter(dst)
	w := &bitWriter{output: output}
	if e.options.Mode == Packet {
		input, err := io.ReadAll(reader)
		if err != nil {
			return err
		}
		if err := e.compressBlock(ctx, w, input, true, nil); err != nil {
			return err
		}
	} else if err := e.encodeStream(ctx, w, reader); err != nil {
		return err
	}
	w.align()
	if w.err != nil {
		return w.err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return output.Flush()
}

func (e *Encoder) encodeStream(ctx context.Context, w *bitWriter, reader *bufio.Reader) error {
	block := make([]byte, min(e.options.HistoryLimit, 65536))
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		count, err := io.ReadFull(reader, block)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		_, peekErr := reader.Peek(1)
		if peekErr != nil && peekErr != io.EOF {
			return peekErr
		}
		final := peekErr == io.EOF
		if err := e.compressBlock(ctx, w, block[:count], final, nil); err != nil {
			return err
		}
		if !final {
			w.write(1, 1)
			w.write(3, e.codewordSize)
		}
		if w.err != nil {
			return w.err
		}
		if final {
			return nil
		}
	}
}

func (e *Encoder) compressBlock(ctx context.Context, w *bitWriter, input []byte, flush bool, compressed *bytes.Buffer) (err error) {
	e.Reset()
	e.diagnosticInput = input
	history, historyStart, end := 0, 0, len(input)
	if e.options.Mode == Stream {
		end = min(end, e.options.HistoryLimit)
	}
	// Nodes are added in input order. Once the dictionary freezes, later
	// packet bytes are never needed for lazy diagnostic values.
	defer func() {
		if e.diagnosticInput == nil || len(e.nodes) == 0 {
			e.diagnosticInput = nil
			return
		}
		last := e.nodes[len(e.nodes)-1]
		e.diagnosticInput = bytes.Clone(input[historyStart : last.diagnosticStart+last.diagnosticLength])
		e.diagnosticOffset = historyStart
	}()
	notify := func(op Operation, value any, index int) error {
		return e.notify(op, value, index, w, compressed, input)
	}
	if err = notify(Start, nil, 0); err != nil {
		return err
	}
	previous := Ordinal
	for i := 0; i < len(input); {
		if err = ctx.Err(); err != nil {
			return err
		}
		if w.err != nil {
			return w.err
		}
		if e.options.Mode == Stream && (i == end || 4+len(e.nodes) >= e.options.MaxCodewords) {
			w.write(1, 1)
			w.write(3, e.codewordSize)
			e.Reset()
			e.diagnosticInput = input
			history = i
			historyStart = i
			end = i + min(e.options.HistoryLimit, len(input)-i)
			previous = None
			if err = notify(ReInit, nil, i); err != nil {
				return err
			}
		}
		canAdd := 4+len(e.nodes) < e.options.MaxCodewords
		ch := input[i]
		history++
		head := e.roots[ch]
		match, consumed := -1, 0
		if head != 0 {
			match, consumed = e.longestMatch(head, input, i+1, history, end)
		}
		if match < 0 {
			e.writeOrdinal(w, ch, previous)
			previous = Ordinal
			if canAdd {
				nodeIndex := e.appendNode(i+1, 1, i, 1, Ordinal)
				if i+1 < len(input) {
					if head == 0 {
						e.roots[ch] = nodeIndex + 4
					} else {
						e.linkSibling(head, nodeIndex+4)
					}
				}
			}
			i++
			if err = notify(Ordinal, int(ch), i); err != nil {
				return err
			}
			continue
		}
		node := e.nodes[match]
		history += consumed - 1
		extension := 0
		source := node.Position + node.Length
		for extension < e.options.MaximumStringLength-consumed && i+consumed+extension < end && source+extension < history {
			if input[i+consumed+extension] != input[source+extension] {
				break
			}
			history++
			extension++
		}
		if extension > 0 {
			if canAdd {
				index := e.appendNode(i+consumed, extension, i, consumed+extension, StringExtension)
				e.linkChild(match, index+4)
			}
			e.writeString(w, node.Codeword, extension)
			previous = StringExtension
			consumed += extension
		} else {
			e.writeString(w, node.Codeword, 0)
			if canAdd && consumed < e.options.MaximumStringLength {
				index := e.appendNode(i+consumed, 1, i, consumed, Codeword)
				e.linkChild(match, index+4)
			}
			previous = Codeword
		}
		if err = notify(previous, node.Codeword, i); err != nil {
			return err
		}
		if err = notify(Processing, node.Codeword, i); err != nil {
			return err
		}
		i += consumed
	}
	if flush {
		w.write(1, 1)
		w.write(1, e.codewordSize)
	}
	if w.err != nil {
		return w.err
	}
	return notify(End, nil, len(input))
}

// sameStream compares only comparable dynamic types, avoiding panics for custom
// Reader/Writer values containing slices or other uncomparable fields.
func sameStream(dst io.Writer, src io.Reader) bool {
	t := reflect.TypeOf(dst)
	return t == reflect.TypeOf(src) && t.Comparable() && any(dst) == any(src)
}
