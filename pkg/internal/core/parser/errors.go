package parser

import (
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// ErrMalformedPDF marks a document whose structure litho cannot read past.
// The parser returns it, wrapped with the error of the read, when a stream it
// built loads data that runs past the end of the file.
// pkg/internal/core/document re-exports it as document.ErrMalformedPDF, and
// pkg/pdf as pdf.ErrMalformedPDF.
var ErrMalformedPDF = errors.New("not a valid PDF document")

// errUnexpectedKeyword marks a bare keyword token found where an object was
// expected. A space inside a name produces one: `/AASGAA+Arial,Unicode MS`
// lexes as the name `/AASGAA+Arial,Unicode` followed by the keyword `MS`.
// Dictionary parsing recovers by skipping the stray token rather than
// discarding the whole object, matching the leniency of qpdf.
var errUnexpectedKeyword = errors.New("unexpected keyword")

// errUnexpectedDelimiter marks a stray delimiter token found where an object was
// expected. Damaged files carry them: an array closed twice leaves a bare `]`
// among a dictionary's keys, and a dictionary closed with a single `>` leaves
// that. Dictionary parsing skips it exactly as it skips a stray keyword, rather
// than discarding every key the dictionary holds.
var errUnexpectedDelimiter = errors.New("unexpected delimiter")

// errTruncatedToken marks a token the data ends inside, such as a literal
// string whose closing parenthesis never comes. The data ends at the end of the
// file, or at the end of the object when [Parser.WithObjectEnd] bounds it.
var errTruncatedToken = errors.New("data ends inside a token")

// ErrTruncatedInlineImageDict marks an inline image dictionary the data ends
// inside, before the ID keyword that ends it (ISO 32000-1, 8.9.7).
// [Parser.ParseInlineImageHeader] returns it wrapped.
var ErrTruncatedInlineImageDict = errors.New("data ends inside an inline image dictionary")

// errNestingTooDeep marks input whose object nesting passes
// [maxParseNestingDepth]. Refusing the object is the only available answer:
// the recursion is otherwise bounded by the goroutine stack alone, and a stack
// overflow is a fatal runtime error rather than a panic, so the recover
// boundary that every pkg/pdf entry point installs cannot convert it and the
// process dies.
//
// [Parser.ParseObject] returns it wrapped: the arrays and dictionaries it is
// reading fail with it instead of skipping what lies past the depth as damage.
// [Parser.ParseInlineImageHeader] drops the value that passes it, as it drops
// any value that does not read.
var errNestingTooDeep = errors.New("object nesting too deep")

// ErrObjectTooLarge marks an object whose parsed values, with the format
// violations recorded while reading them, would hold more than the bound
// [Parser.WithObjectLimit] set. The parse stops there and returns no part of
// the object: an object cut short would read as whole, the silent wrong answer
// a bound must not give.
//
// A caller can read the object again with a larger bound, or without format
// checking when the violations are what passed it. pkg/internal/core/document
// derives the bound from models.Limits.MaxStreamBytes and re-exports the error
// as document.ErrObjectTooLarge, and pkg/pdf as pdf.ErrObjectTooLarge.
var ErrObjectTooLarge = limits.ErrObjectTooLarge

// ErrHexStringOddDigits marks a format violation recorded under
// [Parser.WithFormatChecking] for a hexadecimal string with an odd number of
// non-white-space characters (ISO 19005-2, 6.1.6 t1). The parser still reads
// the value, assuming a missing final digit is 0 (ISO 32000-1, 7.3.4.3).
var ErrHexStringOddDigits = errors.New("hex string has odd number of digits")

// ErrHexStringInvalidChar marks a format violation recorded under
// [Parser.WithFormatChecking] for a hexadecimal string holding a character
// that is neither a hexadecimal digit nor white space (ISO 19005-2, 6.1.6
// t2). The parser drops the character when it reads the value.
var ErrHexStringInvalidChar = errors.New("hex string contains invalid character")

// ErrStreamFormat is the class of the stream format violations recorded under
// [Parser.WithFormatChecking]: [ErrStreamLengthMismatch],
// [ErrStreamKeywordEOL] and [ErrStreamMissingLength] each match it under
// [errors.Is]. ISO 32000-1, 7.3.8 states the stream syntax they check.
var ErrStreamFormat = errors.New("stream format violation")

// ErrStreamLengthMismatch marks a format violation recorded under
// [Parser.WithFormatChecking] for a stream whose /Length disagrees with the
// bytes before endstream (ISO 32000-1, 7.3.8.2; ISO 19005-2, 6.1.7.1 t1). The
// parser checks only a positive /Length written as a direct object: it records
// nothing for an indirect one or for a /Length of 0.
var ErrStreamLengthMismatch = fmt.Errorf("%w: /Length does not match the stream data", ErrStreamFormat)

// ErrStreamKeywordEOL marks a format violation recorded under
// [Parser.WithFormatChecking] for a stream keyword not followed by CR+LF or LF
// (ISO 32000-1, 7.3.8.1; ISO 19005-2, 6.1.7.1 t2).
var ErrStreamKeywordEOL = fmt.Errorf("%w: stream keyword not followed by CR+LF or LF", ErrStreamFormat)

// ErrStreamMissingLength marks a format violation recorded under
// [Parser.WithFormatChecking] for a stream dictionary with no /Length, an
// entry ISO 32000-1, 7.3.8.2, Table 5 requires.
var ErrStreamMissingLength = fmt.Errorf("%w: stream dictionary has no /Length", ErrStreamFormat)

// ErrNumberExponent marks a format violation recorded under
// [Parser.WithFormatChecking] for a number written with an exponent, which
// the syntax of ISO 32000-1, 7.3.3 does not provide. [Parser.ParseObject]
// reads such a number with a decimal point, such as "1.5e2", as the real it
// spells. It fails on one without, such as "1e2", and records the violation all
// the same.
var ErrNumberExponent = errors.New("number uses scientific notation")
