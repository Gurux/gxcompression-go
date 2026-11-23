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

// Package compression encodes and decodes the V.44 format implemented by
// Gurux.Compression.Net. It supports dictionary strings, string extensions,
// adaptive code widths, history reinitialization and strict FLUSH termination.
//
// Use [Compress] and [Decompress] for byte slices, or configure [Encoder] and
// [Decoder] with matching [Options]. The zero value of either codec is ready
// to use. Streaming methods operate on caller-owned io.Reader and io.Writer
// values without closing them. Each operation starts a fresh stream.
//
// Instances are not safe for concurrent use. Independent instances share no
// mutable state. Optional [TraceFunc] callbacks expose detached snapshots and
// can stop an operation by returning an error.
package compression
