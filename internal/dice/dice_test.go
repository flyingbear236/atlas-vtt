package dice

import (
	"testing"
)

func TestCryptoDiceRNGRange(t *testing.T) {
	rng := CryptoDiceRNG{}
	for _, sides := range []int{4, 6, 8, 10, 12, 20} {
		value, err := rng.Intn(sides)
		if err != nil || value < 0 || value >= sides {
			t.Fatalf("crypto RNG d%d returned %d, %v", sides, value, err)
		}
	}
}
