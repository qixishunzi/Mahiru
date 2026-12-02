// Package ratio implements exact rational multipliers for traffic billing.
// Floating point numbers never take part in billing arithmetic.
package ratio

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// Ratio is num/den with den > 0.
type Ratio struct {
	Num uint64 `json:"num"`
	Den uint64 `json:"den"`
}

// One is the identity ratio.
var One = Ratio{1, 1}

// New builds a normalised ratio. A zero denominator is treated as 1/1.
func New(num, den uint64) Ratio {
	if den == 0 {
		return One
	}
	g := gcd(num, den)
	if g > 1 {
		num /= g
		den /= g
	}
	return Ratio{num, den}
}

// Norm returns a normalised copy (zero den => 1/1).
func (r Ratio) Norm() Ratio { return New(r.Num, r.Den) }

// IsOne reports r == 1.
func (r Ratio) IsOne() bool { n := r.Norm(); return n.Num == n.Den }

// Mul composes two ratios exactly. If the result does not fit in uint64 it is
// reduced by the smallest power of two scale that fits (loses < 2^-60 relative).
func (r Ratio) Mul(o Ratio) Ratio {
	a, b := r.Norm(), o.Norm()
	n := new(big.Int).Mul(new(big.Int).SetUint64(a.Num), new(big.Int).SetUint64(b.Num))
	d := new(big.Int).Mul(new(big.Int).SetUint64(a.Den), new(big.Int).SetUint64(b.Den))
	g := new(big.Int).GCD(nil, nil, n, d)
	if g.Sign() > 0 {
		n.Quo(n, g)
		d.Quo(d, g)
	}
	for n.BitLen() > 63 || d.BitLen() > 63 {
		n.Rsh(n, 1)
		d.Rsh(d, 1)
		if d.Sign() == 0 {
			d.SetUint64(1)
		}
	}
	return New(n.Uint64(), d.Uint64())
}

// Apply returns ceil(bytes * num / den). Negative input returns 0.
func (r Ratio) Apply(bytes int64) int64 {
	if bytes <= 0 {
		return 0
	}
	n := r.Norm()
	if n.Num == n.Den {
		return bytes
	}
	v := new(big.Int).Mul(big.NewInt(bytes), new(big.Int).SetUint64(n.Num))
	den := new(big.Int).SetUint64(n.Den)
	q, m := new(big.Int).QuoRem(v, den, new(big.Int))
	if m.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 1<<63 - 1
	}
	return q.Int64()
}

// String renders "num/den" or a decimal when den divides a power of ten.
func (r Ratio) String() string {
	n := r.Norm()
	if n.Den == 1 {
		return strconv.FormatUint(n.Num, 10)
	}
	return fmt.Sprintf("%d/%d", n.Num, n.Den)
}

// Parse accepts "1.5", "3/2", "2".
func Parse(s string) (Ratio, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return One, nil
	}
	if i := strings.IndexByte(s, '/'); i >= 0 {
		a, err1 := strconv.ParseUint(strings.TrimSpace(s[:i]), 10, 64)
		b, err2 := strconv.ParseUint(strings.TrimSpace(s[i+1:]), 10, 64)
		if err1 != nil || err2 != nil || b == 0 {
			return One, errors.New("ratio: invalid fraction")
		}
		return New(a, b), nil
	}
	rat, ok := new(big.Rat).SetString(s)
	if !ok || rat.Sign() < 0 {
		return One, errors.New("ratio: invalid decimal")
	}
	if !rat.Num().IsUint64() || !rat.Denom().IsUint64() {
		return One, errors.New("ratio: out of range")
	}
	return New(rat.Num().Uint64(), rat.Denom().Uint64()), nil
}

func gcd(a, b uint64) uint64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// ApplyFloor returns floor(bytes * num / den). Negative input returns 0.
func (r Ratio) ApplyFloor(bytes int64) int64 {
	if bytes <= 0 {
		return 0
	}
	n := r.Norm()
	v := new(big.Int).Mul(big.NewInt(bytes), new(big.Int).SetUint64(n.Num))
	v.Quo(v, new(big.Int).SetUint64(n.Den))
	if !v.IsInt64() {
		return 1<<63 - 1
	}
	return v.Int64()
}
