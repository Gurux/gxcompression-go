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
	"encoding/hex"
	"strings"
)

// Operation identifies a codec token or lifecycle event.
type Operation int

const (
	// None indicates that no data token precedes the current token.
	None Operation = iota - 3
	// Start marks the beginning of an operation.
	Start
	// End marks successful completion.
	End
	// Ordinal represents a literal byte.
	Ordinal
	// Codeword represents a dictionary string.
	Codeword
	// StringExtension extends the preceding dictionary string from history.
	StringExtension
	// StepUpOrdinal increases the literal width.
	StepUpOrdinal
	// StepUpCodeword increases the dictionary code width.
	StepUpCodeword
	// Flush terminates a byte-aligned compressed segment.
	Flush
	// ReInit resets history, dictionary and widths.
	ReInit
	// Error reports a decoding or encoding failure.
	Error
	// Processing identifies a dictionary codeword being processed.
	Processing
)

// Node is a detached encoder dictionary segment. Positions are input byte
// offsets within the current block; zero child and sibling codes mean absent.
type Node struct {
	// Codeword identifies this dictionary segment; data codes start at four.
	Codeword int
	// Position is the segment's first byte offset within the current input block.
	Position int
	// Length is the number of bytes in this segment, excluding parent segments.
	Length int
	// DownIndex is the first child codeword, or zero when there is no child.
	DownIndex int
	// SideIndex is the next sibling codeword, or zero when there is no sibling.
	SideIndex int
	// Type identifies the token that created this segment.
	Type Operation
	// Value is the token's diagnostic ASCII or hexadecimal representation.
	Value string
}

// Entry is a detached decoder dictionary string in the current history window.
type Entry struct {
	// Codeword identifies this dictionary string; data codes start at four.
	Codeword int
	// Position is the inclusive last history offset of the string.
	Position int
	// Length is the number of history bytes represented by the string.
	Length int
	// Value is the diagnostic ASCII or hexadecimal representation.
	Value string
}

// StartPos returns the first history offset represented by the entry.
func (e Entry) StartPos() int { return e.Position - e.Length + 1 }

// Root associates an input byte with the first encoder segment under that byte.
type Root struct {
	// Byte is the implicit first byte shared by the linked segments.
	Byte byte
	// Codeword identifies the first segment after Byte.
	Codeword int
}

// Trace contains detached diagnostic data. Index is an input byte position for
// encoder events and a compressed bit position for decoder events. Compressed
// contains transmitted bits when available; streams need not provide it.
type Trace struct {
	// Compress is true for encoder events and false for decoder events.
	Compress bool
	// Operation identifies the token or lifecycle event being reported.
	Operation Operation
	// Value contains event-specific diagnostic data, or nil when not applicable.
	Value any
	// Uncompressed is a detached input block or current decoded history window.
	Uncompressed []byte
	// Compressed contains bits in transmission order, or is empty when unavailable.
	Compressed string
	// Index is an encoder input byte offset or a decoder compressed bit offset.
	Index int64
	// Nodes contains the encoder dictionary snapshot; decoder events leave it nil.
	Nodes []Node
	// Strings contains the decoder dictionary snapshot; encoder events leave it nil.
	Strings []Entry
}

// TraceFunc receives synchronous snapshots. Returning an error stops the
// operation and propagates that error. A callback may retain or modify its
// snapshot but must not call methods on the active codec instance.
type TraceFunc func(Trace) error

func diagnosticValue(data []byte, forceHex bool) string {
	ascii := !forceHex
	for _, b := range data {
		if b > 127 || b == 0 || b == 10 || b == 13 {
			ascii = false
			break
		}
	}
	if ascii {
		return string(data)
	}
	return "0x" + strings.ToUpper(hex.EncodeToString(data))
}

// bitString formats bytes in transmission order, optionally omitting padding.
func bitString(data []byte, count int64) string {
	var b strings.Builder
	b.Grow(int(count))
	for i := int64(0); i < count; i++ {
		b.WriteByte('0' + (data[i/8]>>uint(i%8))&1)
	}
	return b.String()
}
