package pptx

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/models"
)

// TestSlideComments_AnsweredEmptyComment checks that a comment without text
// holds its replies, in the classic and in the modern parts, and that one
// without replies is not written.
func TestSlideComments_AnsweredEmptyComment(t *testing.T) {
	t.Parallel()
	const p15 = `xmlns:p15="http://schemas.microsoft.com/office/powerpoint/2012/main"`
	files := deckFiles(testDeck{slides: []testSlide{{
		rels: `<Relationship Id="rIdC" Type="` + relComments + `" Target="../comments/comment1.xml"/>` +
			`<Relationship Id="rIdM" Type="` + relModernComments + `" Target="../comments/modernComment1.xml"/>`,
	}}, parts: map[string]string{
		"ppt/commentAuthors.xml": `<p:cmAuthorLst ` + nsDecl + `><p:cmAuthor id="1" name="Jane"/></p:cmAuthorLst>`,
		"ppt/comments/comment1.xml": `<p:cmLst ` + nsDecl + ` ` + p15 + `><p:cm authorId="1" idx="1"><p:pos x="800" y="400"/><p:text/></p:cm><p:cm authorId="1" idx="3"><p:pos x="8" y="8"/><p:text> </p:text></p:cm>` +
			`<p:cm authorId="1" idx="2"><p:pos x="0" y="0"/><p:text>Classic.</p:text><p:extLst><p:ext uri="{C676402C-5697-4E1C-873F-D02D1690AC5C}"><p15:threadingInfo><p15:parentCm authorId="1" idx="1"/></p15:threadingInfo></p:ext></p:extLst></p:cm></p:cmLst>`,
		"ppt/comments/modernComment1.xml": `<p188:cmLst xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:p188="` + nsP188 + `">` +
			`<p188:cm id="{C}"><p188:pos x="127000" y="254000"/><p188:replyLst><p188:reply id="{R}"><p188:txBody><a:bodyPr/><a:p><a:r><a:t>Modern.</a:t></a:r></a:p></p188:txBody></p188:reply></p188:replyLst></p188:cm>` +
			`<p188:cm id="{D}"><p188:pos x="0" y="0"/></p188:cm></p188:cmLst>`,
	}})
	files["ppt/_rels/presentation.xml.rels"] = strings.Replace(files["ppt/_rels/presentation.xml.rels"], `</Relationships>`,
		`<Relationship Id="rIdCA" Type="`+relCommentAuthors+`" Target="commentAuthors.xml"/></Relationships>`, 1)
	doc, _, _, err := load(context.Background(), bytes.NewReader(zipFiles(t, files)), testFonts(t), office.Options{Comments: models.CommentsAnnotations})
	if err != nil {
		t.Fatal(err)
	}
	cs := doc.Slides[0].Comments
	if len(cs) != 2 {
		t.Fatalf("%d comments, want the two that were answered", len(cs))
	}
	for i, want := range []struct {
		x     float64
		reply string
	}{{100, "Classic."}, {10, "Modern."}} {
		c := cs[i]
		if c.At.X != want.x || c.Comment.Text != "" || len(c.Comment.Replies) != 1 || c.Comment.Replies[0].Text != want.reply {
			t.Errorf("comment %d at %v: %+v, want no text at %v and the reply %q", i, c.At.X, c.Comment, want.x, want.reply)
		}
	}
}
