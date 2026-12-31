package embed

import (
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// writeIdentity is [Subset.Write] for a subset whose codes are glyph IDs (see
// [Font.NewIdentitySubset]), gids the glyphs recorded and .notdef. The program
// is written as FontFile2, under the font's own name. One that fails to
// subset is embedded whole, which logger reports at Debug.
func (s *Subset) writeIdentity(out *fontObjects, d *writer.Deflater, logger *slog.Logger, gids []uint16, ref, vertical ast.PdfIndirectRef) {
	f := s.font
	// On any subsetting failure the font is embedded whole so it still
	// renders. Correctness over size.
	program := f.raw
	if subset, err := subsetTTF(f.raw, s.keep); err == nil {
		program = subset
	} else {
		logger.Debug("TTF subsetting failed, falling back to full embedding", "err", err)
	}
	widths := make(map[uint16]uint16, len(gids))
	toUnicode := make(map[uint16]string, len(gids))
	for _, gid := range gids {
		if w, ok := f.widths[gid]; ok {
			widths[gid] = w
		}
		if r := f.gidToUnicode[gid]; r != 0 {
			toUnicode[gid] = string(r)
		}
	}

	f.writeTrueType(out, d, f.postScriptName, program, nil, widths, toUnicode, s.vertical, ref, vertical)
}
