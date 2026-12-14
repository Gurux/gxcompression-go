# gxcompression-go

V.44 compression and decompression compatible with Gurux.Compression.Net,
implemented in Go without external dependencies. Requires Go 1.25 or later.

```go
import "github.com/Gurux/gxcompression-go"

wire, err := compression.Compress([]byte("Hello, hello, hello!"))
if err != nil {
    return err
}
restored, err := compression.Decompress(wire)
if err != nil {
    return err
}
```

For custom limits, start with `compression.DefaultOptions()` and pass the same
options to `NewEncoder` and `NewDecoder`. Constructors validate and copy options.
The zero values of `Encoder` and `Decoder` use the defaults. Each call resets
the codec; a single instance handles one operation at a time.

| Option | Default | Accepted values |
| --- | --- | --- |
| Mode | Packet | Packet or Stream |
| DefaultCodewordSize | 6 | 6–16 bits |
| DefaultOrdinalSize | 7 | 7–8 bits |
| MaxCodewords | 1024 | 256–65535, including control codes |
| MaximumStringLength | 255 | 46, 78, 142, 255 bytes |
| HistoryLimit | 3072 | At least 512 bytes in Stream mode, ignored in Packet mode |
| Hex | false | Force hexadecimal diagnostic values |

**The default has changed to Packet**, matching Gurux.Compression.Net.
Each call processes one independent packet, such as a complete DLMS/COSEM PDU.
Packet mode keeps the entire packet as history and continues using existing
entries when the dictionary fills. It rejects REINIT, missing FLUSH, nonzero
padding and trailing bytes. Limit reader input to one packet, since Encode
buffers it through EOF and Decode checks EOF after FLUSH.

For previous Go behavior, including reading older data with REINIT, use
Stream mode on both sides.

```go
opts := compression.DefaultOptions()
opts.Mode = compression.Stream
encoder, err := compression.NewEncoder(opts)
if err != nil {
    return err
}
return encoder.Encode(ctx, dst, src)
```

Use `Encoder.Encode(ctx, dst, src)` and `Decoder.Decode(ctx, dst, src)` for
streams. They leave both streams open and propagate I/O errors. Input and
output must be distinct; aliases hidden behind different wrappers cannot be
detected. Input may be buffered ahead. In Stream mode, encoding buffers at most
`min(HistoryLimit, 65536)` input bytes, plus dictionary and I/O buffers; decoding
keeps the current history window and dictionary. Stream output matches the
.NET stream overload, including REINIT at input block boundaries. When history
exceeds 65536, it may differ from byte-slice output while decoding identically.

Cancellation is checked between tokens and underlying reads and before output
writes. To interrupt an already-blocked reader or writer, the caller must also
use a deadline or close the underlying resource. A stream error may leave
partial output. Byte-slice helpers discard partial output on error. Decoded
output size is unbounded; applications needing a total limit can supply a
writer that rejects writes past that limit.

`errors.Is(err, compression.ErrInvalidData)` identifies malformed data.
Truncated tokens also match `io.ErrUnexpectedEOF`. Invalid options wrap
`compression.ErrInvalidOptions`; context, I/O and callback errors propagate
unchanged. Error details are English developer diagnostics; this library has
no UI or localization catalog.

`Decoder.DecodeBits` accepts transmission-order binary digits, ignoring spaces,
CR/LF, dashes and braces. A final partial byte is zero padded.

Assign `OnTrace` to receive synchronous `Trace` snapshots. Return an error to
stop processing. Callbacks may retain or modify snapshots; they must not call
methods on the active instance. Compressed bit strings are created only when a
callback is present and may be omitted for streams. Trace snapshots can be
expensive for large inputs. `Nodes`, `Roots` and `Strings` provide detached
dictionary snapshots; `ClearDiagnostics` releases or suppresses diagnostic
values. `Reset` clears dictionaries and restores initial widths.

Go names corresponding to the .NET API:

| .NET | Go |
| --- | --- |
| GXV44Encoder / GXV44Decoder | Encoder / Decoder |
| GXv44Options | Options, DefaultOptions, Validate |
| Compress / Decompress byte arrays | Compress / Decompress functions and methods |
| Compress / Decompress streams | Encode / Decode with context.Context |
| Decompress bit string | DecodeBits |
| NodeTree / GetRootArray / StringCollection | Nodes / Roots / Strings |
| GXv44Node / GXv44DecoderEntry / GXV44TraceArgs | Node / Entry / Trace |
| OnTrace and Stop flag | OnTrace callback returning an error |

Text callers explicitly choose their byte encoding (Go string-to-byte
conversion preserves UTF-8). The unused .NET `MaxDictionarySize` and
`EmitReinitControl` settings are omitted. The internal .NET GXBitArray class
is implemented by private Go bit readers and writers. No prior Go API existed
to migrate or preserve.

This software is available under GPL-2.0-only (see [LICENSE](LICENSE)) or a
separate commercial license from Gurux Ltd. The
[commercial notice](LICENSES/LicenseRef-Gurux-Commercial) grants no license;
contact https://www.gurux.fi/ for authoritative commercial terms.
