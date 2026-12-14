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
	"errors"
	"fmt"
)

// ErrInvalidOptions identifies an unsupported codec configuration.
var ErrInvalidOptions = errors.New("compression: invalid options")

// ErrInvalidData identifies a malformed or incomplete V.44 stream.
// Truncation errors also wrap io.ErrUnexpectedEOF.
var ErrInvalidData = errors.New("compression: invalid V.44 data")

// CompressionMode selects the V.44 framing rules.
type CompressionMode int

const (
	// Stream uses bounded history and allows REINIT.
	Stream CompressionMode = iota
	// Packet processes one independent packet per call.
	Packet
)

// Options configures both ends of a V.44 exchange. Peers must agree on all
// numeric settings. Use [DefaultOptions] before changing individual settings;
// constructors require every numeric field to be valid.
type Options struct {
	Mode CompressionMode
	// DefaultCodewordSize is the initial codeword width, from 6 through 16 bits.
	DefaultCodewordSize int
	// DefaultOrdinalSize is the initial literal width, either 7 or 8 bits.
	DefaultOrdinalSize int
	// MaxCodewords bounds the dictionary including the four control codes (256..65535).
	MaxCodewords int
	// MaximumStringLength is 46, 78, 142 or 255 bytes.
	MaximumStringLength int
	// HistoryLimit bounds Stream history (at least 512). Packet ignores it.
	HistoryLimit int
	// Hex formats diagnostic values as hexadecimal even for ASCII input.
	Hex bool
}

// DefaultOptions returns the configuration used by Gurux.Compression.Net.
func DefaultOptions() Options {
	return Options{Mode: Packet, DefaultCodewordSize: 6, DefaultOrdinalSize: 7, MaxCodewords: 1024, MaximumStringLength: 255, HistoryLimit: 3072}
}

// Validate checks all settings and returns an error wrapping [ErrInvalidOptions]
// for an unsupported value. It does not modify the options.
func (o Options) Validate() error {
	switch {
	case o.DefaultCodewordSize < 6 || o.DefaultCodewordSize > 16:
		return fmt.Errorf("%w: DefaultCodewordSize must be 6..16", ErrInvalidOptions)
	case o.DefaultOrdinalSize < 7 || o.DefaultOrdinalSize > 8:
		return fmt.Errorf("%w: DefaultOrdinalSize must be 7..8", ErrInvalidOptions)
	case o.MaxCodewords < 256 || o.MaxCodewords > 65535:
		return fmt.Errorf("%w: MaxCodewords must be 256..65535", ErrInvalidOptions)
	case o.MaximumStringLength != 46 && o.MaximumStringLength != 78 && o.MaximumStringLength != 142 && o.MaximumStringLength != 255:
		return fmt.Errorf("%w: MaximumStringLength must be 46, 78, 142 or 255", ErrInvalidOptions)
	case o.Mode != Packet && o.Mode != Stream:
		return fmt.Errorf("%w: unsupported compression mode", ErrInvalidOptions)
	case o.Mode == Stream && o.HistoryLimit < 512:
		return fmt.Errorf("%w: HistoryLimit must be at least 512", ErrInvalidOptions)
	}
	return nil
}

func invalidData(detail string) error { return fmt.Errorf("%w: %s", ErrInvalidData, detail) }
