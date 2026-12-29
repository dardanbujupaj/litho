package filter

import (
	"bytes"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestNegativePredictorLayoutIsRefused locks that a negative /Columns or
// /Colors under the TIFF predictor fails rather than index outside a row.
func TestNegativePredictorLayoutIsRefused(t *testing.T) {
	encoded, err := ApplyEncodeFilter(make([]byte, 100), "FlateDecode")
	if err != nil {
		t.Fatal(err)
	}
	for _, layout := range []struct{ columns, colors, bpc ast.PdfInt }{
		{-2, 3, 8},
		{2, -3, 8},
		{-2, -3, 8},
		{-2, 3, 16},
		{2, -3, 16},
		{-2, -3, 16},
		{-2, -3, 1},
		{-9, 3, 4},
	} {
		_, err := DecodeStream(t.Context(), ast.NewStream(ast.PdfDict{
			"Filter": ast.PdfName("FlateDecode"),
			"DecodeParms": ast.PdfDict{
				"Predictor": ast.PdfInt(2), "Columns": layout.columns, "Colors": layout.colors, "BitsPerComponent": layout.bpc,
			},
		}, encoded))
		if !errors.Is(err, ErrUnsupportedPredictor) {
			t.Errorf("%+v: got error %v, want ErrUnsupportedPredictor", layout, err)
		}
	}
}

// TestNegativePredictorLayoutOfNoBytesKeepsTheData locks that a negative
// layout whose row holds no byte hands the data on as it is.
func TestNegativePredictorLayoutOfNoBytesKeepsTheData(t *testing.T) {
	data := []byte{1, 2, 3}
	got, err := applyPredictor(data, &predictorParams{Predictor: 2, Columns: -2, Colors: 3, BitsPerComponent: 1})
	if err != nil || !bytes.Equal(got, data) {
		t.Errorf("got %v, %v, want the data unchanged", got, err)
	}
}
