package typeset_test

import (
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestWriteFields_RadioButtonsOfATakenName checks the radio buttons of one
// name stay one group when another field has the name first, and that a button
// whose own name is the one the group was given is not taken for one of them.
func TestWriteFields_RadioButtonsOfATakenName(t *testing.T) {
	t.Parallel()
	page := letter()
	for i, f := range []typeset.Field{
		{Kind: typeset.FieldText, Name: "a", Value: "text"},
		{Kind: typeset.FieldRadio, Name: "a", OnState: "red"},
		{Kind: typeset.FieldRadio, Name: "a", OnState: "blue", Checked: true},
		{Kind: typeset.FieldRadio, Name: "a_2", OnState: "green"},
	} {
		f.Rect = typeset.Rect{X: 72, Y: 72 + 20*float64(i), Width: 12, Height: 12}
		page.Fields = append(page.Fields, f)
	}
	got, err := open(t, write(t, &typeset.Document{Pages: []*typeset.Page{page}})).FormFields(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	states := map[string][]string{}
	for _, f := range got {
		states[f.Name] = f.States
	}
	if len(states) != 3 || !slices.Equal(states["a_2"], []string{"red", "blue"}) || !slices.Equal(states["a_2_2"], []string{"green"}) {
		t.Errorf("fields and their states = %v, want a, a_2 with red and blue, a_2_2 with green", states)
	}
}
