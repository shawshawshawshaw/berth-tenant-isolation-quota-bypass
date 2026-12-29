package berth

import "math"

// shareOf returns how much of its guarantee a tenant with this shared use has:
// the larger of the two quotients.
func shareOf(use, guarantee Res) float64 {
	return max(quotient(use.CPU, guarantee.CPU), quotient(use.Mem, guarantee.Mem))
}

func quotient(use, guarantee int64) float64 {
	switch {
	case use == 0:
		return 0
	case guarantee == 0:
		return math.Inf(1)
	}
	return float64(use) / float64(guarantee)
}
