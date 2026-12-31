package typeset

import (
	"context"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// lateForm is the form XObject of a [Late] that is not known as the page
// showing it is written: its object, reserved, and where the page paints it.
type lateForm struct {
	late *Late
	ref  ast.PdfIndirectRef
	// index, width, height, off and ctm are those of the page's writer as it
	// paints the form.
	index         int
	width, height float64
	off           Point
	ctm           Matrix
}

// late paints l: its content when it is known, else the form that
// [docWriter.writeLate] fills. A page a selection writes twice paints one form
// twice.
func (p *pageWriter) late(ctx context.Context, l *Late, opacity float64) error {
	if l.Draw != nil {
		content, err := p.w.drawLate(ctx, l, p.index)
		if err != nil {
			return err
		}
		return p.fragments(ctx, content, opacity)
	}
	w := p.w
	form := w.lateForms[l]
	if form == nil {
		if err := w.mem.ChargeUnits(1, groupFormCost, "the page numbers to come"); err != nil {
			return fmt.Errorf("writing page %d: %w", p.index+1, err)
		}
		w.charged += groupFormCost
		form = &lateForm{late: l, ref: w.alloc.Alloc(ast.PdfNull{}), index: p.index, width: p.width, height: p.height, off: p.off, ctm: p.ctm}
		if w.lateForms == nil {
			w.lateForms = make(map[*Late]*lateForm)
		}
		w.lateForms[l] = form
		w.lateOrder = append(w.lateOrder, form)
	}
	p.mark(nil, 0)
	// The form starts with the state in force where it is painted (ISO
	// 32000-1, 8.10.1), and its content is written for the initial one.
	p.setState(alphaState{fill: 1, stroke: 1}, BlendNormal)
	p.forms++
	name := fmt.Sprintf("Fm%d", p.forms)
	p.xobjs = append(p.xobjs, xobjUse{name: name, ref: form.ref})
	p.named(name, "Do")
	return nil
}

// drawLate returns the content of l on the page of index, checked: the page
// was, before it was drawn.
func (w *docWriter) drawLate(ctx context.Context, l *Late, index int) ([]Fragment, error) {
	if l.Draw == nil {
		return nil, fmt.Errorf("page %d: %w: content that is not known at the end of the document", index+1, ErrInvalidGroup)
	}
	content, err := l.Draw(ctx)
	if err != nil {
		return nil, fmt.Errorf("drawing page %d: %w", index+1, err)
	}
	check := validator{version: w.version, untagged: true, images: map[*ImageSource]bool{}}
	if err := check.fragments(ctx, content, 1); err != nil {
		return nil, fmt.Errorf("page %d: %w", index+1, err)
	}
	return content, nil
}

// writeLate writes the forms of the late content, in the order of the pages
// that paint them. It is called once every page is written, before the fonts,
// whose glyphs it draws.
func (w *docWriter) writeLate(ctx context.Context) error {
	w.lateForms = nil
	for i, form := range w.lateOrder {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("writing page %d: %w", form.index+1, err)
		}
		// What draws it goes with the last page that needs it.
		w.lateOrder[i] = nil
		content, err := w.drawLate(ctx, form.late, form.index)
		if err != nil {
			return err
		}
		pw := newPageWriter(w, form.index, &Page{Width: form.width, Height: form.height})
		pw.off, pw.ctm = form.off, form.ctm
		// The page marks the form as an artifact.
		pw.bare = true
		if err := pw.fragments(ctx, content, 1); err != nil {
			return err
		}
		box, shows, err := pw.groupBox(ctx, content, nil)
		if err != nil {
			return err
		}
		if !shows {
			// Nothing to show has no finite box.
			box = [4]float64{}
			pw.buf.Reset()
		}
		w.hashBytes(pw.buf.Bytes())
		stream, err := w.flateStream(ast.PdfDict{
			"Type":      ast.PdfName("XObject"),
			"Subtype":   ast.PdfName("Form"),
			"BBox":      ast.PdfArray{fine(box[0]), fine(box[1]), fine(box[2]), fine(box[3])},
			"Resources": pw.resources(),
		}, pw.buf.Bytes())
		if err != nil {
			return fmt.Errorf("writing page %d: %w", form.index+1, err)
		}
		w.alloc.AllocAt(form.ref.ObjectNum, stream)
		made, err := w.settle(ctx, form.ref.ObjectNum, stream)
		if err != nil {
			return err
		}
		if err := w.mem.ChargeOutput(made, "the output streams"); err != nil {
			return err
		}
		if err := w.spill(ctx); err != nil {
			return err
		}
	}
	w.lateOrder = nil
	return nil
}
