package office

import (
	"fmt"
	"iter"
	"maps"

	"github.com/gotenberg/litho/pkg/internal/layout"
)

// MaxLayouts caps the layouts of a document whose pages decide something it
// shows: a footnote number, the room of a header, the page numbers of an
// index. Each layout may move what the one before it decided. Anti-DoS guard,
// not spec-mandated: the second layout draws what the first one decided and a
// third what the second one moved.
const MaxLayouts = 7

// Settling is something of a document that a layout decides and the next one
// draws.
type Settling struct {
	// Next returns what gives the next layout what the layout res decided,
	// called before res is released, nil when res drew it so.
	Next func(res *layout.Result) (take func())
	// Message is the warning when the last of [MaxLayouts] still decides
	// otherwise than it drew.
	Message string
}

// Settle lays a document out with lay until a layout draws each of parts as it
// decides it, and returns that layout, or the last of [MaxLayouts] and the
// messages of the parts it draws otherwise. A layout is released before the
// next one, which gives back what its pages hold.
func Settle(lay func() (*layout.Result, error), parts ...Settling) (*layout.Result, []string, error) {
	for n := 1; ; n++ {
		res, err := lay()
		if err != nil {
			return nil, nil, err
		}
		var takes []func()
		var open []string
		for _, p := range parts {
			if take := p.Next(res); take != nil {
				takes, open = append(takes, take), append(open, p.Message)
			}
		}
		if len(takes) == 0 || n == MaxLayouts {
			return res, open, nil
		}
		for _, take := range takes {
			take()
		}
		res.Release()
	}
}

// The warnings of what [Settle] leaves unsettled.
var (
	// NoteNumbersMessage is of the footnotes with another number than their
	// page's: the number itself moves the call to another page.
	NoteNumbersMessage = fmt.Sprintf("the footnote numbers of a page still moved after %d layouts and keep the last ones", MaxLayouts)
	// RunningHeadsMessage is of the pages whose header or footer has another
	// height than the room kept for it.
	RunningHeadsMessage = fmt.Sprintf("the room of a page's header or footer still changed after %d layouts and keeps the last one", MaxLayouts)
	// IndexPagesMessage is of the entries of an index with another page
	// number than their source's.
	IndexPagesMessage = fmt.Sprintf("the page numbers of an index still moved after %d layouts and keep the last ones", MaxLayouts)
)

// NextTexts is a [Settling] Next for text nodes the layout decides the text
// of, each with that text.
func NextTexts(texts iter.Seq2[*layout.Node, string]) func() {
	for t, s := range texts {
		if t.Text != s {
			return func() {
				for t, s := range texts {
					t.Text = s
				}
			}
		}
	}
	return nil
}

// RunningHeads are the heights of the headers and footers that show another
// text on their page than the one they were measured with, taller ones, by the
// 0-based index of the page: those the last layout drew, and those the next
// one keeps room for.
type RunningHeads struct {
	room, drawn map[int][2]float64
	layouts     int
}

// Reset forgets the heights drawn, before another layout.
func (h *RunningHeads) Reset() { h.drawn = nil }

// Draw records the heights of the header and the footer drawn on a page.
func (h *RunningHeads) Draw(page int, heights [2]float64) {
	if h.drawn == nil {
		h.drawn = map[int][2]float64{}
	}
	h.drawn[page] = heights
}

// Room returns the heights to keep room for on a page, false for those
// measured.
func (h *RunningHeads) Room(page int) ([2]float64, bool) {
	r, ok := h.room[page]
	return r, ok
}

// exactRooms is how many layouts take the heights the one before them drew as
// they are. The room they make moves the headings a header shows, to a page
// whose header then grows in its turn: the layouts after them keep the largest
// room each page needed, which such a move does not take back.
const exactRooms = 2

// Next is a [Settling] Next: it returns what makes the heights drawn the room
// of the next layout.
func (h *RunningHeads) Next() func() {
	room := h.drawn
	if h.layouts >= exactRooms {
		room = maps.Clone(h.room)
		for page, d := range h.drawn {
			r := h.room[page]
			if room == nil {
				room = map[int][2]float64{}
			}
			room[page] = [2]float64{max(r[0], d[0]), max(r[1], d[1])}
		}
	}
	if maps.Equal(room, h.room) {
		return nil
	}
	return func() {
		h.room = room
		h.layouts++
	}
}
