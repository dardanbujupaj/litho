package document

import (
	"context"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// OCConfig holds the state of Optional Content Groups (Layers). It is
// read-only once the document opens, so it is safe for concurrent reads, and
// a [Document.Fork] shares it.
type OCConfig struct {
	On  map[int]bool // object numbers of the groups /ON names
	Off map[int]bool // object numbers of the groups /OFF names
	// BaseState is the name the default configuration's /BaseState states,
	// such as "ON", "OFF" or "Unchanged". It defaults to "ON" per PDF spec,
	// and is empty when the document has no default configuration to read.
	BaseState string
}

// initOCConfig extracts the Optional Content Properties to determine which layers are ON/OFF.
func (d *Document) initOCConfig(ctx context.Context) {
	d.OCConfig = &OCConfig{
		On:  make(map[int]bool),
		Off: make(map[int]bool),
	}

	// [ResolveCatalog] honours the trailer /Root when it resolves to a catalog
	// and recovers by scanning when it does not. ISO 32000-1 §7.5.5 Table 15
	// requires /Root to be the catalog, and on a file pointing it elsewhere the
	// raw /Root would leave every optional content group visible, showing
	// hidden layers in extraction.
	resolved, err := ResolveCatalog(ctx, d)
	if err != nil {
		d.Logger.Debug("resolving catalog for OC config", slog.Any("err", err))
		return
	}
	if resolved == nil || resolved.Dict == nil {
		return
	}
	catalog := resolved.Dict

	ocpObj, ok := catalog["OCProperties"]
	if !ok {
		return
	}
	ocp, err := ResolveDict(ctx, d, ocpObj)
	if err != nil {
		d.Logger.Debug("resolving OCProperties dict", slog.Any("err", err))
	}
	if ocp == nil {
		return
	}

	dObj, ok := ocp["D"]
	if !ok {
		return
	}
	dDict, err := ResolveDict(ctx, d, dObj)
	if err != nil {
		d.Logger.Debug("resolving OC default config dict", slog.Any("err", err))
	}
	if dDict == nil {
		return
	}

	// BaseState determines the default state before applying ON/OFF arrays
	baseState := "ON"
	name, err := ResolveName(ctx, d, dDict["BaseState"])
	if err != nil {
		d.Logger.Debug("resolving the BaseState of the OC default config", slog.Any("err", err))
	}
	if name != "" {
		baseState = string(name)
	}

	if onObj, ok := dDict["ON"]; ok {
		onArr, err := ResolveArray(ctx, d, onObj)
		if err != nil {
			d.Logger.Debug("resolving OC ON array", slog.Any("err", err))
		}
		for _, item := range onArr {
			if ref, ok := item.(ast.PdfIndirectRef); ok {
				d.OCConfig.On[ref.ObjectNum] = true
			}
		}
	}

	if offObj, ok := dDict["OFF"]; ok {
		offArr, err := ResolveArray(ctx, d, offObj)
		if err != nil {
			d.Logger.Debug("resolving OC OFF array", slog.Any("err", err))
		}
		for _, item := range offArr {
			if ref, ok := item.(ast.PdfIndirectRef); ok {
				d.OCConfig.Off[ref.ObjectNum] = true
			}
		}
	}

	d.OCConfig.BaseState = baseState
}
