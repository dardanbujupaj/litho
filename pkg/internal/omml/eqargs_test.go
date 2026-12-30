package omml

import "testing"

// TestReadFieldKeepsEveryArgument reads EQ fields that hold more than their
// switch takes: every character a reader would see is drawn.
func TestReadFieldKeepsEveryArgument(t *testing.T) {
	t.Parallel()
	for instr, want := range map[string]string{
		`EQ \f(1,2,3)`:                    "1 2 , 3",
		`EQ \b(a,b)`:                      "( a , b )",
		`EQ \x(a,b)`:                      "a , b",
		`EQ \i\vc\∮(1,2,x)`:               "∮ 1 2 x",
		"EQ\t\\x(a)":                      "a",
		`EQ \o\ac(○,1) \* MERGEFORMAT`:    "○ 1",
		`EQ \x(a) \* MERGEFORMAT \x(b) c`: "a b c",
		`EQ a\d\fo20(b,c)d`:               "a b , c d",
		`EQ a\d()b`:                       "a b",
	} {
		q, err := ReadField(t.Context(), instr, nil, RunStyle{Size: 11})
		if err != nil || q == nil {
			t.Errorf("%s: no equation: %v", instr, err)
			continue
		}
		if got := q.AltText(); got != want {
			t.Errorf("%s reads %q, want %q", instr, got, want)
		}
	}
}

// TestReadField_SpaceIsWhole checks that the space of a \d switch is as wide
// as its \fo option says, however wide.
func TestReadField_SpaceIsWhole(t *testing.T) {
	t.Parallel()
	q, err := ReadField(t.Context(), `EQ a\d\fo1500()b`, nil, RunStyle{Size: 11})
	if err != nil || q == nil {
		t.Fatalf("no equation: %v", err)
	}
	if e := q.root.Children[1]; e.Name != "mspace" || e.Attrs[0].Value != "1500pt" {
		t.Errorf("the switch reads as %+v, want a space of 1500pt", e)
	}
}
