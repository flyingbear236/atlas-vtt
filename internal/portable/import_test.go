package portable

import (
	"testing"
)

func TestPortableImportOptionsDigestIsStable(t *testing.T) {
	a := ImportOptions{Mode: "selected", SelectedFiles: []string{"b.toml", "a.toml"}, Characters: map[string]string{"a": "skip", "b": "replace"}}
	b := ImportOptions{Mode: "selected", SelectedFiles: []string{"a.toml", "b.toml"}, Characters: map[string]string{"b": "replace", "a": "skip"}}
	if OptionsDigest(a) != OptionsDigest(b) {
		t.Fatal("options digest depends on order")
	}
	b.Media = map[string]string{"portrait.png": "replace"}
	if OptionsDigest(a) == OptionsDigest(b) {
		t.Fatal("choices not included in digest")
	}
}
