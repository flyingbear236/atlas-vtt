package raster

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSVGOriginalOnly(t *testing.T) {
	root := t.TempDir()
	data := []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 3200 1600"><defs><path id="wall" d="M0 0 L40 40"/></defs><use href="#wall"/><rect width="50" height="50" fill="red"/></svg>`)
	a, err := PrepareCampaignMediaReader(context.Background(), root, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if !IsSVG(a) || a.Width != 3200 || a.Height != 1600 || a.Levels != 0 || a.Size != int64(len(data)) {
		t.Fatalf("unexpected metadata: %+v", a)
	}
	dir := filepath.Join(root, "assets", a.ID)
	raw, err := os.ReadFile(filepath.Join(dir, "original"))
	if err != nil || !bytes.Equal(raw, data) {
		t.Fatal("original changed", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("unexpected derived files: %v %v", entries, err)
	}
	b, err := PrepareCampaignMediaReader(context.Background(), root, bytes.NewReader(data))
	if err != nil || a.ID != b.ID {
		t.Fatal("deduplication failed", err)
	}
	if _, err = PlanFixedRotation(a, Transform{Width: 3200, Height: 1600, Rotation: 45}); err == nil {
		t.Fatal("SVG rotation must not be baked into PNG")
	}
}

func TestSVGRejectsActiveOrExpensiveContent(t *testing.T) {
	cases := []string{`<script>alert(1)</script>`, `<foreignObject/>`, `<image href="https://example.com/image.png"/>`, `<rect onload="alert(1)"/>`, `<style>@import 'https://example.com/a.css';</style>`, `<rect style="filter:blur(10000px)"/>`, `<use id="a" href="#a"/>`, `<g id="a"><use href="#b"/></g><g id="b"><use href="#a"/></g>`, `<g>` + strings.Repeat("<rect/>", maxSVGElements+1) + `</g>`}
	for i, body := range cases {
		root := t.TempDir()
		data := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100">` + body + `</svg>`
		if _, err := PrepareCampaignMediaReader(context.Background(), root, strings.NewReader(data)); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	for _, data := range []string{`<!DOCTYPE svg [<!ENTITY x "a">]><svg xmlns="http://www.w3.org/2000/svg" width="100" height="100"/>`, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 999999 2"/>`, `<svg xmlns="http://www.w3.org/2000/svg"/>`} {
		if _, err := PrepareCampaignMediaReader(context.Background(), t.TempDir(), strings.NewReader(data)); err == nil {
			t.Errorf("accepted %q", data)
		}
	}
}

func TestSVGAboveFourMiB(t *testing.T) {
	root := t.TempDir()
	// A valid SVG with a large metadata payload, without excessive geometry.
	data := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100"><metadata>` + strings.Repeat("a", 5<<20) + `</metadata><rect width="10" height="10"/></svg>`
	a, err := PrepareCampaignMediaReader(context.Background(), root, strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if !IsSVG(a) || a.Size != int64(len(data)) || a.Levels != 0 {
		t.Fatalf("unexpected metadata: %+v", a)
	}
	raw, err := os.ReadFile(filepath.Join(root, "assets", a.ID, "original"))
	if err != nil || string(raw) != data {
		t.Fatal("original changed", err)
	}
}

func TestSVGDetailedMapWithLocalBlur(t *testing.T) {
	data := `<svg xmlns="http://www.w3.org/2000/svg" width="800" height="800"><defs><filter id="shade"><feGaussianBlur stdDeviation="1 1"/></filter></defs><g filter="url(#shade)">` + strings.Repeat(`<path d="M0 0 L10 10"/>`, 53000) + `</g></svg>`
	a, err := PrepareCampaignMediaReader(context.Background(), t.TempDir(), strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if !IsSVG(a) || a.Width != 800 || a.Height != 800 || a.Levels != 0 {
		t.Fatalf("unexpected metadata: %+v", a)
	}
}

func TestSVGRejectsUnsupportedFilters(t *testing.T) {
	for _, body := range []string{
		`<filter id="a"><feGaussianBlur stdDeviation="100"/></filter>`,
		`<filter id="a"><feGaussianBlur stdDeviation="NaN"/></filter>`,
		`<filter id="a" width="10000%"><feGaussianBlur stdDeviation="1"/></filter>`,
		`<filter id="a"><feImage href="https://example.com"/></filter>`,
		`<filter id="a"><feGaussianBlur stdDeviation="1"/><feGaussianBlur stdDeviation="1"/></filter>`,
		`<rect filter="url(https://example.com/a)"/>`,
		`<rect filter="url(#missing)"/>`,
	} {
		data := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100">` + body + `</svg>`
		if _, err := PrepareCampaignMediaReader(context.Background(), t.TempDir(), strings.NewReader(data)); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}
