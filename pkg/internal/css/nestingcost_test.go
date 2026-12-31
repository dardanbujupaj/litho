package css

import (
	"context"
	"runtime"
	"strings"
	"testing"
)

// parsedBytes returns how many bytes parsing src allocates.
func parsedBytes(t *testing.T, src string) uint64 {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := Parse(context.Background(), []byte(src), ParseOptions{}); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestNestedRulesCostTheirText bounds what a block of nested rules takes to
// parse: twice the rules take about twice the memory, whether a rule starts as
// a declaration does or not. It is not parallel: it counts what the process
// allocates.
func TestNestedRulesCostTheirText(t *testing.T) { //nolint:paralleltest // see above
	for name, open := range map[string]string{"style rule": "div{", "scope rule": "@scope(div){", "media rule": "div{@media print{"} {
		for _, rule := range []string{"b{color:red}", "b:hover{color:red}", "b:not(i) u{color:red}"} {
			one, two := parsedBytes(t, open+strings.Repeat(rule, 1000)), parsedBytes(t, open+strings.Repeat(rule, 2000))
			if two > one*3 {
				t.Errorf("%s of %s: %d bytes for 1000 rules, %d for 2000", name, rule, one, two)
			}
		}
	}
}

// TestNestedRuleOrDeclaration tells the declarations of a block from its
// nested rules (CSS Syntax 3, 5.4.4 and 5.4.6).
func TestNestedRuleOrDeclaration(t *testing.T) {
	t.Parallel()
	for src, want := range map[string][]itemKind{
		"b{}i{}":                      {itemQualified, itemQualified},
		"b:hover{}i:hover{}":          {itemQualified, itemQualified},
		"b:hover{};color:red":         {itemQualified, itemDeclaration},
		"color:red;b{}":               {itemDeclaration, itemQualified},
		"color:red b{}":               {itemQualified},
		"color:red":                   {itemDeclaration},
		"--x:{a:b};b{}":               {itemDeclaration, itemQualified},
		"--x: {a:b} ":                 {itemDeclaration},
		"--x:{a:b} c;b{}":             {itemDeclaration, itemQualified},
		"--x:{a:b} !important;b{}":    {itemDeclaration, itemQualified},
		"b :hover , i{}color : red":   {itemQualified, itemDeclaration},
		"b;color:red":                 {itemError, itemDeclaration},
		"&:hover{}b:not(i;u){}a:b;":   {itemQualified, itemQualified, itemDeclaration},
		"width:1px;b:hover i{}@x;c:d": {itemDeclaration, itemQualified, itemAtRule, itemDeclaration},
	} {
		list, _ := parseComponentValues(src, nil)
		p := newListParser(list)
		p.nested = true
		var got []itemKind
		p.declarations(func(it item) bool { got = append(got, it.kind); return true })
		if len(got) != len(want) {
			t.Errorf("%s: %v, want %v", src, got, want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s: %v, want %v", src, got, want)
				break
			}
		}
	}
}
