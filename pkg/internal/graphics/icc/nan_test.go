package icc

import (
	"math"
	"testing"
)

// TestLinkReadsNaNAsZero checks that a component that is not a number converts
// as 0 does, through sampled curves, tables and matrices alike: as an index of
// a curve or a grid it would lie outside them on some platforms.
func TestLinkReadsNaNAsZero(t *testing.T) {
	profiles := map[string][]byte{"rgb": SRGBProfile(), "grey": SGrayProfile(), "cmyk": CMYKPrinterProfile()}
	for from, src := range profiles {
		for to, dst := range profiles {
			t.Run(from+" to "+to, func(t *testing.T) {
				l := mustLink(t, mustParse(t, src), mustParse(t, dst), TransformOptions{Intent: Perceptual})
				in := make([]float64, l.InputChannels())
				want, got := make([]float64, l.OutputChannels()), make([]float64, l.OutputChannels())
				l.Convert(in, want)
				for i := range in {
					in[i] = math.NaN()
				}
				l.Convert(in, got)
				for k := range want {
					if got[k] != want[k] {
						t.Fatalf("NaN converts to %v, 0 to %v", got, want)
					}
				}
			})
		}
	}
}

// TestPCSLinkTakesAnyNumber checks that XYZ values no colour has, which
// [Link.Convert] takes unclipped, still give components from 0 to 1.
func TestPCSLinkTakesAnyNumber(t *testing.T) {
	for name, dst := range map[string][]byte{"rgb": SRGBProfile(), "grey": SGrayProfile(), "cmyk": CMYKPrinterProfile()} {
		t.Run(name, func(t *testing.T) {
			l, err := NewPCSLink(mustParse(t, dst), TransformOptions{Intent: Perceptual})
			if err != nil {
				t.Fatal(err)
			}
			out := make([]float64, l.OutputChannels())
			for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat64, -math.MaxFloat64} {
				l.Convert([]float64{v, 1, v}, out)
				for _, c := range out {
					if !(c >= 0 && c <= 1) {
						t.Errorf("XYZ of %v converts to %v", v, out)
					}
				}
			}
		})
	}
}
