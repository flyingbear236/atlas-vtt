package appearance

import (
	"bytes"
	"reflect"
	"testing"
)

func TestDressingIndependentChoices(t *testing.T) {
	a, b := slotPacks()
	a = bytes.Replace(a, []byte(`"velvet":[`), []byte(`"velvet":[{"id":"blue","label":"Blue","main":"#111166","shade":"#222233","trim":"#ffeecc"},`), 1)
	cat := testCatalog(t, a, b)
	old := materialize(t, cat, "test", map[string]any{"outfit": "test.looks:open", "species": "human", "gender": "female", "era": "modern", "profession": "guard"})
	palette, status := cat.Dress(old, Dressing{Mode: "palette"}, "1")
	if status != "ready" || palette.Choices.Palette.ID == old.Choices.Palette.ID || !reflect.DeepEqual(old.Choices.Accessories, palette.Choices.Accessories) || palette.BodyHash != old.BodyHash {
		t.Fatal(status, palette)
	}
	next, status := cat.Dress(palette, Dressing{Mode: "accessories"}, "2")
	if status != "ready" || next.Choices.Palette != palette.Choices.Palette || reflect.DeepEqual(next.Choices.Accessories, palette.Choices.Accessories) || next.BodyHash != old.BodyHash {
		t.Fatal(status, next)
	}
	if bad, status := cat.Dress(next, Dressing{Mode: "accessories", Accessories: map[string]string{"headwear": "test.jewelry:helmet"}}, "3"); status != "incompatible" || bad != next {
		t.Fatal(status)
	}
	other, status := cat.Dress(next, Dressing{Mode: "outfit"}, "4")
	if status != "ready" || other.Outfit == old.Outfit || other.BodyHash != old.BodyHash || !reflect.DeepEqual(other.Tags, old.Tags) {
		t.Fatal(status, other)
	}
}
