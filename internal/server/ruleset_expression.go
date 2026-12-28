package server

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	defs "planar/internal/definition"
	"planar/internal/dice"
	"planar/internal/rulesource"
)

// The lexer consumes the entire input. Identifiers and field access never
// dispatch to host functions or methods.
var expressionToken = regexp.MustCompile(`^(?:[0-9]+[dD][0-9]+|[0-9]+(?:\.[0-9]+)?|[\pL_][\pL\pN_]*|"(?:\\.|[^"\\\r\n])*"|'(?:\\.|[^'\\\r\n])*'|==|!=|<=|>=|&&|\|\||[,.+*/%()!<>-])`)

type exprNode struct {
	op            string
	offset, depth int
	literal       any
	path          []string
	address       string
	valueType     exprType
	left, right   *exprNode
	args          []*exprNode
}

type exprParser struct {
	source, token   string
	pos, end, nodes int
}

func (p *exprParser) advance() {
	p.pos = p.end
	for p.pos < len(p.source) && strings.ContainsRune(" \r\n\t", rune(p.source[p.pos])) {
		p.pos++
	}
	p.token = expressionToken.FindString(p.source[p.pos:])
	p.end = p.pos + len(p.token)
	if p.token == "" && p.pos < len(p.source) {
		p.token = "<invalid>"
	}
}

var exprPrecedence = map[string]int{
	"||": 1, "or": 1, "nor": 1,
	"xor": 2, "xnor": 2,
	"&&": 3, "and": 3, "nand": 3,
	"==": 4, "!=": 4, "<": 5, ">": 5, "<=": 5, ">=": 5,
	"+": 6, "-": 6, "*": 7, "/": 7, "%": 7,
}

// Only these built-ins may be called; fixed arities bound the argument list.
func exprFunctionArity(name string) int {
	switch name {
	case "floor", "ceil", "round", "abs", "sqrt", "dice":
		return 1
	case "min", "max", "pow", "mod", "keep_die":
		return 2
	case "clamp", "if":
		return 3
	default:
		return 0
	}
}

func parseExpression(source string) (*exprNode, error) {
	if len(source) > defs.MaxExpressionBytes || !utf8.ValidString(source) {
		return nil, fmt.Errorf("invalid expression length or encoding")
	}
	p := exprParser{source: source}
	p.advance()
	node, err := p.parse(1, 1)
	if err == nil && p.token != "" {
		err = fmt.Errorf("byte %d: unexpected %q", p.pos, p.token)
	}
	return node, err
}

func (p *exprParser) parse(minPrec, depth int) (*exprNode, error) {
	if depth > defs.MaxExpressionDepth {
		return nil, fmt.Errorf("byte %d: expression nesting limit", p.pos)
	}
	t := p.token
	lower := strings.ToLower(t)
	start := p.pos
	n := &exprNode{offset: start, depth: 1}
	if t == "" || t == "<invalid>" {
		return nil, fmt.Errorf("byte %d: expected expression", p.pos)
	}
	p.advance()
	var err error
	switch {
	case t == "(":
		n, err = p.parse(1, depth+1)
		if err == nil {
			err = p.closeParen()
		}
	case t == "!" || lower == "not" || t == "-" || t == "+":
		n.op = "unary" + lower
		// Parse a signed literal as a unit so MinInt64 is representable.
		if t == "-" && p.token != "" && p.token[0] >= '0' && p.token[0] <= '9' && !strings.ContainsAny(p.token, "dD") {
			n.op = "literal"
			n.literal, err = parseExprNumber("-" + p.token)
			p.advance()
		} else {
			precedence := 8
			if lower == "not" {
				precedence = exprPrecedence["=="]
			}
			n.left, err = p.parse(precedence, depth+1)
		}
	case t[0] >= '0' && t[0] <= '9':
		n.op = "literal"
		if strings.ContainsAny(t, "dD") {
			n.op = "throw"
			n.literal, err = parseExprDice(t)
		} else {
			n.literal, err = parseExprNumber(t)
		}
	case t[0] == '"' || t[0] == '\'':
		n.op = "literal"
		n.literal, err = exprString(t)
	case lower == "true" || lower == "false":
		n.op = "literal"
		n.literal = lower == "true"
	case isExprName(t):
		if p.token == "(" {
			arity := exprFunctionArity(lower)
			if arity == 0 {
				return nil, fmt.Errorf("byte %d: unknown function %q", n.offset, t)
			}
			n.op = lower
			p.advance()
			for i := 0; i < arity; i++ {
				if i > 0 {
					if p.token != "," {
						return nil, fmt.Errorf("byte %d: %s requires %d arguments", n.offset, t, arity)
					}
					p.advance()
				}
				if p.token == ")" || p.token == "" {
					return nil, fmt.Errorf("byte %d: %s requires %d arguments", n.offset, t, arity)
				}
				arg, e := p.parse(1, depth+1)
				if e != nil {
					return nil, e
				}
				n.args = append(n.args, arg)
			}
			if p.token == "," {
				return nil, fmt.Errorf("byte %d: %s requires %d arguments", n.offset, t, arity)
			}
			err = p.closeParen()
		} else {
			n.op = "read"
			n.path = []string{t}
			for p.token == "." {
				p.advance()
				key := p.token
				if key != "" && (key[0] == '"' || key[0] == '\'') {
					key, err = exprString(key)
					if err != nil {
						break
					}
				} else if !isExprName(key) {
					return nil, fmt.Errorf("byte %d: expected field name", p.pos)
				}
				n.path = append(n.path, key)
				p.advance()
			}
			n.address = rulesource.Path(n.path)
		}
	default:
		return nil, fmt.Errorf("byte %d: unexpected %q", n.offset, t)
	}
	if err != nil {
		return nil, fmt.Errorf("byte %d: %w", start, err)
	}
	if t != "(" {
		if err = p.count(n); err != nil {
			return nil, err
		}
	}
	for exprPrecedence[strings.ToLower(p.token)] >= minPrec {
		op := strings.ToLower(p.token)
		pos, prec := p.pos, exprPrecedence[op]
		p.advance()
		right, err := p.parse(prec+1, depth+1)
		if err != nil {
			return nil, err
		}
		n = &exprNode{op: op, offset: pos, left: n, right: right}
		if err = p.count(n); err != nil {
			return nil, err
		}
	}
	return n, nil
}

func (p *exprParser) count(n *exprNode) error {
	n.depth = 1
	if n.left != nil {
		n.depth = n.left.depth + 1
	}
	if n.right != nil {
		n.depth = max(n.depth, n.right.depth+1)
	}
	for _, arg := range n.args {
		n.depth = max(n.depth, arg.depth+1)
	}
	p.nodes++
	if p.nodes > defs.MaxExpressionNodes || n.depth > defs.MaxExpressionDepth {
		return fmt.Errorf("byte %d: expression complexity limit", n.offset)
	}
	return nil
}

func (p *exprParser) closeParen() error {
	if p.token != ")" {
		return fmt.Errorf("byte %d: expected closing parenthesis", p.pos)
	}
	p.advance()
	return nil
}

// Decimal literals use the same bounded exact arithmetic as division. Keep
// integer literals subject to the existing signed 64-bit limit.
func parseExprNumber(s string) (any, error) {
	if !strings.Contains(s, ".") {
		return strconv.ParseInt(s, 10, 64)
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, fmt.Errorf("invalid decimal literal")
	}
	if _, err := checkedRat(r); err != nil {
		return nil, err
	}
	return r, nil
}

func isExprName(t string) bool {
	return t != "" && (t[0] == '_' || t[0] >= 'a' && t[0] <= 'z' || t[0] >= 'A' && t[0] <= 'Z' || t[0] >= 128)
}

func exprString(t string) (string, error) {
	quote := t[0]
	body := t[1 : len(t)-1]
	var out strings.Builder
	for body != "" {
		ch, _, rest, err := strconv.UnquoteChar(body, quote)
		if err != nil {
			return "", err
		}
		out.WriteRune(ch)
		body = rest
	}
	return out.String(), nil
}

type exprDice struct{ count, sides int }

func parseExprDice(s string) (exprDice, error) {
	if len(s) > 20 {
		return exprDice{}, fmt.Errorf("invalid dice notation")
	}
	i := strings.IndexAny(s, "dD")
	if i < 1 || i == len(s)-1 {
		return exprDice{}, fmt.Errorf("expected NdM")
	}
	for j, c := range s {
		if j != i && (c < '0' || c > '9') {
			return exprDice{}, fmt.Errorf("expected NdM")
		}
	}
	count, e := strconv.Atoi(s[:i])
	sides, e2 := strconv.Atoi(s[i+1:])
	if e != nil || e2 != nil || count < 1 || count > defs.MaxDicePerRoll || sides < 1 || sides > defs.MaxExpressionSides {
		return exprDice{}, fmt.Errorf("dice exceed limits")
	}
	return exprDice{count, sides}, nil
}

type exprType string

const (
	exprDynamic exprType = "contextual scalar"
	exprNumber  exprType = "number"
	exprBool    exprType = "boolean"
	exprText    exprType = "string"
)

func exprFits(actual, want exprType) bool {
	return actual == want || actual == exprDynamic || want == exprDynamic
}

func exprSignature(op string) (input, output exprType) {
	switch op {
	case "unary!", "unarynot", "and", "&&", "or", "||", "xor", "xnor", "nand", "nor":
		return exprBool, exprBool
	case "==", "!=":
		return exprDynamic, exprBool
	case "<", "<=", ">", ">=":
		return exprNumber, exprBool
	case "dice":
		return exprText, exprNumber
	default:
		return exprNumber, exprNumber
	}
}

func literalType(v any) exprType {
	switch v.(type) {
	case string:
		return exprText
	case bool:
		return exprBool
	default:
		return exprNumber
	}
}

type Expression struct {
	root                           *exprNode
	traceName, traceFormula        string
	Type                           exprType
	Dependencies                   []string
	UsesRandom, UsesOptionalTarget bool
	integer                        bool
	matchTarget                    bool
}

type exprResolver func([]string) (exprType, error)

func (n *exprNode) recordValueType(typ exprType) {
	if n.valueType == "" {
		n.valueType = typ
	} else if n.valueType != typ {
		n.valueType = exprDynamic
	}
}

func checkExpression(root *exprNode, resolve exprResolver, random bool) (*Expression, error) {
	program := &Expression{root: root}
	seen := map[string]bool{}
	var check func(*exprNode) (exprType, error)
	check = func(n *exprNode) (exprType, error) {
		switch n.op {
		case "literal":
			return literalType(n.literal), nil
		case "read":
			typ, err := resolve(n.path)
			if err != nil {
				return "", fmt.Errorf("byte %d: %w", n.offset, err)
			}
			n.recordValueType(typ)
			if !seen[n.address] {
				program.Dependencies = append(program.Dependencies, n.address)
				seen[n.address] = true
			}
			return typ, nil
		case "throw", "dice":
			if !random {
				return "", fmt.Errorf("byte %d: random expression in deterministic context", n.offset)
			}
			program.UsesRandom = true
			if n.op == "throw" {
				return exprNumber, nil
			}
			if n.args[0].op == "literal" {
				if s, ok := n.args[0].literal.(string); ok {
					d, err := parseExprDice(s)
					if err != nil {
						return "", err
					}
					n.op = "throw"
					n.literal = d
					n.args = nil
					return exprNumber, nil
				}
			}
		case "keep_die":
			die := n.args[0]
			if die.op != "throw" || die.literal.(exprDice).count != 1 || additiveDie(n.args[1], 1) != 0 {
				return "", fmt.Errorf("byte %d: keep_die requires one literal die and a deterministic selection", n.offset)
			}
		}
		if len(n.args) != 0 {
			if n.op == "if" {
				condition, err := check(n.args[0])
				if err != nil {
					return "", err
				}
				if !exprFits(condition, exprBool) {
					return "", fmt.Errorf("byte %d: if requires a boolean condition, got %s", n.offset, condition)
				}
				yes, err := check(n.args[1])
				if err != nil {
					return "", err
				}
				no, err := check(n.args[2])
				if err != nil {
					return "", err
				}
				if !exprFits(yes, no) {
					return "", fmt.Errorf("byte %d: if branches have incompatible types: %s, %s", n.offset, yes, no)
				}
				// A concrete branch constrains a contextual branch. For effects
				// compiled against multiple target types the node retains the
				// union; the destination still checks its own type at runtime.
				typ := yes
				if typ == exprDynamic {
					typ = no
				}
				n.recordValueType(typ)
				return typ, nil
			}
			input, output := exprSignature(n.op)
			for i, arg := range n.args {
				typ, err := check(arg)
				if err != nil {
					return "", err
				}
				if !exprFits(typ, input) {
					return "", fmt.Errorf("byte %d: %s argument %d requires %s, got %s", n.offset, n.op, i+1, input, typ)
				}
			}
			return output, nil
		}
		input, output := exprSignature(n.op)
		left, err := check(n.left)
		if err != nil {
			return "", err
		}
		if !exprFits(left, input) {
			return "", fmt.Errorf("byte %d: %s requires %s, got %s", n.offset, n.op, input, left)
		}
		if n.right != nil {
			right, err := check(n.right)
			if err != nil {
				return "", err
			}
			if !exprFits(right, input) || (input == exprDynamic && !exprFits(left, right)) {
				return "", fmt.Errorf("byte %d: incompatible %s operands: %s, %s", n.offset, n.op, left, right)
			}
		}
		return output, nil
	}
	typ, err := check(root)
	program.Type = typ
	return program, err
}

// Values are immutable scalars. Division uses a bounded exact rational until
// floor or an integer-valued destination consumes the result.
type exprValue struct {
	typ  exprType
	num  *big.Rat
	text string
	flag bool
}

func exprInteger(i int64) exprValue { return exprValue{typ: exprNumber, num: big.NewRat(i, 1)} }

func exprBoolean(b bool) exprValue { return exprValue{typ: exprBool, flag: b} }

func exprScalar(raw any) (exprValue, error) {
	switch v := raw.(type) {
	case *big.Rat:
		return checkedRat(v)
	case defs.StatValue:
		return exprScalar(v.Interface())
	case int64:
		return exprInteger(v), nil
	case float64:
		r, ok := new(big.Rat).SetString(strconv.FormatFloat(v, 'g', -1, 64))
		if !ok {
			return exprValue{}, fmt.Errorf("non-finite number")
		}
		return checkedRat(r)
	case string:
		if len(v) <= defs.MaxDefinitionDocumentBytes {
			return exprValue{typ: exprText, text: v}, nil
		}
	case bool:
		return exprBoolean(v), nil
	}
	return exprValue{}, fmt.Errorf("expected integer, string or boolean, got %T", raw)
}

// One frame belongs to one invocation with stable actor/source/target bindings.
// Results and failures are memoized, including a failed or successful roll.
type ExpressionFrame struct {
	targetNeighbor     func() bool
	readStat           func(string) (any, error)
	valueAddress       string
	intermediate       *exprValue
	modifyRoll         func(exprValue) (exprValue, error)
	observeRead        func(string, exprValue)
	traceEffect        func(*activeDefinition, EffectGrant, exprValue, exprValue)
	traceSkip          func(*activeDefinition, string)
	effectOverrides    map[string]map[string]int64
	faceCapture        *actionFaceCapture
	diceTrace          *[]dice.DiceGroup
	observeStep        func(ActionTraceStep)
	activeStep         *ActionTraceStep
	Bindings           map[string]any
	RNG                dice.DiceRNG
	Locals             map[string]*Expression
	cache              map[*Expression]exprResult
	steps, dice, depth int
}

type exprResult struct {
	value exprValue
	err   error
}

func (f *ExpressionFrame) Evaluate(p *Expression) (exprValue, error) {
	if p == nil || p.root == nil {
		return exprValue{}, fmt.Errorf("missing compiled expression")
	}
	if r, ok := f.cache[p]; ok {
		return r.value, r.err
	}
	if f.depth >= defs.MaxExpressionDepth || f.steps >= defs.MaxExpressionSteps {
		return exprValue{}, fmt.Errorf("expression execution limit")
	}
	if f.cache == nil {
		f.cache = map[*Expression]exprResult{}
	}
	f.cache[p] = exprResult{err: fmt.Errorf("cyclic expression")}
	f.depth++
	previousStep := f.activeStep
	if f.observeStep != nil {
		f.activeStep = &ActionTraceStep{Kind: "calculation", Name: p.traceName, Formula: p.traceFormula}
	}
	v, err := f.evaluateOnce(p)
	if err == nil && f.modifyRoll != nil && p == f.Locals["roll"] {
		base := v
		if f.activeStep != nil {
			f.finishTraceExpression(base)
			f.activeStep = nil
		}
		v, err = f.modifyRoll(v)
		if err == nil && f.observeStep != nil && base.num.Cmp(v.num) != 0 {
			f.observeStep(ActionTraceStep{Kind: "calculation", Name: "roll.total", Result: traceScalar(v.scalar())})
		}
	}
	if f.observeStep != nil {
		if err == nil && f.activeStep != nil {
			f.finishTraceExpression(v)
		}
		f.activeStep = previousStep
	}
	f.depth--
	f.cache[p] = exprResult{v, err}
	return v, err
}

func (f *ExpressionFrame) finishTraceExpression(v exprValue) {
	step := f.activeStep
	step.Result = traceScalar(v.scalar())
	if v.typ == exprBool {
		step.Kind = "check"
	}
	if len(step.Dice) > 0 {
		step.Kind = "roll"
	}
	f.observeStep(*step)
}

// Deterministic stat and effect formulas have no action locals. Their caller
// owns the result lifetime and can evaluate them without allocating a cache.
func (f *ExpressionFrame) evaluateOnce(p *Expression) (exprValue, error) {
	v, err := f.eval(p.root)
	if err == nil && (!exprFits(v.typ, p.Type) || p.integer && (v.typ != exprNumber || !v.num.IsInt())) {
		err = fmt.Errorf("incompatible expression result, expected %s", p.Type)
	}
	if err == nil && p.matchTarget {
		target, e := f.effectTarget()
		if e != nil || target.typ != v.typ {
			err = fmt.Errorf("effect result must match the current target type")
		}
	}
	return v, err
}

func (f *ExpressionFrame) eval(n *exprNode) (exprValue, error) {
	f.steps++
	if f.steps > defs.MaxExpressionSteps {
		return exprValue{}, fmt.Errorf("expression operation limit")
	}
	switch n.op {
	case "literal":
		return exprScalar(n.literal)
	case "read":
		v, err := f.read(n)
		if err == nil && !exprFits(v.typ, n.valueType) {
			return exprValue{}, fmt.Errorf("%s requires %s, got %s", n.address, n.valueType, v.typ)
		}
		if err == nil && f.activeStep != nil {
			f.activeStep.addInput(n.address, v)
		}
		return v, err
	case "throw":
		return f.throw(n.literal.(exprDice))
	}
	if len(n.args) != 0 {
		return f.evalFunction(n)
	}
	a, err := f.eval(n.left)
	if err != nil {
		return exprValue{}, err
	}
	want, _ := exprSignature(n.op)
	if !exprFits(a.typ, want) {
		return exprValue{}, fmt.Errorf("byte %d: %s requires %s", n.offset, n.op, want)
	}
	switch n.op {
	case "unary+":
		return a, nil
	case "unary-":
		return checkedRat(new(big.Rat).Neg(a.num))
	case "unary!", "unarynot":
		return exprBoolean(!a.flag), nil
	case "&&", "and", "nand":
		if !a.flag {
			if f.activeStep != nil {
				if n.op == "nand" {
					f.activeStep.addCheck("nand: false left operand; right operand skipped")
				} else {
					f.activeStep.addCheck("&&: false; right operand skipped")
				}
			}
			return exprBoolean(n.op == "nand"), nil
		}
	case "||", "or", "nor":
		if a.flag {
			if f.activeStep != nil {
				if n.op == "nor" {
					f.activeStep.addCheck("nor: true left operand; right operand skipped")
				} else {
					f.activeStep.addCheck("||: true; right operand skipped")
				}
			}
			return exprBoolean(n.op != "nor"), nil
		}
	}
	b, err := f.eval(n.right)
	if err != nil {
		return exprValue{}, err
	}
	if a.typ != b.typ {
		return exprValue{}, fmt.Errorf("byte %d: incompatible operand types", n.offset)
	}
	switch n.op {
	case "&&", "and", "||", "or":
		return b, nil
	case "nand", "nor":
		return exprBoolean(!b.flag), nil
	case "xor":
		return exprBoolean(a.flag != b.flag), nil
	case "xnor":
		return exprBoolean(a.flag == b.flag), nil
	case "==", "!=", "<", ">", "<=", ">=":
		var result bool
		if n.op == "==" || n.op == "!=" {
			same := a.text == b.text && a.flag == b.flag
			if a.typ == exprNumber {
				same = a.num.Cmp(b.num) == 0
			}
			result = same == (n.op == "==")
		} else {
			cmp := a.num.Cmp(b.num)
			switch n.op {
			case "<":
				result = cmp < 0
			case ">":
				result = cmp > 0
			case "<=":
				result = cmp <= 0
			case ">=":
				result = cmp >= 0
			}
		}
		if f.activeStep != nil {
			f.activeStep.addCheck(traceScalar(a.scalar()) + " " + n.op + " " + traceScalar(b.scalar()) + " = " + traceScalar(result))
		}
		return exprBoolean(result), nil
	}
	r := new(big.Rat)
	switch n.op {
	case "+":
		r.Add(a.num, b.num)
	case "-":
		r.Sub(a.num, b.num)
	case "*":
		r.Mul(a.num, b.num)
	case "/":
		if b.num.Sign() == 0 {
			return exprValue{}, fmt.Errorf("division by zero")
		}
		r.Quo(a.num, b.num)
	case "%":
		return exprRemainder(a.num, b.num)
	default:
		return exprValue{}, fmt.Errorf("unknown operator")
	}
	return checkedRat(r)
}

func (f *ExpressionFrame) effectTarget() (exprValue, error) {
	if f.intermediate != nil {
		return *f.intermediate, nil
	}
	return exprScalar(f.Bindings["target"])
}

func expressionBinding(bindings map[string]any, address string, path []string) (any, bool) {
	if raw, ok := bindings[address]; ok {
		return raw, true
	}
	var raw any = bindings
	for _, key := range path {
		table, _ := raw.(map[string]any)
		var ok bool
		if raw, ok = table[key]; !ok {
			return nil, false
		}
	}
	return raw, true
}

func (f *ExpressionFrame) read(n *exprNode) (exprValue, error) {
	if f.targetNeighbor != nil && n.address == targetNeighborAddress {
		return f.chargeRead(n, exprBoolean(f.targetNeighbor()))
	}
	if local := f.Locals[n.address]; local != nil {
		return f.Evaluate(local)
	}
	if n.address == "target" && f.intermediate != nil {
		return f.chargeRead(n, *f.intermediate)
	}
	address := strings.TrimPrefix(n.address, "actor.")
	if n.address == "value" && f.valueAddress != "" {
		address = f.valueAddress
	}
	var raw any
	if f.readStat != nil && strings.HasPrefix(address, "stat.") {
		var err error
		raw, err = f.readStat(address)
		if err != nil {
			return exprValue{}, err
		}
	} else {
		var ok bool
		raw, ok = expressionBinding(f.Bindings, n.address, n.path)
		if !ok && strings.HasPrefix(n.address, "action.target.") {
			raw, ok = expressionBinding(f.Bindings, strings.TrimPrefix(n.address, "action."), n.path[1:])
		}
		if !ok && strings.HasPrefix(n.address, "actor.stat.") {
			raw, ok = expressionBinding(f.Bindings, address, n.path[1:])
		}
		if !ok && n.path[0] == "stat" {
			raw, ok = expressionBinding(f.Bindings, "actor."+address, append([]string{"actor"}, n.path...))
		}
		if !ok {
			return exprValue{}, fmt.Errorf("missing context address %s", n.address)
		}
	}
	v, err := exprScalar(raw)
	if err != nil {
		return exprValue{}, err
	}
	if f.observeRead != nil {
		f.observeRead(n.address, v)
	}
	return f.chargeRead(n, v)
}

func (f *ExpressionFrame) chargeRead(n *exprNode, v exprValue) (exprValue, error) {
	f.steps += len(n.path) + len(v.text)/64
	if f.steps > defs.MaxExpressionSteps {
		return exprValue{}, fmt.Errorf("expression execution limit")
	}
	return v, nil
}

func checkedRat(r *big.Rat) (exprValue, error) {
	if r.Num().BitLen() > defs.MaxRationalBits || r.Denom().BitLen() > defs.MaxRationalBits || r.IsInt() && !r.Num().IsInt64() {
		return exprValue{}, fmt.Errorf("numeric overflow")
	}
	return exprValue{typ: exprNumber, num: r}, nil
}

func (f *ExpressionFrame) throw(d exprDice) (exprValue, error) {
	if f.dice+d.count > defs.MaxDicePerRoll {
		return exprValue{}, fmt.Errorf("execution dice limit")
	}
	f.dice += d.count
	rng := f.RNG
	if rng == nil {
		rng = dice.CryptoDiceRNG{}
	}
	var sum int64
	var values []int
	if f.diceTrace != nil || f.activeStep != nil {
		values = make([]int, 0, d.count)
	}
	for i := 0; i < d.count; i++ {
		v, err := rng.Intn(d.sides)
		if err != nil {
			return exprValue{}, err
		}
		if v < 0 || v >= d.sides {
			return exprValue{}, fmt.Errorf("invalid server RNG result")
		}
		sum += int64(v + 1)
		if values != nil {
			values = append(values, v+1)
		}
	}
	if f.diceTrace != nil {
		*f.diceTrace = append(*f.diceTrace, dice.DiceGroup{Count: d.count, Sides: d.sides, Results: values})
	}
	if f.activeStep != nil {
		f.activeStep.Dice = append(f.activeStep.Dice, dice.DiceGroup{Count: d.count, Sides: d.sides, Results: values})
	}
	return exprInteger(sum), nil
}

// Function arguments are evaluated once, left to right, except the unused
// branch of if. Each visited argument consumes the normal expression budget.
func (f *ExpressionFrame) evalFunction(n *exprNode) (exprValue, error) {
	if n.op == "keep_die" {
		mode, err := f.eval(n.args[1])
		if err != nil {
			return exprValue{}, err
		}
		if mode.typ != exprNumber {
			return exprValue{}, fmt.Errorf("keep_die: expected a numeric selection")
		}
		die := n.args[0].literal.(exprDice)
		start := 0
		if f.diceTrace != nil {
			start = len(*f.diceTrace)
		}
		first, err := f.throw(die)
		if err != nil || mode.num.Sign() == 0 {
			if f.faceCapture != nil && err == nil {
				f.faceCapture.first, f.faceCapture.count = start, 1
			}
			return first, err
		}
		second, err := f.throw(die)
		if err != nil {
			return exprValue{}, err
		}
		order := "max"
		if mode.num.Sign() < 0 {
			order = "min"
		}
		if f.faceCapture != nil {
			f.faceCapture.order, f.faceCapture.first, f.faceCapture.count = order, start, 2
		}
		if selectedDieIndex(int(first.num.Num().Int64()), int(second.num.Num().Int64()), order) == 1 {
			return second, nil
		}
		return first, nil
	}
	if n.op == "if" {
		condition, err := f.eval(n.args[0])
		if err != nil {
			return exprValue{}, err
		}
		if condition.typ != exprBool {
			return exprValue{}, fmt.Errorf("byte %d: if requires a boolean condition", n.offset)
		}
		if f.activeStep != nil {
			f.activeStep.addCheck(fmt.Sprintf("if: %t; unselected branch skipped", condition.flag))
		}
		branch := n.args[2]
		if condition.flag {
			branch = n.args[1]
		}
		v, err := f.eval(branch)
		if err == nil && !exprFits(v.typ, n.valueType) {
			return exprValue{}, fmt.Errorf("byte %d: if branch requires %s, got %s", n.offset, n.valueType, v.typ)
		}
		return v, err
	}

	var args [3]exprValue
	want, _ := exprSignature(n.op)
	for i, arg := range n.args {
		v, err := f.eval(arg)
		if err != nil {
			return exprValue{}, err
		}
		if v.typ != want {
			return exprValue{}, fmt.Errorf("byte %d: %s argument %d requires %s, got %s", n.offset, n.op, i+1, want, v.typ)
		}
		args[i] = v
	}
	if f.faceCapture != nil {
		if order := f.faceCapture.info.pairs[n]; order != "" {
			f.faceCapture.order = order
		}
	}
	a, b := args[0], args[1]
	switch n.op {
	case "dice":
		d, err := parseExprDice(a.text)
		if err != nil {
			return exprValue{}, err
		}
		return f.throw(d)
	case "floor":
		return checkedRat(new(big.Rat).SetInt(new(big.Int).Div(a.num.Num(), a.num.Denom())))
	case "ceil":
		// ceil(x) = -floor(-x), including negative fractions.
		q := new(big.Int).Neg(a.num.Num())
		q.Div(q, a.num.Denom())
		return checkedRat(new(big.Rat).SetInt(q.Neg(q)))
	case "round":
		// Round to the nearest integer; ties go away from zero.
		q, rem := new(big.Int), new(big.Int)
		q.QuoRem(a.num.Num(), a.num.Denom(), rem)
		rem.Abs(rem).Lsh(rem, 1)
		if rem.Cmp(a.num.Denom()) >= 0 {
			q.Add(q, big.NewInt(int64(a.num.Sign())))
		}
		return checkedRat(new(big.Rat).SetInt(q))
	case "abs":
		if a.num.Sign() >= 0 {
			return a, nil
		}
		return checkedRat(new(big.Rat).Abs(a.num))
	case "min":
		if a.num.Cmp(b.num) <= 0 {
			return a, nil
		}
		return b, nil
	case "max":
		if a.num.Cmp(b.num) >= 0 {
			return a, nil
		}
		return b, nil
	case "clamp":
		hi := args[2]
		if b.num.Cmp(hi.num) > 0 {
			return exprValue{}, fmt.Errorf("clamp: minimum exceeds maximum")
		}
		if a.num.Cmp(b.num) < 0 {
			return b, nil
		}
		if a.num.Cmp(hi.num) > 0 {
			return hi, nil
		}
		return a, nil
	case "mod":
		return exprRemainder(a.num, b.num)
	case "sqrt":
		return exprSqrt(a.num)
	case "pow":
		return exprPow(a.num, b.num)
	default:
		return exprValue{}, fmt.Errorf("unknown function %q", n.op)
	}
}

func exprRemainder(a, b *big.Rat) (exprValue, error) {
	if !a.IsInt() || !b.IsInt() || b.Sign() == 0 {
		return exprValue{}, fmt.Errorf("remainder requires integers and nonzero divisor")
	}
	return checkedRat(new(big.Rat).SetInt(new(big.Int).Rem(a.Num(), b.Num())))
}

// Perfect rational squares retain exact arithmetic. Only irrational results
// and fractional powers use float64, converted back to the bounded decimal
// representation used for other scalar floating-point inputs.
func exprSqrt(a *big.Rat) (exprValue, error) {
	if a.Sign() < 0 {
		return exprValue{}, fmt.Errorf("sqrt requires a nonnegative argument")
	}
	n, d := new(big.Int).Sqrt(a.Num()), new(big.Int).Sqrt(a.Denom())
	if new(big.Int).Mul(n, n).Cmp(a.Num()) == 0 && new(big.Int).Mul(d, d).Cmp(a.Denom()) == 0 {
		return checkedRat(new(big.Rat).SetFrac(n, d))
	}
	v, _ := a.Float64()
	return exprApproximate(math.Sqrt(v))
}

func exprPow(base, exponent *big.Rat) (exprValue, error) {
	if exponent.Sign() == 0 {
		return exprInteger(1), nil
	}
	if base.Sign() == 0 {
		if exponent.Sign() < 0 {
			return exprValue{}, fmt.Errorf("pow: zero cannot have a negative exponent")
		}
		return exprInteger(0), nil
	}
	if exponent.IsInt() {
		// 128-bit rational inputs and a bounded exponent keep exact integer
		// exponentiation cheap even for a rejected result. Unit bases are
		// handled without exponentiation for arbitrarily large integer powers.
		if base.IsInt() && (base.Num().Cmp(big.NewInt(1)) == 0 || base.Num().Cmp(big.NewInt(-1)) == 0) {
			if base.Sign() < 0 && exponent.Num().Bit(0) == 1 {
				return exprInteger(-1), nil
			}
			return exprInteger(1), nil
		}
		e := new(big.Int).Abs(exponent.Num())
		if !e.IsInt64() || e.Int64() > defs.MaxRationalBits {
			return exprValue{}, fmt.Errorf("pow: integer exponent exceeds %d", defs.MaxRationalBits)
		}
		n, d := base.Num(), base.Denom()
		if exponent.Sign() < 0 {
			n, d = d, n
		}
		// Coprime numerator and denominator stay coprime after exponentiation.
		// Reject results that are guaranteed to exceed the bit limit before
		// constructing them; checkedRat handles the remaining exact bound.
		if int64(n.BitLen()-1)*e.Int64() >= defs.MaxRationalBits || int64(d.BitLen()-1)*e.Int64() >= defs.MaxRationalBits {
			return exprValue{}, fmt.Errorf("numeric overflow")
		}
		return checkedRat(new(big.Rat).SetFrac(new(big.Int).Exp(n, e, nil), new(big.Int).Exp(d, e, nil)))
	}
	if base.Sign() < 0 {
		return exprValue{}, fmt.Errorf("pow: negative base requires an integer exponent")
	}
	if exponent.Cmp(big.NewRat(1, 2)) == 0 {
		return exprSqrt(base)
	}
	a, _ := base.Float64()
	b, _ := exponent.Float64()
	v := math.Pow(a, b)
	if v == 0 {
		return exprValue{}, fmt.Errorf("numeric underflow")
	}
	return exprApproximate(v)
}

func exprApproximate(v float64) (exprValue, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return exprValue{}, fmt.Errorf("non-finite numeric result")
	}
	// Use the same decimal semantics as exprScalar(float64). Bounds are
	// checked before conversion to avoid constructing huge decimal powers.
	if v != 0 && (math.Abs(v) >= math.Ldexp(1, defs.MaxRationalBits) || math.Abs(v) <= math.Ldexp(1, -defs.MaxRationalBits)) {
		return exprValue{}, fmt.Errorf("numeric overflow or underflow")
	}
	r, ok := new(big.Rat).SetString(strconv.FormatFloat(v, 'g', -1, 64))
	if !ok {
		return exprValue{}, fmt.Errorf("invalid numeric result")
	}
	return checkedRat(r)
}
