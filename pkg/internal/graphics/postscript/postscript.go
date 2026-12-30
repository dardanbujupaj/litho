package postscript

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/detmath"
)

// maxStackDepth is the operand stack bound. ISO 32000-1, 7.10.5.1: an
// implementation "shall provide a stack with room for at least 100 entries.
// No implementation shall be required to provide a larger stack, and it shall
// be an error to overflow the stack." Without it, a few hundred bytes of
// `n copy` steps double the stack each time and exhaust memory.
const maxStackDepth = 100

// maxBlockDepth caps how deeply { } blocks may nest. It is an anti-DoS guard,
// not spec-mandated: 7.10.5 sets no nesting limit, but the parser and the
// if/ifelse executor recurse once per level, and a Go stack overflow is a
// fatal error no recover can catch. Real programs nest a few if/ifelse levels,
// so 100 leaves ample headroom while bounding the recursion.
const maxBlockDepth = 100

// token represents a parsed element in a Type 4 PostScript program.
type token struct {
	op    opcode
	value string  // operator name, for its errors
	num   float64 // parsed value when op == opNumber
	block []token // populated when op == opBlock
}

// opcode is what a token does. [Compile] resolves operator names, so that
// running a program, once per sample or colour, compares no strings.
type opcode uint8

const (
	opUnknown opcode = iota // an unrecognized name, which fails when executed
	opNumber
	opBlock // { ... }

	opIf
	opIfElse
	opAdd
	opSub
	opMul
	opDiv
	opIdiv
	opMod
	opNeg
	opAbs
	opCeiling
	opFloor
	opRound
	opTruncate
	opSqrt
	opSin
	opCos
	opAtan
	opExp
	opLn
	opLog
	opCvi
	opCvr
	opDup
	opExch
	opPop
	opCopy
	opIndex
	opRoll
	opEq
	opNe
	opGt
	opGe
	opLt
	opLe
	opAnd
	opOr
	opXor
	opNot
	opBitshift
	opTrue
	opFalse
)

// operators holds the operator names of ISO 32000-1, 7.10.5, Table 42.
var operators = map[string]opcode{
	"if": opIf, "ifelse": opIfElse,
	"add": opAdd, "sub": opSub, "mul": opMul, "div": opDiv, "idiv": opIdiv, "mod": opMod,
	"neg": opNeg, "abs": opAbs, "ceiling": opCeiling, "floor": opFloor, "round": opRound,
	"truncate": opTruncate, "sqrt": opSqrt, "sin": opSin, "cos": opCos, "atan": opAtan,
	"exp": opExp, "ln": opLn, "log": opLog, "cvi": opCvi, "cvr": opCvr,
	"dup": opDup, "exch": opExch, "pop": opPop, "copy": opCopy, "index": opIndex, "roll": opRoll,
	"eq": opEq, "ne": opNe, "gt": opGt, "ge": opGe, "lt": opLt, "le": opLe,
	"and": opAnd, "or": opOr, "xor": opXor, "not": opNot, "bitshift": opBitshift,
	"true": opTrue, "false": opFalse,
}

// Program is a compiled Type 4 PostScript calculator program.
//
// Concurrency: a Program is immutable once [Compile] returns, so concurrent
// [Program.Execute] calls are safe.
type Program struct {
	tokens []token
}

// Compile parses a Type 4 program once, so a caller evaluating it many times
// (a tint transform builds a lookup table from hundreds of samples) pays the
// parse once.
//
// An unbalanced brace returns [ErrSyntax], and blocks nested more than 100
// deep inside the outermost braces return [ErrBlockTooDeep]. An unknown
// operator fails when executed, not here.
func Compile(program []byte) (*Program, error) {
	tokens, err := tokenize(string(program))
	if err != nil {
		return nil, err
	}
	return &Program{tokens: tokens}, nil
}

// tokenBytes is what a [token] takes on a 64-bit platform.
const tokenBytes = 56

// Size returns about how many bytes p holds, the same on every platform.
func (p *Program) Size() int64 { return tokensSize(p.tokens) }

// tokensSize returns what [Program.Size] counts for tokens and their blocks.
func tokensSize(tokens []token) int64 {
	n := int64(len(tokens)) * tokenBytes
	for i := range tokens {
		n += int64(len(tokens[i].value)) + tokensSize(tokens[i].block)
	}
	return n
}

// Execute evaluates the program on a stack holding inputs, the last one on
// top, and returns what the program leaves there, bottom first. inputs stays
// unchanged, and the returned slice belongs to the caller.
//
// The stack holds 100 entries: more inputs, or a program that grows past it,
// return [ErrStackOverflow]. The other errors are [ErrStackUnderflow],
// [ErrDivisionByZero], [ErrUnknownOperator], and [ErrSyntax] for an if or
// ifelse missing a block.
func (p *Program) Execute(inputs []float64) ([]float64, error) {
	if len(inputs) > maxStackDepth {
		return nil, fmt.Errorf("%w: %d inputs exceed %d entries", ErrStackOverflow, len(inputs), maxStackDepth)
	}

	// Most programs stay within scratch, so the result, sized to what they
	// leave, is their only allocation.
	var scratch [16]float64
	stack, err := execTokens(p.tokens, append(scratch[:0], inputs...))
	if err != nil {
		return nil, err
	}

	out := make([]float64, len(stack))
	copy(out, stack)
	return out, nil
}

// Execute compiles and evaluates a Type 4 PostScript calculator function in
// one call, with the results and errors of [Compile] and [Program.Execute]. A
// caller evaluating the same program repeatedly should [Compile] it once
// instead.
func Execute(inputs []float64, program []byte) ([]float64, error) {
	p, err := Compile(program)
	if err != nil {
		return nil, err
	}
	return p.Execute(inputs)
}

// tokenize parses a PostScript Type 4 program into a token list. It strips the
// outermost { } braces the spec requires, when present.
func tokenize(src string) ([]token, error) {
	src = strings.TrimSpace(src)
	if len(src) >= 2 && src[0] == '{' && src[len(src)-1] == '}' {
		src = src[1 : len(src)-1]
	}
	tokens, _, err := parseTokens(src, 0)
	return tokens, err
}

// parseTokens reads tokens from s. At depth 0 it reads the whole program;
// inside a block it stops at the matching '}'. It returns the tokens and the
// remaining unconsumed string.
func parseTokens(s string, depth int) ([]token, string, error) {
	var tokens []token
	for {
		s = strings.TrimLeft(s, " \t\n\r")
		if len(s) == 0 {
			if depth > 0 {
				return nil, "", fmt.Errorf("%w: unterminated block", ErrSyntax)
			}
			return tokens, "", nil
		}

		ch := s[0]

		if ch == '}' {
			if depth == 0 {
				return nil, "", fmt.Errorf("%w: unexpected '}'", ErrSyntax)
			}
			return tokens, s[1:], nil
		}

		if ch == '{' {
			if depth >= maxBlockDepth {
				return nil, "", fmt.Errorf("%w: more than %d levels", ErrBlockTooDeep, maxBlockDepth)
			}
			inner, rest, err := parseTokens(s[1:], depth+1)
			if err != nil {
				return nil, "", err
			}
			tokens = append(tokens, token{op: opBlock, block: inner})
			s = rest
			continue
		}

		end := 0
		for end < len(s) && s[end] != ' ' && s[end] != '\t' && s[end] != '\n' && s[end] != '\r' && s[end] != '{' && s[end] != '}' {
			end++
		}
		word := s[:end]
		s = s[end:]

		tok := token{op: operators[word], value: word}
		if tok.op == opUnknown {
			if v, err := strconv.ParseFloat(word, 64); err == nil {
				tok = token{op: opNumber, num: v}
			}
		}
		tokens = append(tokens, tok)
	}
}

// execOp dispatches a single operator.
//
// # Corpus evidence
//
//   - pdfjs colorspace_atan.pdf: its tint transform compares the atan angle
//     back to its input, and half the image came out wrong while atan
//     answered from -180 to 180.
func execOp(tok *token, stack []float64) ([]float64, error) {
	op := tok.value
	switch tok.op { //nolint:exhaustive // execTokens runs numbers, blocks and control flow.
	case opAdd:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, a+b)

	case opSub:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, a-b)

	case opMul:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, a*b)

	case opDiv:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		if b == 0 {
			return nil, fmt.Errorf("op %q: %w", op, ErrDivisionByZero)
		}
		stack = append(stack, a/b)

	case opIdiv:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		// Test the truncated divisor: 0.5 is not zero, but truncates to it.
		divisor := int64(b)
		if divisor == 0 {
			return nil, fmt.Errorf("op %q: %w", op, ErrDivisionByZero)
		}
		stack = append(stack, float64(int64(a)/divisor))

	case opMod:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		// Test the truncated divisor: 0.5 is not zero, but truncates to it.
		divisor := int64(b)
		if divisor == 0 {
			return nil, fmt.Errorf("op %q: %w", op, ErrDivisionByZero)
		}
		stack = append(stack, float64(int64(a)%divisor))

	case opNeg:
		a, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, -a)

	case opAbs:
		a, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, math.Abs(a))

	case opCeiling:
		a, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, math.Ceil(a))

	case opFloor:
		a, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, math.Floor(a))

	case opRound:
		a, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, math.Round(a))

	case opTruncate:
		a, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, math.Trunc(a))

	case opSqrt:
		a, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, math.Sqrt(a))

	case opSin:
		a, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, detmath.Sin(a*math.Pi/180))

	case opCos:
		a, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, detmath.Cos(a*math.Pi/180))

	case opAtan:
		num, den, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		// ISO 32000-1, 7.10.5 takes the operator from the PostScript Language
		// Reference, whose atan answers in degrees from 0 to 360; math.Atan2
		// answers from -180 to 180, so a tint transform that compares the
		// angle back to its input gets half the image wrong.
		angle := detmath.Atan2(num, den) * 180 / math.Pi
		if angle < 0 {
			angle += 360
		}
		stack = append(stack, angle)

	case opExp:
		base, exponent, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, detmath.Pow(base, exponent))

	case opLn:
		a, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, detmath.Log(a))

	case opLog:
		a, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, detmath.Log10(a))

	case opCvi:
		a, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, float64(int64(a)))

	case opCvr:
		// In Type 4, cvr is a no-op since the stack is all floats.
		if len(stack) < 1 {
			return nil, fmt.Errorf("op %q: %w", op, ErrStackUnderflow)
		}

	case opDup:
		if len(stack) < 1 {
			return nil, fmt.Errorf("op %q: %w", op, ErrStackUnderflow)
		}
		stack = append(stack, stack[len(stack)-1])

	case opExch:
		n := len(stack)
		if n < 2 {
			return nil, fmt.Errorf("op %q: %w", op, ErrStackUnderflow)
		}
		stack[n-1], stack[n-2] = stack[n-2], stack[n-1]

	case opPop:
		if len(stack) < 1 {
			return nil, fmt.Errorf("op %q: %w", op, ErrStackUnderflow)
		}
		stack = stack[:len(stack)-1]

	case opCopy:
		count, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		// Compare as a float before converting: a negative count would slice
		// past the end, and int() of NaN or a huge value is not a usable
		// count.
		if math.IsNaN(count) || count < 0 || count > float64(len(stack)) {
			return nil, fmt.Errorf("op %q: %w", op, ErrStackUnderflow)
		}
		n := int(count)
		stack = append(stack, stack[len(stack)-n:]...)

	case opIndex:
		idx, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		i := int(idx)
		if i < 0 || len(stack) <= i {
			return nil, fmt.Errorf("op %q: %w", op, ErrStackUnderflow)
		}
		stack = append(stack, stack[len(stack)-1-i])

	case opRoll:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		n := int(a)
		j := int(b)
		sLen := len(stack)
		if n < 0 || sLen < n {
			return nil, fmt.Errorf("op %q: %w", op, ErrStackUnderflow)
		}
		if n == 0 {
			break
		}
		j %= n
		if j < 0 {
			j += n
		}
		if j == 0 {
			break
		}
		// Three reversals move the top j entries under the other n-j
		// without a second buffer.
		sub := stack[sLen-n:]
		slices.Reverse(sub)
		slices.Reverse(sub[:j])
		slices.Reverse(sub[j:])

	case opEq:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, boolToFloat(a == b))

	case opNe:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, boolToFloat(a != b))

	case opGt:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, boolToFloat(a > b))

	case opGe:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, boolToFloat(a >= b))

	case opLt:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, boolToFloat(a < b))

	case opLe:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, boolToFloat(a <= b))

	case opAnd:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, float64(int64(a)&int64(b)))

	case opOr:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, float64(int64(a)|int64(b)))

	case opXor:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		stack = append(stack, float64(int64(a)^int64(b)))

	case opNot:
		a, rest, err := pop1(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		if a == 0 {
			stack = append(stack, 1.0)
		} else {
			stack = append(stack, 0.0)
		}

	case opBitshift:
		a, b, rest, err := pop2(stack)
		if err != nil {
			return nil, fmt.Errorf("op %q: %w", op, err)
		}
		stack = rest
		val := int64(a)
		shift := int64(b)
		// A shift of 64 bits or more clears val left and fills it with its
		// sign right; capping the count first keeps it within a 32-bit uint
		// and -shift from overflowing.
		if shift >= 0 {
			stack = append(stack, float64(val<<uint(min(shift, 64)))) //nolint:gosec // fits uint: at most 64.
		} else {
			stack = append(stack, float64(val>>uint(-max(shift, -64)))) //nolint:gosec // fits uint: at most 64.
		}

	case opTrue:
		stack = append(stack, 1.0)

	case opFalse:
		stack = append(stack, 0.0)

	default:
		return nil, fmt.Errorf("%w: %s", ErrUnknownOperator, op)
	}

	return stack, nil
}

// execTokens evaluates a token sequence, handling blocks and control flow.
func execTokens(tokens []token, stack []float64) ([]float64, error) {
	// The two blocks an ifelse takes wait here without allocating.
	var pending [2][]token
	blocks := pending[:0]

	for i := range tokens {
		tok := &tokens[i]
		switch tok.op { //nolint:exhaustive // execOp runs every other operator.
		case opNumber:
			stack = append(stack, tok.num)

		case opBlock:
			blocks = append(blocks, tok.block)

		case opIf:
			if len(blocks) < 1 {
				return nil, fmt.Errorf("%w: 'if' requires a code block", ErrSyntax)
			}
			body := blocks[len(blocks)-1]
			blocks = blocks[:len(blocks)-1]

			cond, rest, err := pop1(stack)
			if err != nil {
				return nil, fmt.Errorf("popping condition for 'if': %w", err)
			}
			stack = rest
			if cond != 0 {
				if stack, err = execTokens(body, stack); err != nil {
					return nil, fmt.Errorf("executing 'if' body: %w", err)
				}
			}

		case opIfElse:
			if len(blocks) < 2 {
				return nil, fmt.Errorf("%w: 'ifelse' requires two code blocks", ErrSyntax)
			}
			falseBody := blocks[len(blocks)-1]
			trueBody := blocks[len(blocks)-2]
			blocks = blocks[:len(blocks)-2]

			cond, rest, err := pop1(stack)
			if err != nil {
				return nil, fmt.Errorf("popping condition for 'ifelse': %w", err)
			}
			stack = rest
			if cond != 0 {
				if stack, err = execTokens(trueBody, stack); err != nil {
					return nil, fmt.Errorf("executing 'ifelse' true branch: %w", err)
				}
			} else {
				if stack, err = execTokens(falseBody, stack); err != nil {
					return nil, fmt.Errorf("executing 'ifelse' false branch: %w", err)
				}
			}

		default:
			var err error
			if stack, err = execOp(tok, stack); err != nil {
				return nil, err
			}
		}

		// Checking after every token is enough to bound memory: the stack
		// holds at most maxStackDepth entries going into any operator, and
		// no single operator more than doubles it.
		if len(stack) > maxStackDepth {
			return nil, fmt.Errorf("%w: more than %d entries", ErrStackOverflow, maxStackDepth)
		}
	}

	return stack, nil
}

// pop1 returns the top of stack and what remains under it.
func pop1(stack []float64) (float64, []float64, error) {
	n := len(stack)
	if n < 1 {
		return 0, nil, ErrStackUnderflow
	}
	return stack[n-1], stack[:n-1], nil
}

// pop2 returns the two top entries of stack, the top one second, and what
// remains under them.
func pop2(stack []float64) (float64, float64, []float64, error) {
	n := len(stack)
	if n < 2 {
		return 0, 0, nil, ErrStackUnderflow
	}
	return stack[n-2], stack[n-1], stack[:n-2], nil
}

func boolToFloat(b bool) float64 {
	if b {
		return 1.0
	}
	return 0.0
}
