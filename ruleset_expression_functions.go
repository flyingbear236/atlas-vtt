package main

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
)

// Function arguments are evaluated once, left to right, except the unused
// branch of if. Each visited argument consumes the normal expression budget.
func (f *ExpressionFrame) evalFunction(n *exprNode) (exprValue, error) {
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
		if !e.IsInt64() || e.Int64() > maxRationalBits {
			return exprValue{}, fmt.Errorf("pow: integer exponent exceeds %d", maxRationalBits)
		}
		n, d := base.Num(), base.Denom()
		if exponent.Sign() < 0 {
			n, d = d, n
		}
		// Coprime numerator and denominator stay coprime after exponentiation.
		// Reject results that are guaranteed to exceed the bit limit before
		// constructing them; checkedRat handles the remaining exact bound.
		if int64(n.BitLen()-1)*e.Int64() >= maxRationalBits || int64(d.BitLen()-1)*e.Int64() >= maxRationalBits {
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
	if v != 0 && (math.Abs(v) >= math.Ldexp(1, maxRationalBits) || math.Abs(v) <= math.Ldexp(1, -maxRationalBits)) {
		return exprValue{}, fmt.Errorf("numeric overflow or underflow")
	}
	r, ok := new(big.Rat).SetString(strconv.FormatFloat(v, 'g', -1, 64))
	if !ok {
		return exprValue{}, fmt.Errorf("invalid numeric result")
	}
	return checkedRat(r)
}
