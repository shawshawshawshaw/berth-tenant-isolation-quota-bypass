package berth

import (
	"cmp"
	"math/bits"
)

// share is a fraction of a guarantee. den == 0 stands for infinity. Shares are
// compared by cross multiplication, which is exact where floating point is not.
type share struct {
	num, den uint64
}

func quotient(use, guarantee int64) share {
	if use == 0 {
		return share{num: 0, den: 1}
	}
	return share{num: uint64(use), den: uint64(guarantee)}
}

// shareOf returns the share of a tenant with this shared use and guarantee: the
// larger of the two quotients.
func shareOf(use, guarantee Res) share {
	cpu, mem := quotient(use.CPU, guarantee.CPU), quotient(use.Mem, guarantee.Mem)
	if cpu.compare(mem) > 0 {
		return cpu
	}
	return mem
}

func (a share) compare(b share) int {
	switch {
	case a.den == 0 && b.den == 0:
		return 0
	case a.den == 0:
		return 1
	case b.den == 0:
		return -1
	}
	hiA, loA := bits.Mul64(a.num, b.den)
	hiB, loB := bits.Mul64(b.num, a.den)
	return cmp.Or(cmp.Compare(hiA, hiB), cmp.Compare(loA, loB))
}
