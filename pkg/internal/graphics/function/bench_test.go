package function

import (
	"fmt"
	"testing"
)

// BenchmarkEvalSampled evaluates grids of two points a side, between their
// points, over one, four, eight and fourteen inputs.
func BenchmarkEvalSampled(b *testing.B) {
	for _, inputs := range []int{1, 4, 8, 14} {
		b.Run(fmt.Sprint(inputs), func(b *testing.B) {
			f := &Function{outputs: 4}
			for range inputs {
				f.domain = append(f.domain, 0, 1)
				f.size = append(f.size, 2)
				f.encode = append(f.encode, 0, 1)
			}
			f.rng = []float64{0, 1, 0, 1, 0, 1, 0, 1}
			f.decode = f.rng
			f.samples = make([]float64, 4<<inputs)
			in := make([]float64, inputs)
			for i := range in {
				in[i] = 0.3 + float64(i)/50
			}
			for b.Loop() {
				if _, err := f.Eval(in); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
