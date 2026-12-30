// Package officeface holds what Microsoft Office reads from the faces it
// prints a family with, where the faces litho draws the family in record
// otherwise or not at all: the share of a line above the baseline and the
// ascent PowerPoint sets a line by ([LineShares], [Ascent]), the single
// underline Word, PowerPoint and Excel draw ([Underline]) and the strikeout
// Word draws ([Strike]). It also names the family Windows draws in place of
// a PostScript one ([Substitute]) and the free family that stands in for one
// of Office's that no free face has the widths of ([StandIn]), and holds the
// digit widths and the line of Office's face ([StandInDigit],
// [StandInLine]). The families are matched without regard to case. A family
// without an entry keeps its face's own metrics. The package has no state
// and is safe for concurrent use.
package officeface
