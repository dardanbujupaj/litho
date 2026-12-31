package document

import (
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/core/parser"
	"github.com/gotenberg/litho/pkg/internal/panicerr"
)

// Sentinel errors for distinct document-level failure states.
var (
	// ErrMissingHeader indicates a file with no %PDF- header (ISO 32000-1,
	// 7.5.2) in its first [headerScanLimit] bytes. A file that states no
	// header at all is read all the same when it ends with a startxref offset.
	ErrMissingHeader = errors.New("not a valid PDF document (missing %PDF- header)")

	// ErrMalformedPDF indicates a document whose structure litho cannot read
	// past: no catalog to reach from the trailer (ISO 32000-1, 7.5.5 and
	// 7.7.2), or no page tree to reach from the catalog (7.7.3), after every
	// recovery litho attempts. A file cut short reads this way once the
	// objects it lost are the ones the structure starts from.
	//
	// It also marks a damaged part of a document that opens:
	// [Document.Resolve] wraps it for an uncompressed object that does not
	// parse (7.3.10), and so does loading a stream whose data runs past the
	// end of the file. Packages above the document wrap it for a structure
	// they cannot read, such as a /Contents element that is not a stream.
	// pkg/pdf re-exports it as pdf.ErrMalformedPDF.
	ErrMalformedPDF = parser.ErrMalformedPDF

	// ErrObjectTooLarge indicates an object whose parse would hold more than
	// [limits.MaxObjectBytes]: resolving it fails with an error that wraps it,
	// and ErrMalformedPDF too when the object is not stored in an object
	// stream. pkg/pdf re-exports it as pdf.ErrObjectTooLarge.
	ErrObjectTooLarge = parser.ErrObjectTooLarge

	// ErrDamagedXRef indicates a file whose cross-reference table cannot be
	// located or parsed, and that a rebuild from a raw scan of the file does
	// not recover either.
	ErrDamagedXRef = errors.New("damaged or missing cross-reference table")

	// ErrCircularRef indicates an object stream that holds itself, directly or
	// through others, so that reading it leads back to the object being
	// resolved.
	ErrCircularRef = errors.New("circular reference detected")

	// ErrObjectNotFound indicates a reference to an object the cross-reference
	// index does not hold, even after a raw scan of the file added the objects
	// the table lacks, or that the table leaves out under
	// [OpenedObjectsOnly].
	ErrObjectNotFound = errors.New("object not found in xref")

	// ErrNoRevision indicates an offset at which [Document.Revision] finds no
	// revision (ISO 32000-1, 7.5.6): one outside the file, or one whose bytes
	// read only through a rebuild of the index from a raw scan. Bytes that not
	// even a rebuild reads report the error of [NewDocument] instead.
	ErrNoRevision = errors.New("no revision ends at this offset")

	// ErrInternalPanic is the sentinel a recovered panic wraps. The public API
	// boundary returns it, and so does a worker goroutine that recovers its own
	// panic, since the boundary's recover runs on the calling goroutine and
	// never sees one raised on another. pkg/pdf re-exports it as
	// pdf.ErrInternalPanic. It is [panicerr.ErrInternalPanic], which the
	// codecs below the document wrap from their own workers.
	ErrInternalPanic = panicerr.ErrInternalPanic
)

// Sentinel classes of the raw-byte format violations the document's checks
// report. Each violation reads its own message and matches its class under
// [errors.Is].
var (
	// ErrObjectHeaderFormat marks a format violation in the white space and
	// EOL markers around an indirect object's header or its endobj keyword
	// (ISO 32000-1, 7.3.10; ISO 19005-2, 6.1.9 t1).
	ErrObjectHeaderFormat = errors.New("object header format violation")

	// ErrXRefFormat is the class of the cross-reference table format
	// violations: [ErrXRefEOLMarkers] and [ErrXRefSubsectionSpacing] each
	// match it under [errors.Is]. ISO 32000-1, 7.5.4 states the table syntax
	// they check.
	ErrXRefFormat = errors.New("cross-reference table format violation")

	// ErrXRefEOLMarkers marks a cross-reference table whose xref keyword is
	// not followed by a single EOL marker and then the subsection header, the
	// requirement ISO 19005-1, 6.1.4 t2 and ISO 19005-2, 6.1.4 t2 state. Any
	// byte but a digit after the marker breaks it, white space included, and so
	// does a table with no subsection header at all.
	ErrXRefEOLMarkers = fmt.Errorf("%w: EOL markers after the xref keyword", ErrXRefFormat)

	// ErrXRefSubsectionSpacing marks a cross-reference table whose subsection
	// header is not the two numbers separated by a single space. ISO 19005-1,
	// 6.1.4 t1 states the requirement, and later parts dropped it.
	ErrXRefSubsectionSpacing = fmt.Errorf("%w: subsection header spacing", ErrXRefFormat)
)

// ErrPageTreeTooDeep is returned for a document whose page tree nests past
// [MaxPageTreeDepth]. The pages down there are sound, so no walk leaves them
// out.
var ErrPageTreeTooDeep = fmt.Errorf("page tree nested deeper than %d levels", maxPageTreeDepth)

// Why [ResolvePagesPruned] lists a page tree kid, each a reason of
// [prunedKidReasons].
var (
	// errKidNotADictionary marks a page tree kid that resolves to no
	// dictionary: ISO 32000-1, 7.7.3 makes every node of the page tree one.
	errKidNotADictionary = fmt.Errorf("%w: page tree kid is not a dictionary", ErrMalformedPDF)

	// errPageTreeCycle marks a kid that is its own ancestor: ISO 32000-1,
	// 7.7.3.2 makes the page tree a strict tree.
	errPageTreeCycle = errors.New("page tree kid is its own ancestor")

	// errNotAPageTreeNode marks a kid whose /Type gives no name and has the shape
	// of neither a page nor a node of pages, or a node of pages with no /Kids
	// entry (ISO 32000-1, 7.7.3.2, Table 29 and 7.7.3.3, Table 30).
	errNotAPageTreeNode = errors.New("page tree kid is neither a page nor a node of pages")

	// errKidsDoNotRead marks a node of pages whose /Kids does not resolve, or
	// is neither an array, a lone dictionary nor null (ISO 32000-1, 7.7.3.2,
	// Table 29 makes it an array).
	errKidsDoNotRead = errors.New("page tree node's /Kids does not read")
)
