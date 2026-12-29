package filter

import (
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// decodeCrypt implements the Crypt filter (ISO 32000-1, 7.4.10). Only the
// /Identity sub-filter, which passes the data through, is supported.
// Any other name is refused as a feature the decoder lacks, which decoding
// skips and the diagnostics report. A document whose security handler already
// decrypted the stream with the named crypt filter hands the filter Identity
// instead, since the decryption is done by the time the chain runs.
func decodeCrypt(data []byte, parms ast.PdfDict) ([]byte, error) {
	name := "Identity"
	if parms != nil {
		if v, ok := parms["Name"]; ok {
			if n, ok := v.(ast.PdfName); ok {
				name = string(n)
			}
		}
	}

	if name == "Identity" {
		return data, nil
	}

	return nil, fmt.Errorf("%w: CryptFilter sub-filter %q", ErrUnsupportedFilter, name)
}
