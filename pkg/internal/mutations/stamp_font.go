package mutations

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/typography/embed"
)

// ValidateTTFForStamp parses enough of a TrueType font to confirm it has
// the tables required for embedding (head, hhea, maxp, cmap, hmtx). It is
// exported so the public pdf package can surface parse errors at
// pdf.NewTTFFont call time instead of deferring them to write time.
// ctx's error stops it.
func ValidateTTFForStamp(ctx context.Context, data []byte) error {
	_, err := embed.Load(ctx, data)
	return err
}
