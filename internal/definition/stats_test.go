package definition

import (
	"encoding/json"
	"math"
	"testing"
)

func TestStatValueNumericBoundariesAndJSON(t *testing.T) {
	for _, value := range []int64{-MaxSafeInteger, MaxSafeInteger} {
		stat := IntegerStatValue(value)
		if err := ValidateStatValue(stat); err != nil {
			t.Fatalf("boundary %d rejected: %v", value, err)
		}
		encoded, err := json.Marshal(stat)
		if err != nil {
			t.Fatal(err)
		}
		var decoded StatValue
		if err := json.Unmarshal(encoded, &decoded); err != nil || decoded.Type() != StatTypeInteger || decoded.Integer() != value {
			t.Fatalf("integer round trip failed: %s %#v %v", encoded, decoded, err)
		}
	}
	for _, value := range []StatValue{
		IntegerStatValue(MaxSafeInteger + 1),
		IntegerStatValue(-MaxSafeInteger - 1),
		NumberStatValue(math.Inf(1)),
		NumberStatValue(math.NaN()),
	} {
		if err := ValidateStatValue(value); err == nil {
			t.Fatalf("invalid boundary accepted: %#v", value)
		}
	}
	var mathematicalInteger StatValue
	if err := json.Unmarshal([]byte("12.0"), &mathematicalInteger); err != nil || mathematicalInteger.Type() != StatTypeInteger || mathematicalInteger.Integer() != 12 {
		t.Fatalf("12.0 must infer integer: %#v, %v", mathematicalInteger, err)
	}
	var fractional StatValue
	if err := json.Unmarshal([]byte("12.5"), &fractional); err != nil || fractional.Type() != StatTypeNumber || fractional.Number() != 12.5 {
		t.Fatalf("12.5 must infer number: %#v, %v", fractional, err)
	}
	var unsafeInteger StatValue
	if err := json.Unmarshal([]byte("9007199254740992.0"), &unsafeInteger); err == nil {
		t.Fatal("unsafe mathematical integer was accepted as number")
	}
}
