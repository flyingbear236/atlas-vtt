package raster

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
)

const SVGMimeType = "image/svg+xml"
const svgNS = "http://www.w3.org/2000/svg"
const maxSVGElements = 100000

// A deliberately static SVG subset. Never hand arbitrary XML to libvips or
// serve executable SVG on the application origin. The original bytes survive
// unchanged; unsupported features are rejected rather than silently removed.
var svgElements = strings.Fields("svg g defs symbol use path rect circle ellipse line polyline polygon text tspan title desc metadata style linearGradient radialGradient stop clipPath mask pattern marker textPath filter feGaussianBlur")
var svgLength = regexp.MustCompile(`^([+]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?)(px|pt|pc|mm|cm|in)?$`)
var svgLocalURL = regexp.MustCompile(`(?i)url\(\s*['"]?#[a-zA-Z0-9_.:-]+['"]?\s*\)`)
var svgLocalRef = regexp.MustCompile(`^#[a-zA-Z0-9_.:-]+$`)

func isSVGFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b, _ := bufio.NewReader(f).Peek(4096)
	b = bytes.TrimSpace(bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf}))
	return len(b) > 0 && b[0] == '<'
}

func svgDimension(s string) (float64, bool) {
	m := svgLength.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, false
	}
	switch m[len(m)-1] {
	case "pt":
		n *= 96.0 / 72
	case "pc":
		n *= 16
	case "mm":
		n *= 96.0 / 25.4
	case "cm":
		n *= 96.0 / 2.54
	case "in":
		n *= 96
	}
	return n, n > 0 && !math.IsInf(n, 0) && !math.IsNaN(n)
}

func svgSafeCSS(s string) bool {
	// Disallow escaped/obfuscated references, CSS imports and external URLs.
	s = strings.ToLower(svgLocalURL.ReplaceAllString(s, ""))
	return !strings.ContainsAny(s, "\\@") && !strings.Contains(s, "url") && !strings.Contains(s, "/*") && !strings.Contains(s, "expression(") && !strings.Contains(s, "image-set(") && !strings.Contains(s, "filter") && !strings.Contains(s, "animation") && !strings.Contains(s, "transition")
}

func svgSafeBlur(value string) bool {
	parts := strings.Fields(strings.ReplaceAll(value, ",", " "))
	if len(parts) < 1 || len(parts) > 2 {
		return false
	}
	for _, part := range parts {
		n, err := strconv.ParseFloat(part, 64)
		if err != nil || math.IsNaN(n) || n < 0 || n > 4 {
			return false
		}
	}
	return true
}

type svgNodeCost struct {
	nodes, chars int
	uses         bool
}
type svgFrame struct {
	name, id string
	cost     svgNodeCost
	style    []byte
}

func readSVGConfig(path string) (RasterMetadata, error) {
	invalid := func(msg string) (RasterMetadata, error) { return RasterMetadata{}, fmt.Errorf("SVG: %s", msg) }
	f, err := os.Open(path)
	if err != nil {
		return RasterMetadata{}, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	if b, _ := r.Peek(3); bytes.Equal(b, []byte{0xef, 0xbb, 0xbf}) {
		_, _ = r.Discard(3)
	}
	d := xml.NewDecoder(r)
	allowed := map[string]bool{}
	for _, name := range svgElements {
		allowed[name] = true
	}
	var stack []svgFrame
	ids := map[string]svgNodeCost{}
	refs := []string{}
	filterIDs := map[string]bool{}
	filterRefs := []string{}
	nodes, chars := 0, 0
	var w, h, vw, vh float64
	var haveW, haveH bool
	rootSeen := false
	for {
		tok, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return invalid("некорректный XML")
		}
		switch t := tok.(type) {
		case xml.Directive:
			return invalid("DTD и XML-директивы запрещены")
		case xml.ProcInst:
			if t.Target != "xml" || rootSeen {
				return invalid("XML-инструкции запрещены")
			}
		case xml.StartElement:
			nodes++
			if nodes > maxSVGElements || len(stack) >= 48 || len(t.Attr) > 96 {
				return invalid("превышен лимит сложности")
			}
			if t.Name.Space != svgNS || !allowed[t.Name.Local] {
				return invalid("неподдерживаемый элемент " + t.Name.Local)
			}
			if t.Name.Local == "feGaussianBlur" && (len(stack) == 0 || stack[len(stack)-1].name != "filter") {
				return invalid("размытие должно находиться в filter")
			}
			if len(stack) > 0 && stack[len(stack)-1].name == "filter" && t.Name.Local != "feGaussianBlur" {
				return invalid("поддерживается только простое размытие")
			}
			if len(stack) > 0 && stack[len(stack)-1].name == "feGaussianBlur" {
				return invalid("вложенный элемент размытия")
			}
			if len(stack) > 0 && stack[len(stack)-1].name == "style" {
				return invalid("вложенный элемент в style")
			}
			if len(stack) == 0 {
				if rootSeen || t.Name.Local != "svg" {
					return invalid("ожидается один корневой svg")
				}
				rootSeen = true
			}
			frame := svgFrame{name: t.Name.Local, cost: svgNodeCost{nodes: 1, uses: t.Name.Local == "use"}}
			seenAttrs := map[xml.Name]bool{}
			href := ""
			for _, a := range t.Attr {
				if seenAttrs[a.Name] {
					return invalid("повтор атрибута")
				}
				seenAttrs[a.Name] = true
				name := a.Name.Local
				value := a.Value
				frame.cost.chars += len(value)
				chars += len(value)
				if a.Name.Space == "xmlns" || a.Name.Space == "" && name == "xmlns" {
					continue
				}
				if a.Name.Space != "" && a.Name.Space != "http://www.w3.org/1999/xlink" && a.Name.Space != "http://www.w3.org/XML/1998/namespace" {
					return invalid("неподдерживаемое пространство имён атрибута")
				}
				if a.Name.Space == "http://www.w3.org/XML/1998/namespace" && name != "space" && name != "lang" {
					return invalid("неподдерживаемый XML-атрибут")
				}
				if strings.HasPrefix(strings.ToLower(name), "on") || name == "src" || name == "base" {
					return invalid("запрещённый атрибут " + name)
				}
				// Keep the filter subset small: one Gaussian blur with a bounded radius,
				// default filter region and no external inputs or filter chains.
				if t.Name.Local == "filter" && (a.Name.Space != "" || name != "id") {
					return invalid("неподдерживаемый атрибут filter")
				}
				if t.Name.Local == "feGaussianBlur" {
					if a.Name.Space != "" || name != "stdDeviation" || !svgSafeBlur(value) {
						return invalid("неподдерживаемые параметры размытия")
					}
				}
				if name == "filter" {
					v := strings.TrimSpace(value)
					if a.Name.Space != "" || svgLocalURL.FindString(v) != v || v == "" || len(filterRefs) >= 32 {
						return invalid("небезопасная или слишком многочисленная ссылка filter")
					}
					id := strings.Trim(strings.TrimSpace(v[strings.Index(v, "#")+1:len(v)-1]), "'\"")
					filterRefs = append(filterRefs, id)
				}
				if name == "href" {
					if href != "" {
						return invalid("повтор ссылки href")
					}
					if !svgLocalRef.MatchString(value) {
						return invalid("внешние ссылки запрещены")
					}
					href = value[1:]
				}
				if name == "style" || strings.Contains(strings.ToLower(value), "url") || strings.Contains(value, "\\") {
					if !svgSafeCSS(value) {
						return invalid("небезопасный стиль или ссылка")
					}
				}
				if name == "id" {
					frame.id = value
				}
				if len(stack) == 0 && a.Name.Space == "" {
					switch name {
					case "width":
						w, haveW = svgDimension(value)
					case "height":
						h, haveH = svgDimension(value)
					case "viewBox":
						parts := strings.Fields(strings.ReplaceAll(value, ",", " "))
						if len(parts) != 4 {
							return invalid("некорректный viewBox")
						}
						for i, p := range parts {
							v, e := strconv.ParseFloat(p, 64)
							if e != nil || math.IsNaN(v) || math.IsInf(v, 0) {
								return invalid("некорректный viewBox")
							}
							if i == 2 {
								vw = v
							}
							if i == 3 {
								vh = v
							}
						}
						if vw <= 0 || vh <= 0 {
							return invalid("некорректный viewBox")
						}
					}
				}
			}
			if t.Name.Local == "use" {
				if href == "" || len(refs) >= 1024 {
					return invalid("некорректный или слишком многочисленный use")
				}
				refs = append(refs, href)
			}
			stack = append(stack, frame)
		case xml.CharData:
			if len(stack) == 0 {
				if len(bytes.TrimSpace(t)) != 0 {
					return invalid("текст вне svg")
				}
				continue
			}
			i := len(stack) - 1
			stack[i].cost.chars += len(t)
			chars += len(t)
			if stack[i].name == "style" {
				stack[i].style = append(stack[i].style, t...)
			}
		case xml.EndElement:
			i := len(stack) - 1
			if i < 0 {
				return invalid("некорректный XML")
			}
			frame := stack[i]
			stack = stack[:i]
			if frame.name == "style" && !svgSafeCSS(string(frame.style)) {
				return invalid("небезопасная таблица стилей")
			}
			if frame.name == "filter" {
				if frame.id == "" || frame.cost.nodes != 2 || len(filterIDs) >= 32 {
					return invalid("ожидается один простой фильтр размытия")
				}
				filterIDs[frame.id] = true
			}
			if frame.id != "" {
				if _, ok := ids[frame.id]; ok {
					return invalid("повтор ID")
				}
				ids[frame.id] = frame.cost
			}
			if i > 0 {
				p := &stack[i-1].cost
				p.nodes += frame.cost.nodes
				p.chars += frame.cost.chars
				p.uses = p.uses || frame.cost.uses
			}
		}
	}
	if !rootSeen || len(stack) != 0 {
		return invalid("нет завершённого svg")
	}
	for _, ref := range filterRefs {
		if !filterIDs[ref] {
			return invalid("filter должен ссылаться на существующий фильтр размытия")
		}
	}
	// Prevent exponential expansion via nested use. Simple shared symbols remain supported.
	for _, ref := range refs {
		c, ok := ids[ref]
		if !ok || c.uses {
			return invalid("use должен ссылаться на существующий контур без вложенных use")
		}
		nodes += c.nodes
		chars += c.chars
		if nodes > 40000 || chars > 8<<20 {
			return invalid("превышен лимит раскрытия use")
		}
	}
	if !haveW && vw > 0 {
		w = vw
		if haveH {
			w = h * vw / vh
		}
		haveW = true
	}
	if !haveH && vh > 0 {
		h = vh
		if haveW {
			h = w * vh / vw
		}
		haveH = true
	}
	if !haveW || !haveH || w > maxMapSide || h > maxMapSide || w*h > float64(maxMapPixels) {
		return invalid("нужны положительные width/height или viewBox в допустимых размерах")
	}
	return RasterMetadata{Width: int(math.Ceil(w)), Height: int(math.Ceil(h))}, nil
}

var ErrSVGFixedRotation = errors.New("Фиксация поворота SVG в растр отключена; используйте обычный поворот объекта")
