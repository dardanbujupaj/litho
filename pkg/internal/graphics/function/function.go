package function

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/graphics/postscript"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// Bounds on the untrusted sizes a function object declares.
//
// # Corpus evidence
//
//   - All corpora: the largest tint transform sample table is 255 entries,
//     far below maxDecodedSamples.
//   - All corpora: 336 files hold 10,516 function objects. The widest /Range
//     declares 4 outputs, and the widest /C0 holds 5 values (govdocs
//     thread_400_400932.pdf).
//   - pdfjs issue21089.pdf: the widest /Domain outside test fixtures, 8
//     inputs, the tint transform of an 8-colorant DeviceN space.
//   - verapdf PDF_A-1b__veraPDF_test_suite_6-1-12-t09-fail-a.pdf, litho/pdf
//     limits_2b.pdf: tint transforms of 12 and 33 inputs, built to break the
//     PDF/A DeviceN limits. The 33-input one is the only function past
//     maxInputs.
const (
	// maxDecodedSamples bounds the samples one [New] call decodes to float64,
	// 32 MiB of them, which take up to 64 times the bytes the file packs them
	// in. An evaluation reads a table past what is left of it from the packed
	// bytes, at about twice the cost and to the same values. Anti-DoS, not
	// spec-mandated.
	maxDecodedSamples = 1 << 22

	// maxCorners bounds the grid points one evaluation of a type 0 function
	// reads, two to the power of the inputs it holds more than one point for.
	// Anti-DoS, not spec-mandated: ISO 32000-1, 7.10.2 puts no bound on the
	// inputs, and a grid of two points each doubles the work with every one. A
	// function past it is refused with [ErrTooLarge], and a raised stream budget
	// raises it in proportion.
	maxCorners = 1 << 20

	// maxOutputs bounds /Range, and /C0 and /C1 of a type 2 function.
	// Anti-DoS, not spec-mandated: ISO 32000-1, 7.10 puts no bound on a
	// function's outputs. The widest colour space a function feeds is DeviceN:
	// a shading's function returns one value per component of the shading's
	// colour space (ISO 32000-1, 8.7.4.5), and ISO 19005-2, 6.1.13 caps a
	// DeviceN space at 32 colorants, mirroring the architectural limit of ISO
	// 32000-1, Annex C, Table C.1. A tint transform returns only the
	// components of its alternate space, four at most.
	maxOutputs = 32

	// maxInputs bounds /Domain for the same reason. A Separation tint takes
	// one input and a DeviceN tint one per colorant (ISO 32000-1, 8.6.6.5),
	// so the 32-colorant limit is also the widest input a function takes.
	maxInputs = 32

	// maxStitchDepth bounds how deep type 3 functions nest inside one
	// another. A stitching function names its subfunctions by reference, so
	// a file can chain them without end, and each level is a Go call frame.
	// Anti-DoS, not spec-mandated: ISO 32000-1, 7.10.4 puts no bound on
	// nesting. A gradient stitches plain type 2 or type 0 segments, one level
	// deep; 8 leaves room for a producer that stitches stitched ramps.
	maxStitchDepth = 8
)

// stackInputs is how many inputs [Function.Eval] copies on the stack, the
// widest /Domain in the corpora outside test fixtures. Every call zeroes that
// room, so sizing it for [maxInputs] would slow the common one.
const stackInputs = 8

// maxGridPoints bounds the points of a type 0 function's grid: those of one
// output of one bit a sample stream of [limits.MaxStreamBytesCeiling] holds, so a
// grid past it names samples its stream lacks.
const maxGridPoints = 8 * limits.MaxStreamBytesCeiling

// samplesPerContextCheck is how many samples of a type 0 table are decoded
// between two checks of the context.
const samplesPerContextCheck = 1 << 16

// Function is a compiled PDF function, ready for repeated evaluation.
//
// Values are safe for concurrent reads after [New] returns: evaluation writes
// nothing back.
type Function struct {
	kind    int
	domain  []float64 // 2 per input
	rng     []float64 // 2 per output, may be nil for type 2
	outputs int

	// Type 0.
	size    []int
	encode  []float64
	decode  []float64
	samples []float64 // normalised to [0,1], outputs vary fastest
	// packed holds the samples as the stream packs them, bps bits each, when
	// samples is nil ([maxDecodedSamples]).
	packed []byte
	bps    int

	// Type 2.
	c0, c1 []float64
	expN   float64

	// Type 4.
	program *postscript.Program

	// Type 3. encode is shared with type 0: here it holds one pair per part.
	bounds []float64
	parts  []*Function
	// nested is how many levels of type 3 functions f nests, itself included.
	nested int
}

// compileState tracks one [New] call across the subfunctions a type 3
// function nests: the objects on the current descent, which detect a function
// that names itself, and the functions compiled, by object number. /Functions
// can name the same object in every slot at every level, so the tree a file
// describes grows as the fan-out raised to the depth while its bytes stay
// small: each object is compiled once, whatever the slots that name it.
type compileState struct {
	onPath   map[int]bool
	compiled map[int]*Function
	// decoded counts the samples decoded to float64, against
	// [maxDecodedSamples], and read the bytes of the sample streams, against
	// the stream budget.
	decoded int
	read    int64
}

// New compiles the PDF function object obj.
//
// Per ISO 32000-1, 7.10 a function is a dictionary or, for types 0 and 4, a
// stream. Types 0, 2, 3 and 4 are evaluated; any other /FunctionType returns
// [ErrUnsupportedType], and a malformed function object [ErrMalformed]. A type
// 3 function compiles its subfunctions too, at most [maxStitchDepth] levels
// deep: past them it returns [ErrStitchTooLarge], and one that names itself
// returns [ErrStitchCycle].
//
// A function whose samples pass the stream budget together, or that reads more
// than [maxCorners] of them at a time, returns [ErrTooLarge] and ends a reading
// that must lose nothing ([limits.Refused]).
func New(ctx context.Context, doc *document.Document, obj ast.PdfObject) (*Function, error) {
	f, err := newAt(ctx, doc, obj, &compileState{}, 0)
	if errors.Is(err, ErrTooLarge) {
		limits.Refused(ctx, err)
	}
	return f, err
}

// newAt compiles obj at nesting level depth of the [New] call st tracks.
func newAt(ctx context.Context, doc *document.Document, obj ast.PdfObject, st *compileState, depth int) (*Function, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("compiling function: %w", err)
	}
	ref, isRef := obj.(ast.PdfIndirectRef)
	if !isRef {
		return compile(ctx, doc, obj, st, depth)
	}
	if f, ok := st.compiled[ref.ObjectNum]; ok {
		if depth+f.nested > maxStitchDepth {
			return nil, fmt.Errorf("%w: nested deeper than %d", ErrStitchTooLarge, maxStitchDepth)
		}
		return f, nil
	}
	if st.onPath[ref.ObjectNum] {
		return nil, fmt.Errorf("%w: object %d", ErrStitchCycle, ref.ObjectNum)
	}
	if st.onPath == nil {
		st.onPath, st.compiled = make(map[int]bool), make(map[int]*Function)
	}
	st.onPath[ref.ObjectNum] = true
	defer delete(st.onPath, ref.ObjectNum)
	f, err := compile(ctx, doc, obj, st, depth)
	if err == nil {
		st.compiled[ref.ObjectNum] = f
	}
	return f, err
}

// compile compiles obj for [newAt], which has not met it before.
func compile(ctx context.Context, doc *document.Document, obj ast.PdfObject, st *compileState, depth int) (*Function, error) {
	resolved, err := document.ResolveObject(ctx, doc, obj)
	if err != nil {
		return nil, fmt.Errorf("resolving function object: %w", err)
	}

	// isStream is tracked explicitly rather than inferred from stream.Dict:
	// the zero ast.PdfStream carries a nil dict AND a nil loader, so a field
	// check would confuse "not a stream" with "a stream whose dict is empty"
	// and could reach DecodeStream with nothing to read.
	var dict ast.PdfDict
	var stream ast.PdfStream
	var isStream bool
	switch v := resolved.(type) {
	case ast.PdfStream:
		stream, dict, isStream = v, v.Dict, true
	case ast.PdfDict:
		dict = v
	default:
		return nil, fmt.Errorf("%w: got %T", ErrMalformed, resolved)
	}

	typeNum, err := document.ResolveInt(ctx, doc, dict["FunctionType"])
	if err != nil {
		return nil, fmt.Errorf("%w: no /FunctionType: %w", ErrMalformed, err)
	}

	f := &Function{kind: intconv.Clamp(typeNum)}
	if f.domain, err = floats(ctx, doc, dict["Domain"]); err != nil {
		return nil, fmt.Errorf("%w: /Domain: %w", ErrMalformed, err)
	}
	if len(f.domain) < 2 || len(f.domain)%2 != 0 {
		return nil, fmt.Errorf("%w: /Domain is required and holds pairs", ErrMalformed)
	}
	if len(f.domain)/2 > maxInputs {
		return nil, fmt.Errorf("%w: /Domain declares more than %d inputs", ErrMalformed, maxInputs)
	}
	// /Range is required for types 0 and 4 and optional for type 2, so an
	// absent one stays nil and the type's own initialiser decides. A present
	// one must be an array of numbers (ISO 32000-1, 7.10.1, Table 38): a
	// malformed /Range is reported rather than read as absent, which would
	// let a type 2 function guess its output count from /C0.
	if rangeObj, present := dict["Range"]; present {
		if f.rng, err = floats(ctx, doc, rangeObj); err != nil {
			return nil, fmt.Errorf("%w: /Range: %w", ErrMalformed, err)
		}
	}
	if len(f.rng)%2 != 0 {
		return nil, fmt.Errorf("%w: /Range does not hold pairs", ErrMalformed)
	}
	if len(f.rng)/2 > maxOutputs {
		return nil, fmt.Errorf("%w: /Range declares more than %d outputs", ErrMalformed, maxOutputs)
	}
	f.outputs = len(f.rng) / 2

	switch f.kind {
	case 0:
		return f, f.initSampled(ctx, doc, dict, stream, isStream, st)
	case 2:
		return f, f.initExponential(ctx, doc, dict)
	case 3:
		return f, f.initStitching(ctx, doc, dict, st, depth)
	case 4:
		return f, f.initPostScript(ctx, doc, stream, isStream)
	}
	return nil, fmt.Errorf("%w: %d", ErrUnsupportedType, f.kind)
}

// Outputs reports how many values [Function.Eval] returns.
func (f *Function) Outputs() int { return f.outputs }

// Inputs reports how many values [Function.Eval] requires, which /Domain
// declares as one pair per input.
//
// A caller feeding a colour space checks this rather than discovering the
// mismatch inside Eval: ISO 32000-1, 8.6.6.5 gives a DeviceN tint transform one
// input per colorant, and a file that breaks that should be refused by name
// rather than by a generic arity error from two layers down.
func (f *Function) Inputs() int { return len(f.domain) / 2 }

// GridPoints returns how many grid points [Function.Eval] reads at inputs, one
// value per input: two to the power of those a type 0 function interpolates, and
// 1 for any other type.
func (f *Function) GridPoints(inputs []float64) int64 {
	if f.kind != 0 || len(inputs) != len(f.size) {
		return 1
	}
	in := append(make([]float64, 0, stackInputs), inputs...)
	return 1 << len(f.cellAt(in, make([]int64, 0, stackInputs)).t)
}

// Size returns about how many bytes f holds, the same on every platform: its
// numbers, its samples above all, its program and its subfunctions, each
// counted once however many slots share it.
func (f *Function) Size() int64 {
	return f.sizeBeside(make(map[*Function]bool))
}

// sizeBeside is [Function.Size] without the functions of seen, which it adds f to.
func (f *Function) sizeBeside(seen map[*Function]bool) int64 {
	if seen[f] {
		return 0
	}
	seen[f] = true
	numbers := len(f.domain) + len(f.rng) + len(f.size) + len(f.encode) + len(f.decode) + len(f.samples) + len(f.c0) + len(f.c1) + len(f.bounds)
	n := int64(numbers)*8 + int64(len(f.packed))
	if f.program != nil {
		n += f.program.Size()
	}
	for _, part := range f.parts {
		n += part.sizeBeside(seen)
	}
	return n
}

// initSampled reads the sample table of a type 0 function.
//
// Per ISO 32000-1, 7.10.2 the samples are packed most significant bit first
// with no padding between them, /Encode defaults to [0 Size-1] per input and
// /Decode defaults to /Range.
//
// The FIRST input varies fastest in the table: the sample for indices
// (i0, i1, ... ) sits at i0 + i1*Size[0] + i2*Size[0]*Size[1] and so on, which
// is what [Function.evalSampled] compounds its stride to match. One input makes
// the two possible orderings identical, so nothing below a two-input function
// can tell a correct index from a transposed one.
//
// # Corpus evidence
//
//   - All corpora: on a real 7-colorant tint table, reading the first input
//     fastest makes each single-colorant corner return its own ink (/Cyan
//     gives 0,173,239 and /Magenta 236,0,140) while the transpose returns
//     colours no colorant explains.
func (f *Function) initSampled(ctx context.Context, doc *document.Document, dict ast.PdfDict, stream ast.PdfStream, isStream bool, st *compileState) error {
	if !isStream {
		return fmt.Errorf("%w: a type 0 function shall be a stream", ErrMalformed)
	}
	sizes, err := floats(ctx, doc, dict["Size"])
	if err != nil {
		return fmt.Errorf("%w: /Size: %w", ErrMalformed, err)
	}
	if len(sizes) != len(f.domain)/2 {
		return fmt.Errorf("%w: /Size holds one entry per input", ErrMalformed)
	}
	total, corners := int64(1), int64(1)
	for _, s := range sizes {
		n := numeric.ClampInt(s, 0, min(maxGridPoints, math.MaxInt))
		if n < 1 {
			return fmt.Errorf("%w: /Size entry %v is not positive", ErrMalformed, s)
		}
		f.size = append(f.size, n)
		if total > maxGridPoints/int64(n) {
			return fmt.Errorf("%w: /Size describes more than %d samples", ErrMalformed, int64(maxGridPoints))
		}
		total *= int64(n)
		if n > 1 {
			corners *= 2
		}
	}
	if limit := limits.ScaleStreamCap(doc.Limits(), maxCorners); corners > limit {
		return fmt.Errorf("%w: each evaluation reads %d samples, more than %d", ErrTooLarge, corners, limit)
	}
	if f.outputs == 0 {
		return fmt.Errorf("%w: a type 0 function requires /Range", ErrMalformed)
	}

	bpsInt, err := document.ResolveInt(ctx, doc, dict["BitsPerSample"])
	if err != nil {
		return fmt.Errorf("%w: no /BitsPerSample: %w", ErrMalformed, err)
	}
	bps := intconv.Clamp(bpsInt)
	switch bps {
	case 1, 2, 4, 8, 12, 16, 24, 32:
	default:
		return fmt.Errorf("%w: /BitsPerSample %d is not one of 1,2,4,8,12,16,24,32", ErrMalformed, bps)
	}

	// An /Encode or /Decode that is absent or unusable takes its default.
	if f.encode, err = floats(ctx, doc, dict["Encode"]); err != nil || len(f.encode) != 2*len(f.size) {
		f.encode = nil
		for _, n := range f.size {
			f.encode = append(f.encode, 0, float64(n-1))
		}
	}
	if f.decode, err = floats(ctx, doc, dict["Decode"]); err != nil || len(f.decode) != 2*f.outputs {
		f.decode = append([]float64(nil), f.rng...)
	}
	// An entry the context ended on is unread, not unusable.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("reading /Encode and /Decode: %w", err)
	}

	data, err := doc.DecodeStream(ctx, stream)
	if err != nil {
		return fmt.Errorf("decoding function samples: %w", err)
	}
	need := (total*int64(f.outputs)*int64(bps) + 7) / 8 // fits int64: at most maxGridPoints points of 32 outputs of 32 bits
	if int64(len(data)) < need {
		return fmt.Errorf("%w: sample stream holds %d bytes, want %d", ErrMalformed, len(data), need)
	}
	if st.read += need; st.read > doc.Limits().MaxStreamBytes {
		return fmt.Errorf("%w: samples of %d bytes", ErrTooLarge, st.read)
	}
	if total*int64(f.outputs) > int64(maxDecodedSamples-st.decoded) {
		f.packed, f.bps = data, bps
		return nil
	}
	want := int(total) * f.outputs // fits int: at most maxDecodedSamples (2^22), checked above
	st.decoded += want

	// 1<<bps-1 is exact for every permitted depth: 32 is the widest and fits a
	// float64 mantissa without loss.
	maxVal := sampleMax(bps)
	f.samples = make([]float64, want)
	for i := range want {
		if i%samplesPerContextCheck == 0 {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("decoding function samples: %w", err)
			}
		}
		f.samples[i] = float64(bitsAt(data, int64(i), bps)) / maxVal
	}
	return nil
}

// initExponential reads a type 2 function. Per ISO 32000-1, 7.10.3 /C0 and /C1
// default to [0] and [1], and /N is required.
func (f *Function) initExponential(ctx context.Context, doc *document.Document, dict ast.PdfDict) error {
	var err error
	// A /C0 or /C1 that is absent or unusable takes its default.
	if f.c0, err = floats(ctx, doc, dict["C0"]); err != nil || len(f.c0) == 0 {
		f.c0 = []float64{0}
	}
	if f.c1, err = floats(ctx, doc, dict["C1"]); err != nil || len(f.c1) == 0 {
		f.c1 = []float64{1}
	}
	// An entry the context ended on is unread, not unusable.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("reading /C0 and /C1: %w", err)
	}
	if len(f.c0) != len(f.c1) {
		return fmt.Errorf("%w: /C0 has %d values and /C1 has %d", ErrMalformed, len(f.c0), len(f.c1))
	}
	if len(f.c0) > maxOutputs {
		return fmt.Errorf("%w: /C0 declares more than %d outputs", ErrMalformed, maxOutputs)
	}
	nObj, err := document.ResolveObject(ctx, doc, dict["N"])
	if err != nil {
		return fmt.Errorf("%w: no /N: %w", ErrMalformed, err)
	}
	n, isNum := document.Number(nObj)
	if !isNum {
		return fmt.Errorf("%w: /N is not a number", ErrMalformed)
	}
	f.expN = n
	// /Range is optional here, so the output count comes from /C0 when absent.
	if f.outputs == 0 {
		f.outputs = len(f.c0)
	}
	if f.outputs != len(f.c0) {
		return fmt.Errorf("%w: /Range declares %d outputs and /C0 holds %d", ErrMalformed, f.outputs, len(f.c0))
	}
	return nil
}

// initStitching reads a type 3 function and compiles its subfunctions.
//
// Per ISO 32000-1, 7.10.4, Table 39 a stitching function takes one input,
// /Functions holds its k subfunctions, each of one input and all yielding the
// same number of values, /Bounds holds the k-1 values that split /Domain into
// k subdomains, in increasing order and within /Domain, and /Encode holds one
// pair per subfunction mapping its subdomain onto that function's input.
// /Range is optional, so an absent one leaves the output count to the
// subfunctions.
//
// Equal adjacent bounds are accepted, relaxing 7.10.4's strict Domain0 <
// Bounds0 < ... < Domain1: they describe an empty subdomain that
// [Function.evalStitching] never selects, so the function stays well defined,
// and pdf.js evaluates them the same way. A decreasing bound, or one outside
// /Domain, describes no partition and is refused.
func (f *Function) initStitching(ctx context.Context, doc *document.Document, dict ast.PdfDict, st *compileState, depth int) error {
	if len(f.domain) != 2 {
		return fmt.Errorf("%w: a type 3 function takes one input, /Domain declares %d", ErrMalformed, len(f.domain)/2)
	}
	f.nested = 1
	if depth >= maxStitchDepth {
		return fmt.Errorf("%w: nested deeper than %d", ErrStitchTooLarge, maxStitchDepth)
	}
	parts, err := document.ResolveArray(ctx, doc, dict["Functions"])
	if err != nil {
		return fmt.Errorf("%w: /Functions: %w", ErrMalformed, err)
	}
	k := len(parts)
	if k == 0 {
		return fmt.Errorf("%w: /Functions is empty", ErrMalformed)
	}

	// /Bounds is required even for k = 1, where it is the empty array.
	if f.bounds, err = floats(ctx, doc, dict["Bounds"]); err != nil {
		return fmt.Errorf("%w: /Bounds: %w", ErrMalformed, err)
	}
	if len(f.bounds) != k-1 {
		return fmt.Errorf("%w: /Bounds holds %d values for %d functions", ErrMalformed, len(f.bounds), k)
	}
	prev := f.domain[0]
	for _, b := range f.bounds {
		if b < prev || b > f.domain[1] {
			return fmt.Errorf("%w: /Bounds %v is not increasing within /Domain %v", ErrMalformed, f.bounds, f.domain)
		}
		prev = b
	}
	if f.encode, err = floats(ctx, doc, dict["Encode"]); err != nil {
		return fmt.Errorf("%w: /Encode: %w", ErrMalformed, err)
	}
	if len(f.encode) != 2*k {
		return fmt.Errorf("%w: /Encode holds one pair per function", ErrMalformed)
	}

	outputs := 0
	for i, part := range parts {
		sub, err := newAt(ctx, doc, part, st, depth+1)
		if err != nil {
			return fmt.Errorf("stitching subfunction %d: %w", i, err)
		}
		if sub.Inputs() != 1 {
			return fmt.Errorf("%w: subfunction %d takes %d inputs, want 1", ErrMalformed, i, sub.Inputs())
		}
		if i == 0 {
			outputs = sub.Outputs()
		} else if sub.Outputs() != outputs {
			return fmt.Errorf("%w: subfunction %d yields %d values, subfunction 0 yields %d",
				ErrMalformed, i, sub.Outputs(), outputs)
		}
		f.parts = append(f.parts, sub)
		f.nested = max(f.nested, 1+sub.nested)
	}
	if f.outputs == 0 {
		f.outputs = outputs
	}
	if f.outputs != outputs {
		return fmt.Errorf("%w: /Range declares %d outputs and the subfunctions yield %d", ErrMalformed, f.outputs, outputs)
	}
	return nil
}

// initPostScript reads and compiles a type 4 function, whose program
// [postscript.Program.Execute] runs.
func (f *Function) initPostScript(ctx context.Context, doc *document.Document, stream ast.PdfStream, isStream bool) error {
	if !isStream {
		return fmt.Errorf("%w: a type 4 function shall be a stream", ErrMalformed)
	}
	if f.outputs == 0 {
		return fmt.Errorf("%w: a type 4 function requires /Range", ErrMalformed)
	}
	data, err := doc.DecodeStream(ctx, stream)
	if err != nil {
		return fmt.Errorf("decoding function program: %w", err)
	}
	program, err := postscript.Compile(data)
	if err != nil {
		return fmt.Errorf("compiling type 4 program: %w", err)
	}
	f.program = program
	return nil
}

// Eval evaluates the function, returning one value per output in a new slice.
// Each input is clamped to its /Domain pair, and each output to its /Range pair
// when the function has one. A count of inputs other than [Function.Inputs]
// returns [ErrInputCount], and a type 4 program that leaves too few values
// [ErrMalformed].
func (f *Function) Eval(inputs []float64) ([]float64, error) {
	if len(inputs) != len(f.domain)/2 {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrInputCount, len(inputs), len(f.domain)/2)
	}
	clamped := make([]float64, 0, stackInputs)
	for i, v := range inputs {
		clamped = append(clamped, clamp(v, f.domain[2*i], f.domain[2*i+1]))
	}

	switch f.kind {
	case 0:
		return f.evalSampled(clamped), nil
	case 2:
		return f.evalExponential(clamped[0]), nil
	case 3:
		return f.evalStitching(clamped[0])
	case 4:
		out, err := f.program.Execute(clamped)
		if err != nil {
			return nil, fmt.Errorf("evaluating type 4 function: %w", err)
		}
		// The program leaves its outputs on the stack; the LAST n are the
		// result per ISO 32000-1, 7.10.5, and /Range clips them.
		if len(out) < f.outputs {
			return nil, fmt.Errorf("%w: program left %d values, want %d", ErrMalformed, len(out), f.outputs)
		}
		out = out[len(out)-f.outputs:]
		for j := range out {
			out[j] = clamp(out[j], f.rng[2*j], f.rng[2*j+1])
		}
		return out, nil
	}
	return nil, fmt.Errorf("%w: %d", ErrUnsupportedType, f.kind)
}

// evalSampled interpolates the sample table. Multilinear interpolation over m
// inputs visits 2^m corners; a Separation tint transform has one input, so the
// common case is the two-corner line. It overwrites inputs, which is
// [Function.Eval]'s own copy.
func (f *Function) evalSampled(inputs []float64) []float64 {
	c := f.cellAt(inputs, make([]int64, 0, stackInputs))
	out := make([]float64, f.outputs)
	if len(c.t) > smallCell {
		f.sumLargeCell(out, c)
	} else {
		for corner := range uint(1) << len(c.t) {
			weight, idx := c.weight, c.base
			for i, t := range c.t {
				if corner&(1<<i) != 0 {
					weight *= t
					idx += c.strides[i]
				} else {
					weight *= 1 - t
				}
			}
			f.addSample(out, idx, weight)
		}
	}

	for j := range out {
		out[j] = clamp(
			interpolate(out[j], 0, 1, f.decode[2*j], f.decode[2*j+1]),
			f.rng[2*j], f.rng[2*j+1])
	}
	return out
}

// cell is where in the grid of a type 0 function its inputs fall: the grid
// points that surround them, but for the ones that weigh nothing.
type cell struct {
	// base is the index of the grid point below the inputs, or at an input
	// that falls on a grid point.
	base int64
	// t holds how far past its grid point each input is that falls between
	// two, above 0 and under 1, and strides how far apart in the table those
	// two are.
	t       []float64
	strides []int64
	// weight is 1, or NaN for an input that is.
	weight float64
}

// cellAt returns the cell inputs fall in. It overwrites inputs, which c.t
// shares, and appends to strides.
func (f *Function) cellAt(inputs []float64, strides []int64) cell {
	c := cell{t: inputs[:0], strides: strides, weight: 1}
	stride := int64(1)
	for i, x := range inputs {
		e := interpolate(x, f.domain[2*i], f.domain[2*i+1], f.encode[2*i], f.encode[2*i+1])
		e = clamp(e, 0, float64(f.size[i]-1))
		// e is NaN when the /Encode range overflows a float64.
		lo := numeric.ClampInt(math.Floor(e), 0, f.size[i]-1)
		c.base += int64(lo) * stride
		switch t := e - float64(lo); {
		case t > 0:
			c.t = append(c.t, t)
			c.strides = append(c.strides, stride)
		case t != 0:
			c.weight = t
		}
		stride *= int64(f.size[i])
	}
	return c
}

// addSample adds to out, one value per output, the samples of the grid point at
// idx times weight.
func (f *Function) addSample(out []float64, idx int64, weight float64) {
	if f.samples == nil {
		for j := range out {
			out[j] += float64(weight * (float64(bitsAt(f.packed, idx*int64(f.outputs)+int64(j), f.bps)) / sampleMax(f.bps)))
		}
		return
	}
	for j, v := range f.samples[int(idx)*f.outputs:][:len(out)] { // fits int: a decoded table holds at most maxDecodedSamples
		out[j] += float64(weight * v)
	}
}

// smallCell is how many inputs between grid points [Function.evalSampled] weighs
// each corner of on its own, and tabledInputs how many of a larger cell
// [Function.sumLargeCell] tables the corners of.
const (
	smallCell    = 3
	tabledInputs = 6
)

// sumLargeCell adds the weighted samples of every corner of c to out, in the
// order and to the values the loop of [Function.evalSampled] gives: the weights
// and offsets of the first [tabledInputs] inputs are worked out once, for the
// corners of the others to share.
func (f *Function) sumLargeCell(out []float64, c cell) {
	var weights [1 << tabledInputs]float64
	var offsets [1 << tabledInputs]int64
	low := min(len(c.t), tabledInputs)
	weights[0], offsets[0] = c.weight, c.base
	for i, t := range c.t[:low] {
		n := 1 << i
		for k := range n {
			weights[n+k], offsets[n+k] = weights[k]*t, offsets[k]+c.strides[i]
			weights[k] *= 1 - t
		}
	}
	high, strides := c.t[low:], c.strides[low:]
	for corner := range uint64(1) << len(high) {
		offset := int64(0)
		for i := range high {
			if corner&(1<<i) != 0 {
				offset += strides[i]
			}
		}
		for k := range 1 << low {
			weight := weights[k]
			for i, t := range high {
				if corner&(1<<i) != 0 {
					weight *= t
				} else {
					weight *= 1 - t
				}
			}
			f.addSample(out, offsets[k]+offset, weight)
		}
	}
}

// evalStitching picks the subfunction whose subdomain holds x, maps x through
// that subfunction's /Encode pair and evaluates it.
//
// Per ISO 32000-1, 7.10.4 the subdomains are half-open, Bounds(i-1) <= x <
// Bounds(i), except the last, which is closed at Domain1: a value equal to a
// bound belongs to the subdomain it opens, and x = Domain1 to the last one. An
// empty subdomain left by equal bounds is never selected, as in pdf.js.
func (f *Function) evalStitching(x float64) ([]float64, error) {
	// The first bound above x, 0 for a NaN.
	i := sort.Search(len(f.bounds), func(i int) bool { return !(x >= f.bounds[i]) })
	lo, hi := f.domain[0], f.domain[1]
	if i > 0 {
		lo = f.bounds[i-1]
	}
	if i < len(f.bounds) {
		hi = f.bounds[i]
	}
	out, err := f.parts[i].Eval([]float64{interpolate(x, lo, hi, f.encode[2*i], f.encode[2*i+1])})
	if err != nil {
		return nil, fmt.Errorf("evaluating stitching subfunction %d: %w", i, err)
	}
	if len(f.rng) == 2*len(out) {
		for j := range out {
			out[j] = clamp(out[j], f.rng[2*j], f.rng[2*j+1])
		}
	}
	return out, nil
}

// evalExponential computes C0 + x^N * (C1 - C0) per ISO 32000-1, 7.10.3.
func (f *Function) evalExponential(x float64) []float64 {
	xn := x
	if f.expN != 1 {
		xn = detmath.Pow(x, f.expN)
	}
	out := make([]float64, len(f.c0))
	for j := range f.c0 {
		out[j] = f.c0[j] + float64(xn*(f.c1[j]-f.c0[j]))
		if len(f.rng) == 2*len(f.c0) {
			out[j] = clamp(out[j], f.rng[2*j], f.rng[2*j+1])
		}
	}
	return out
}

// sampleMax returns the highest value of a sample of bps bits, at most 32.
func sampleMax(bps int) float64 { return float64(uint64(1)<<uint(bps) - 1) }

// bitsAt reads the i-th sample of width bps, packed most significant bit first
// with no padding, per ISO 32000-1, 7.10.2.
func bitsAt(data []byte, i int64, bps int) uint64 {
	start := i * int64(bps) // fits int64: the samples of a stream take at most eight times its bytes
	end := start + int64(bps)
	// At most 32 bits starting anywhere in a byte span five bytes.
	var v uint64
	for k := start / 8; k < (end+7)/8; k++ {
		v <<= 8
		if k < int64(len(data)) {
			v |= uint64(data[k])
		}
	}
	return v >> uint(-end&7) & // fits int: 0 to 7
		(1<<uint(bps) - 1)
}

// interpolate maps x from [xmin, xmax] onto [ymin, ymax]. A degenerate input
// interval yields ymin rather than a division by zero.
func interpolate(x, xmin, xmax, ymin, ymax float64) float64 {
	if xmin == xmax {
		return ymin
	}
	return ymin + float64((x-xmin)*((ymax-ymin)/(xmax-xmin)))
}

func clamp(v, lo, hi float64) float64 {
	if lo > hi {
		lo, hi = hi, lo
	}
	return min(max(v, lo), hi)
}

// floats resolves obj as an array of numbers. Its errors name no sentinel: a
// caller that reports one wraps [ErrMalformed].
func floats(ctx context.Context, doc *document.Document, obj ast.PdfObject) ([]float64, error) {
	if obj == nil {
		return nil, errors.New("absent")
	}
	arr, err := document.ResolveArray(ctx, doc, obj)
	if err != nil {
		return nil, fmt.Errorf("resolving number array: %w", err)
	}
	out := make([]float64, 0, len(arr))
	for _, v := range arr {
		resolved, err := document.ResolveObject(ctx, doc, v)
		if err != nil {
			return nil, fmt.Errorf("resolving array element: %w", err)
		}
		n, isNum := document.Number(resolved)
		if !isNum {
			return nil, fmt.Errorf("array holds a non-number %T", resolved)
		}
		out = append(out, n)
	}
	return out, nil
}
