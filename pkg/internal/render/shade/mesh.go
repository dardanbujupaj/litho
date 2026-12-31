package shade

import (
	"context"
	"fmt"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// maxMeshValues is how many numbers of a mesh shading are held at a time: two
// coordinates per vertex or control point, plus its colour values. The vertex
// data comes from a stream the file controls, and the stream budget alone
// allows a quarter of a gigabyte of it, which unpacks to billions of values of
// 8 bytes each. A mesh of more is read again at each paint, this many values at
// a time ([meshReader]), and paints as one held whole would: ISO 32000-1,
// 8.7.4.5.5 to 8.7.4.5.8 put no bound on a mesh. 1<<23 values is 64 MiB of
// float64, room for a million Gouraud vertices in an RGB space or two hundred
// thousand Coons patches.
//
// # Corpus evidence
//
//   - All corpora: 5,142 shadings, 2,697 of them meshes (2,669 type 4, 1
//     type 5, 2 type 6, 25 type 7). The largest stores 69,840 values (1,455
//     tensor patches), under 1% of the bound; the most triangles in one mesh
//     is 162.
const maxMeshValues = 1 << 23

// meshParams are the stream-layout entries of Tables 82 to 84.
type meshParams struct {
	kind      int
	coordBits int
	compBits  int
	flagBits  int // 0 for type 5, which carries no flags
	perRow    int // type 5 only
	nvals     int
	decode    []float64 // xmin xmax ymin ymax, then one pair per value
}

// mesh is the geometry of a mesh, or of the part of it a [meshReader] reads
// into it. Each vertex or patch corner has nvals values in colors.
type mesh struct {
	points  []geom.Point
	colors  []float64
	tris    [][3]int32
	patches []patch
}

// size returns how many values m holds, as [maxMeshValues] counts them.
func (m *mesh) size() int64 {
	return 2*int64(len(m.points)) + int64(len(m.colors)) + patchValues*int64(len(m.patches))
}

// longMesh is a mesh that one part of [maxMeshValues] values does not end,
// which each paint reads from its stream.
type longMesh struct {
	params meshParams
	// decode returns the vertex data.
	decode func(context.Context) ([]byte, error)
}

// initMesh reads the layout entries of a type 4 to 7 shading and its vertex
// data.
func (s *Shading) initMesh(ctx context.Context, doc *document.Document, dict ast.PdfDict, stream ast.PdfStream) error {
	p := meshParams{kind: s.kind}
	var err error
	if p.coordBits, err = intEntry(ctx, doc, dict, "BitsPerCoordinate"); err != nil {
		return err
	}
	// Tables 82 to 84 list the permitted depths.
	switch p.coordBits {
	case 1, 2, 4, 8, 12, 16, 24, 32:
	default:
		return fmt.Errorf("%w: /BitsPerCoordinate %d", ErrMalformed, p.coordBits)
	}
	if p.compBits, err = intEntry(ctx, doc, dict, "BitsPerComponent"); err != nil {
		return err
	}
	switch p.compBits {
	case 1, 2, 4, 8, 12, 16:
	default:
		return fmt.Errorf("%w: /BitsPerComponent %d", ErrMalformed, p.compBits)
	}
	if s.kind == 5 {
		if p.perRow, err = intEntry(ctx, doc, dict, "VerticesPerRow"); err != nil {
			return err
		}
		if p.perRow < 2 {
			return fmt.Errorf("%w: /VerticesPerRow %d", ErrMalformed, p.perRow)
		}
	} else {
		if p.flagBits, err = intEntry(ctx, doc, dict, "BitsPerFlag"); err != nil {
			return err
		}
		switch p.flagBits {
		case 2, 4, 8:
		default:
			return fmt.Errorf("%w: /BitsPerFlag %d", ErrMalformed, p.flagBits)
		}
	}
	// Under a /Function each vertex carries one parametric value t in place
	// of the colour components (8.7.4.5.5).
	p.nvals = s.ncomp
	if s.funcs != nil {
		p.nvals = 1
	}
	if p.decode, err = numbers(ctx, doc, dict["Decode"]); err != nil {
		return fmt.Errorf("%w: /Decode: %w", ErrMalformed, err)
	}
	if len(p.decode) < 4+2*p.nvals {
		return fmt.Errorf("%w: /Decode holds %d numbers, want %d", ErrMalformed, len(p.decode), 4+2*p.nvals)
	}
	p.decode = p.decode[:4+2*p.nvals]

	decode := func(ctx context.Context) ([]byte, error) {
		data, err := doc.DecodeStream(ctx, stream)
		if err != nil {
			return nil, fmt.Errorf("decoding mesh data: %w", err)
		}
		return data, nil
	}
	data, err := decode(ctx)
	if err != nil {
		return err
	}
	s.nvals = p.nvals
	if err := s.readMesh(ctx, data, p, maxMeshValues); err != nil {
		return err
	}
	if s.long != nil {
		s.long.decode = decode
	}
	if s.funcs != nil {
		return s.buildRamp(p.decode[4], p.decode[5])
	}
	return nil
}

// readMesh reads the vertex data of a mesh shading. It keeps the mesh when the
// first part, of at most limit values, ends it. Otherwise it sets long, and
// reads a patch mesh to its end to count the patches.
func (s *Shading) readMesh(ctx context.Context, data []byte, p meshParams, limit int) error {
	r := newMeshReader(data, p, limit)
	m := &mesh{}
	if err := r.next(ctx, m); err != nil {
		return err
	}
	defer func() { s.read += r.values }()
	s.npatches = len(m.patches)
	if r.done {
		s.mesh = mesh{points: fit(m.points), colors: fit(m.colors), tris: fit(m.tris), patches: m.patches}
		return nil
	}
	s.long = &longMesh{params: p}
	for p.kind >= 6 && !r.done {
		if err := r.next(ctx, m); err != nil {
			return err
		}
		s.npatches += len(m.patches)
	}
	return nil
}

// fit returns s without the room a reader set aside for what the mesh did not
// hold, such as the triangles its vertices could have formed: a mesh is kept
// for the whole render.
func fit[E any](s []E) []E {
	switch {
	case len(s) == 0:
		return nil
	case cap(s)-len(s) > len(s)/8:
		return slices.Clone(s)
	}
	return s
}

// meshReader reads the vertex data of a mesh shading, limit values at a time.
//
// A truncated record at the end of the data ends the mesh and keeps what
// came before, as poppler and pdf.js do: ISO 32000-1, 8.7.4.5.5 to 8.7.4.5.8
// define no partial record, and a stream cut short mid-record is the common
// damage. A flag outside the type's range, or a patch that continues a
// previous one when there is none, ends the mesh for the same reason.
type meshReader struct {
	r     bitReader
	p     meshParams
	limit int
	// done is set once the mesh has ended.
	done bool
	// values is how many values the parts read so far hold.
	values int64

	// tri holds the vertices of the triangle being read, or read last, of a
	// type 4 mesh, triColors their values.
	tri       []geom.Point
	triColors []float64

	// row and col are the cell of a type 5 mesh to read next.
	row, col int

	// last is the patch read last, nil before the first, its values in
	// lastColors.
	last       *patch
	lastColors []float64
}

func newMeshReader(data []byte, p meshParams, limit int) *meshReader {
	return &meshReader{r: bitReader{data: data}, p: p, limit: limit}
}

// next reads the next part of the mesh into m, in place of what it holds.
func (mr *meshReader) next(ctx context.Context, m *mesh) error {
	m.points, m.colors, m.tris, m.patches = m.points[:0], m.colors[:0], m.tris[:0], m.patches[:0]
	defer func() { mr.values += m.size() }()
	switch mr.p.kind {
	case 4:
		return mr.freeForm(ctx, m)
	case 5:
		return mr.lattice(ctx, m)
	}
	return mr.patches(ctx, m)
}

// checkCtxEvery is how many mesh records are read between context checks.
const checkCtxEvery = 256

// readVertex reads one vertex's coordinates and colour values, decoded
// through /Decode, and appends them. It reports false when the data ends
// first, leaving the mesh unchanged.
func (m *mesh) readVertex(r *bitReader, p meshParams) (int32, bool) {
	pt, ok := readPoint(r, p)
	if !ok {
		return 0, false
	}
	n := len(m.colors)
	for i := range p.nvals {
		raw, ok := r.read(p.compBits)
		if !ok {
			m.colors = m.colors[:n]
			return 0, false
		}
		m.colors = append(m.colors, DecodeValue(raw, p.compBits, p.decode[4+2*i], p.decode[5+2*i]))
	}
	m.points = append(m.points, pt)
	return int32(len(m.points) - 1), true //nolint:gosec // len(points) <= maxMeshValues/2, which fits int32
}

// readPoint reads one coordinate pair, decoded through /Decode.
func readPoint(r *bitReader, p meshParams) (geom.Point, bool) {
	x, okX := r.read(p.coordBits)
	y, okY := r.read(p.coordBits)
	if !okX || !okY {
		return geom.Point{}, false
	}
	return geom.Point{
		X: DecodeValue(x, p.coordBits, p.decode[0], p.decode[1]),
		Y: DecodeValue(y, p.coordBits, p.decode[2], p.decode[3]),
	}, true
}

// freeForm reads a type 4 mesh (8.7.4.5.5). Each vertex carries an edge
// flag: 0 starts a new triangle, whose next two vertices' flags are ignored;
// 1 forms a triangle with the previous triangle's second and third vertices
// (vb, vc); 2 with its first and third (va, vc). Each vertex starts on a byte
// boundary, which is how poppler and pdf.js read the stream.
func (mr *meshReader) freeForm(ctx context.Context, m *mesh) error {
	r, p := &mr.r, mr.p
	// The part holds at most a vertex for each record of the data, up to the
	// limit, and a triangle for each vertex past the second.
	size := (p.flagBits + 2*p.coordBits + p.nvals*p.compBits + 7) / 8 // fits int: at most 73 bytes
	vertices := min(len(mr.tri)+(len(r.data)-r.off)/size, mr.limit/(2+p.nvals))
	m.points = slices.Grow(m.points, vertices)
	m.colors = slices.Grow(m.colors, vertices*p.nvals) // fits int: at most limit
	m.tris = slices.Grow(m.tris, max(0, vertices-2))
	// A triangle may lean on the one before it, in the part read before.
	m.points = append(m.points, mr.tri...)
	m.colors = append(m.colors, mr.triColors...)
	cur := make([]int32, len(mr.tri), 3)
	for i := range cur {
		cur[i] = int32(i) //nolint:gosec // three at most
	}
	for n := 0; len(m.colors)+2*len(m.points)+2+p.nvals <= mr.limit; n++ {
		if n%checkCtxEvery == 0 {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("reading free-form mesh: %w", err)
			}
		}
		flag, ok := r.read(p.flagBits)
		if !ok {
			mr.done = true
			return nil
		}
		v, ok := m.readVertex(r, p)
		if !ok {
			mr.done = true
			return nil
		}
		r.align()
		switch {
		case len(cur) < 3:
			cur = append(cur, v)
		case flag == 0:
			cur = append(cur[:0], v)
		case flag == 1:
			cur[0], cur[1], cur[2] = cur[1], cur[2], v
		case flag == 2:
			cur[1], cur[2] = cur[2], v
		default:
			mr.done = true
			return nil
		}
		if len(cur) == 3 {
			m.tris = append(m.tris, [3]int32{cur[0], cur[1], cur[2]})
		}
	}
	mr.tri, mr.triColors = mr.tri[:0], mr.triColors[:0]
	for _, v := range cur {
		mr.tri = append(mr.tri, m.points[v])
		at := int(v) * p.nvals // fits int: an offset in colors
		mr.triColors = append(mr.triColors, m.colors[at:at+p.nvals]...)
	}
	return nil
}

// lattice reads a type 5 mesh (8.7.4.5.6): rows of /VerticesPerRow
// vertices, each pair of adjacent rows split into two triangles per cell.
// Each vertex starts on a byte boundary, as poppler reads the stream, so a
// vertex is found by its place: a part is a run of whole rows, or of the cells
// between two rows too long for one part.
func (mr *meshReader) lattice(ctx context.Context, m *mesh) error {
	r, p := &mr.r, mr.p
	size := (2*p.coordBits + p.nvals*p.compBits + 7) / 8 // fits int: at most 72 bytes, 32 values of 16 bits
	rows := len(r.data) / size / p.perRow                // whole rows; a row cut short draws nothing
	if mr.row+1 >= rows {
		mr.done = true
		return nil
	}
	vertices := max(4, mr.limit/(2+p.nvals))
	cols, n := p.perRow-mr.col, 2
	if p.perRow <= vertices/2 {
		n = min(vertices/p.perRow, rows-mr.row)
	} else {
		cols = min(cols, vertices/2)
	}
	m.points = slices.Grow(m.points, n*cols)         // fits int: at most vertices
	m.colors = slices.Grow(m.colors, n*cols*p.nvals) // fits int: at most limit
	m.tris = slices.Grow(m.tris, 2*(n-1)*(cols-1))   // fits int: under twice vertices
	for y := range n {
		r.off, r.pos = size*((mr.row+y)*p.perRow+mr.col), 0 // fits int: at most len(data), a vertex of its whole rows
		for x := range cols {
			if x%checkCtxEvery == 0 {
				if err := ctx.Err(); err != nil {
					return fmt.Errorf("reading lattice mesh: %w", err)
				}
			}
			if _, ok := m.readVertex(r, p); !ok {
				return fmt.Errorf("%w: a lattice vertex past the data", ErrMalformed)
			}
			r.align()
		}
	}
	for y := range n - 1 {
		for x := range cols - 1 {
			if len(m.tris)%checkCtxEvery == 0 {
				if err := ctx.Err(); err != nil {
					return fmt.Errorf("reading lattice mesh: %w", err)
				}
			}
			at := int32(y*cols + x)   //nolint:gosec // a vertex of the part, at most maxMeshValues
			below := at + int32(cols) //nolint:gosec // as above
			m.tris = append(m.tris, [3]int32{at, at + 1, below}, [3]int32{at + 1, below + 1, below})
		}
	}
	// The next part starts on the last row or column of this one.
	if mr.col+cols < p.perRow {
		mr.col += cols - 1
	} else {
		mr.row, mr.col = mr.row+n-1, 0
	}
	mr.done = mr.row+1 >= rows
	return nil
}

// boundary lists, in stream order, the indices i*4+j of the twelve boundary
// control points p_ij of a patch: p00 p01 p02 p03 p13 p23 p33 p32 p31 p30 p20
// p10 (ISO 32000-1, 8.7.4.5.7, Figure 98, and Table 85). The corners sit at
// positions 0, 3, 6 and 9, in the order the colours c00 c03 c33 c30 come.
var boundary = [12]int{0, 1, 2, 3, 7, 11, 15, 14, 13, 12, 8, 4}

// patchValues is how many numbers the control points of a patch hold.
const patchValues = 2 * 16

// interior lists, in stream order, the four interior points of a
// tensor-product patch: p11 p12 p22 p21 (8.7.4.5.8, Table 86).
var interior = [4]int{5, 6, 10, 9}

// patches reads a type 6 or 7 mesh. Flag 0 starts a patch with all its
// points and four colours. Flags 1, 2 and 3 continue the previous patch: its
// edge D2, D3 or D4 (boundary positions 3-6, 6-9, 9-0) becomes the new
// patch's first edge, with that edge's two corner colours, and the stream
// supplies the rest. Each patch starts on a byte boundary, as poppler and
// pdf.js read the stream.
func (mr *meshReader) patches(ctx context.Context, m *mesh) error {
	r, p := &mr.r, mr.p
	// A patch may continue the one before it, in the part read before.
	prev := mr.last
	m.colors = append(m.colors, mr.lastColors...)
	for n := 0; patchValues*len(m.patches)+len(m.colors)+patchValues+4*p.nvals <= mr.limit; n++ { // fits int: at most limit and one patch
		if n%checkCtxEvery == 0 {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("reading patch mesh: %w", err)
			}
		}
		flag, ok := r.read(p.flagBits)
		if !ok || flag > 3 || (flag != 0 && prev == nil) {
			mr.done = true
			return nil
		}
		var pt patch
		first := 0 // the boundary position the stream starts at
		firstColor := 0
		if flag != 0 {
			f := intconv.Clamp(flag)
			for k := range 4 {
				pt.p[boundary[k]] = prev.p[boundary[(3*f+k)%12]]
			}
			pt.c[0] = prev.c[f]
			pt.c[1] = prev.c[(f+1)%4]
			first, firstColor = 4, 2
		}
		complete := true
		for k := first; k < 12 && complete; k++ {
			pt.p[boundary[k]], complete = readPoint(r, p)
		}
		if p.kind == 7 {
			for k := 0; k < 4 && complete; k++ {
				pt.p[interior[k]], complete = readPoint(r, p)
			}
		}
		n0 := len(m.colors)
		for k := firstColor; k < 4 && complete; k++ {
			pt.c[k] = int32(len(m.colors)) //nolint:gosec // len(colors) <= maxMeshValues, which fits int32
			for i := 0; i < p.nvals && complete; i++ {
				var raw uint64
				raw, complete = r.read(p.compBits)
				m.colors = append(m.colors, DecodeValue(raw, p.compBits, p.decode[4+2*i], p.decode[5+2*i]))
			}
		}
		if !complete {
			m.colors = m.colors[:n0]
			mr.done = true
			return nil
		}
		r.align()
		if p.kind == 6 {
			coonsInterior(&pt)
		}
		m.patches = append(m.patches, pt)
		prev = &m.patches[len(m.patches)-1]
	}
	last := *prev // the limit has room for a patch
	mr.lastColors = mr.lastColors[:0]
	for k, c := range last.c {
		mr.lastColors = append(mr.lastColors, m.colors[c:int(c)+p.nvals]...)
		last.c[k] = int32(k * p.nvals) //nolint:gosec // at most 4 x maxComponents
	}
	mr.last = &last
	return nil
}

// coonsInterior sets the four interior points of a Coons patch so that the
// tensor-product surface they define is the Coons surface: the equations of
// ISO 32000-1, 8.7.4.5.8, which express p11, p12, p21 and p22 in terms of
// the boundary points.
func coonsInterior(pt *patch) {
	// q is the weighted sum of the points p_ij named by the terms, over 9.
	type term struct {
		w    float64
		i, j int
	}
	q := func(terms ...term) geom.Point {
		var out geom.Point
		for _, t := range terms {
			out.X += float64(t.w * pt.p[4*t.i+t.j].X)
			out.Y += float64(t.w * pt.p[4*t.i+t.j].Y)
		}
		return geom.Point{X: out.X / 9, Y: out.Y / 9}
	}
	pt.p[5] = q(term{-4, 0, 0}, term{6, 0, 1}, term{6, 1, 0}, term{-2, 0, 3}, term{-2, 3, 0},
		term{3, 3, 1}, term{3, 1, 3}, term{-1, 3, 3})
	pt.p[6] = q(term{-4, 0, 3}, term{6, 0, 2}, term{6, 1, 3}, term{-2, 0, 0}, term{-2, 3, 3},
		term{3, 3, 2}, term{3, 1, 0}, term{-1, 3, 0})
	pt.p[9] = q(term{-4, 3, 0}, term{6, 3, 1}, term{6, 2, 0}, term{-2, 3, 3}, term{-2, 0, 0},
		term{3, 0, 1}, term{3, 2, 3}, term{-1, 0, 3})
	pt.p[10] = q(term{-4, 3, 3}, term{6, 3, 2}, term{6, 2, 3}, term{-2, 3, 0}, term{-2, 0, 3},
		term{3, 0, 2}, term{3, 2, 0}, term{-1, 0, 0})
}

// DecodeValue maps a raw sample of the given width onto [dmin, dmax], the
// Decode mapping of 8.7.4.5.5.
func DecodeValue(raw uint64, bits int, dmin, dmax float64) float64 {
	maxVal := float64(uint64(1)<<uint(bits) - 1) //nolint:gosec // bits <= 32, validated by initMesh
	return dmin + float64(raw)*(dmax-dmin)/maxVal
}

// bitReader reads big-endian bit fields from a byte slice, most significant
// bit first. It counts bytes, and bits within one byte alone: a 32-bit int
// cannot count the bits of 256 MiB of data.
type bitReader struct {
	data []byte
	off  int // the byte the next bit lies in
	pos  int // bits of that byte already read, under 8
}

// read returns the next n bits, n at most 32, and false when fewer remain.
func (r *bitReader) read(n int) (uint64, bool) {
	if n <= 0 || n > 32 {
		return 0, false
	}
	end := r.pos + n
	size := (end + 7) >> 3 // the bytes the bits lie in
	if size > len(r.data)-r.off {
		return 0, false
	}
	var v uint64
	for _, b := range r.data[r.off : r.off+size] {
		v = v<<8 | uint64(b)
	}
	r.off, r.pos = r.off+end>>3, end&7
	return v >> uint(-end&7) & (1<<uint(n) - 1), true
}

// align skips to the next byte boundary.
func (r *bitReader) align() {
	if r.pos > 0 {
		r.off, r.pos = r.off+1, 0
	}
}

// BitReader reads the bit fields of mesh data as [New] reads them, for a caller
// that rewrites the data.
type BitReader struct{ r bitReader }

// NewBitReader returns a reader at the start of data.
func NewBitReader(data []byte) *BitReader { return &BitReader{r: bitReader{data: data}} }

// Read returns the next n bits, n at most 32, and false when fewer remain.
func (b *BitReader) Read(n int) (uint64, bool) { return b.r.read(n) }

// Align skips to the next byte boundary, where a record starts.
func (b *BitReader) Align() { b.r.align() }

// intEntry resolves the integer entry key of dict.
func intEntry(ctx context.Context, doc *document.Document, dict ast.PdfDict, key string) (int, error) {
	v, err := document.ResolveInt(ctx, doc, dict[ast.PdfName(key)])
	if err != nil {
		return 0, fmt.Errorf("%w: /%s: %w", ErrMalformed, key, err)
	}
	return intconv.Clamp(v), nil
}
