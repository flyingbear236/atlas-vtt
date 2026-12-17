package server

import (
	"encoding/binary"
	"errors"
	"math"

	geom "planar/internal/geometry"
)

const (
	fogDetailVersion       = 1
	fogDetailVector        = 1
	fogDetailMask          = 2
	fogDetailVectorAndMask = 3

	fogTileDetailLimit     = 8 << 10
	fogFloorDetailLimit    = 1 << 20
	fogSceneDetailLimit    = 8 << 20
	fogCampaignDetailLimit = 24 << 20
	fogResidentDetailLimit = 64 << 20
)

var errFogDetail = errors.New("invalid fog tile detail")

// Version byte, followed by records sorted by cell index (y*64+x).
// Each little-endian uint16 header packs the kind above the low 12 index bits.
// Vector: two 10-bit perimeter coordinates in three little-endian bytes.
// The perimeter starts at the top left and travels clockwise, 256 ticks per
// side. Fill from the start to the end of the chord, then clockwise back to
// the start. Mask: eight bytes in row order, least significant bit first.
// Kind 3 is the union of the vector and mask, with the vector payload first.
func validateFogDetail(detail, base []byte) error {
	if len(detail) == 0 {
		return nil
	}
	if len(base) != 512 || len(detail) < 2 || len(detail) > fogTileDetailLimit || detail[0] != fogDetailVersion {
		return errFogDetail
	}
	previous := -1
	for detail = detail[1:]; len(detail) != 0; {
		if len(detail) < 2 {
			return errFogDetail
		}
		record := binary.LittleEndian.Uint16(detail)
		kind, index := record>>12, int(record&4095)
		if index <= previous || base[index>>3]&(1<<(index&7)) != 0 || kind < fogDetailVector || kind > fogDetailVectorAndMask {
			return errFogDetail
		}
		previous = index
		detail = detail[2:]
		if kind&fogDetailVector != 0 {
			if len(detail) < 3 || detail[2] >= 16 {
				return errFogDetail
			}
			points := uint32(detail[0]) | uint32(detail[1])<<8 | uint32(detail[2])<<16
			if fogPerimeterSides(points&1023)&fogPerimeterSides(points>>10) != 0 {
				return errFogDetail
			}
			detail = detail[3:]
		}
		if kind&fogDetailMask != 0 {
			if len(detail) < 8 {
				return errFogDetail
			}
			mask := binary.LittleEndian.Uint64(detail)
			if mask == 0 || mask == ^uint64(0) {
				return errFogDetail
			}
			detail = detail[8:]
		}
	}
	return nil
}

func fogPerimeterSides(point uint32) uint32 {
	side := point >> 8
	sides := uint32(1) << side
	if point&255 == 0 {
		sides |= 1 << ((side + 3) & 3)
	}
	return sides
}

type fogChord uint32

type fogCellDetail struct {
	chord fogChord
	mask  uint64
}

func readFogCell(data []byte) (int, fogCellDetail, int) {
	record := binary.LittleEndian.Uint16(data)
	kind, index := record>>12, int(record&4095)
	detail, size := fogCellDetail{}, 2
	if kind&fogDetailVector != 0 {
		detail.chord = fogChord(uint32(data[2]) | uint32(data[3])<<8 | uint32(data[4])<<16)
		size += 3
	}
	if kind&fogDetailMask != 0 {
		detail.mask = binary.LittleEndian.Uint64(data[size:])
		size += 8
	}
	return index, detail, size
}

func (d fogCellDetail) size() int {
	size := 0
	if d.chord != 0 {
		size += 3
	}
	if d.mask != 0 {
		size += 8
	}
	if size == 0 {
		return 0
	}
	return size + 2
}

func (d fogCellDetail) appendTo(dst []byte, index int) []byte {
	if d.size() == 0 {
		return dst
	}
	header := uint16(index)
	if d.chord != 0 {
		header |= fogDetailVector << 12
	}
	if d.mask != 0 {
		header |= fogDetailMask << 12
	}
	dst = binary.LittleEndian.AppendUint16(dst, header)
	if d.chord != 0 {
		dst = append(dst, byte(d.chord), byte(d.chord>>8), byte(d.chord>>16))
	}
	if d.mask != 0 {
		dst = binary.LittleEndian.AppendUint64(dst, d.mask)
	}
	return dst
}

func fogPerimeterPosition(p geom.ScenePoint) float64 {
	// The supporting line's endpoints lie on the square, up to float error.
	switch {
	case p.Y <= fogGridEpsilon:
		return 256 * min(1, max(0, p.X))
	case p.X >= 1-fogGridEpsilon:
		return 256 * (1 + min(1, max(0, p.Y)))
	case p.Y >= 1-fogGridEpsilon:
		return 256 * (3 - min(1, max(0, p.X)))
	default:
		return 256 * (4 - min(1, max(0, p.Y)))
	}
}

func fogPerimeterPoint(p uint32) geom.ScenePoint {
	t := float64(p&255) / 256
	switch p >> 8 {
	case 0:
		return geom.ScenePoint{X: t}
	case 1:
		return geom.ScenePoint{X: 1, Y: t}
	case 2:
		return geom.ScenePoint{X: 1 - t, Y: 1}
	default:
		return geom.ScenePoint{Y: 1 - t}
	}
}

func fogInwardChord(start, end float64) fogChord {
	a := uint32(math.Floor(start+fogGridEpsilon)) & 1023
	b := uint32(math.Ceil(end-fogGridEpsilon)) & 1023
	arc := math.Mod(start-end+1024, 1024)
	if fogPerimeterSides(a)&fogPerimeterSides(b) != 0 || float64((a-b)&1023) > arc+2*fogGridEpsilon {
		return 0
	}
	return fogChord(a | b<<10)
}

func (c fogChord) points() (a, b geom.ScenePoint) {
	return fogPerimeterPoint(uint32(c) & 1023), fogPerimeterPoint(uint32(c) >> 10)
}

func (c fogChord) reversed() fogChord {
	return (c&1023)<<10 | c>>10
}

func (c fogChord) cross(p geom.ScenePoint) float64 {
	a, b := c.points()
	return (b.X-a.X)*(p.Y-a.Y) - (b.Y-a.Y)*(p.X-a.X)
}

func (c fogChord) certified(edges []fogSegment, visible func(float64, float64) bool) bool {
	for _, edge := range edges {
		if c.cross(edge.a) > fogGridEpsilon || c.cross(edge.b) > fogGridEpsilon {
			return false
		}
	}
	a, b := c.points()
	for corner := uint32(0); corner < 1024; corner += 256 {
		p := fogPerimeterPoint(corner)
		if c.cross(p) > 0 {
			return visible((a.X+b.X+p.X)/3, (a.Y+b.Y+p.Y)/3)
		}
	}
	return false
}

func (c fogChord) contains(other fogChord) bool {
	a, b := other.points()
	if c.cross(a) < 0 || c.cross(b) < 0 {
		return false
	}
	for corner := uint32(0); corner < 1024; corner += 256 {
		p := fogPerimeterPoint(corner)
		if other.cross(p) >= 0 && c.cross(p) < 0 {
			return false
		}
	}
	return true
}

func (c fogChord) mask() uint64 {
	if c == 0 {
		return 0
	}
	a, b := c.points()
	dx, dy := b.X-a.X, b.Y-a.Y
	// Within each subcell evaluate the minimum of the chord's half-plane
	// function. Its location is the same corner for all 64 subcells.
	offsetX, offsetY := 0., 0.
	if dy > 0 {
		offsetX = 1
	}
	if dx < 0 {
		offsetY = 1
	}
	var mask uint64
	for y := range 8 {
		for x := range 8 {
			if dx*((float64(y)+offsetY)/8-a.Y)-dy*((float64(x)+offsetX)/8-a.X) >= 0 {
				mask |= 1 << (y*8 + x)
			}
		}
	}
	return mask
}

func (d fogCellDetail) union(next fogCellDetail) (fogCellDetail, bool) {
	if next == (fogCellDetail{}) || d == next {
		return d, false
	}
	d.mask |= next.mask
	if next.chord != 0 {
		switch {
		case d.chord != 0 && next.chord.contains(d.chord.reversed()):
			return fogCellDetail{}, true
		case d.chord == 0 || next.chord.contains(d.chord):
			d.chord = next.chord
		case !d.chord.contains(next.chord):
			d.mask |= next.chord.mask()
		}
	}
	covered := d.chord.mask()
	if d.mask|covered == ^uint64(0) {
		return fogCellDetail{}, true
	}
	d.mask &^= covered
	return d, false
}
