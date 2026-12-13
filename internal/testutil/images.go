package testutil

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func PipelinePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), 150, uint8(30 + (x+y)%220)})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func AssertNoPartialAssets(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, "assets"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("partial assets remain: %v", entries)
	}
}

// Fixture generation is streamed too, and is outside the measured server.
type pngChunks struct{ io.Writer }

func (p pngChunks) Write(b []byte) (int, error) { return len(b), pngChunk(p.Writer, "IDAT", b) }

func pngChunk(w io.Writer, kind string, b []byte) error {
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(b)))
	if _, err := w.Write(size[:]); err != nil {
		return err
	}
	if _, err := io.WriteString(w, kind); err != nil {
		return err
	}
	if _, err := w.Write(b); err != nil {
		return err
	}
	h := crc32.NewIEEE()
	io.WriteString(h, kind)
	h.Write(b)
	binary.BigEndian.PutUint32(size[:], h.Sum32())
	_, err := w.Write(size[:])
	return err
}

func ProfilePNG(path string, width, height, depth int) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	f.Write([]byte{137, 80, 78, 71, 13, 10, 26, 10})
	var header [13]byte
	binary.BigEndian.PutUint32(header[0:4], uint32(width))
	binary.BigEndian.PutUint32(header[4:8], uint32(height))
	header[8] = byte(depth)
	header[9] = 6
	if err = pngChunk(f, "IHDR", header[:]); err != nil {
		return err
	}
	z, err := zlib.NewWriterLevel(pngChunks{f}, zlib.BestSpeed)
	if err != nil {
		return err
	}
	step := 4 * depth / 8
	row := make([]byte, 1+width*step)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			values := [4]byte{byte(x / 32), byte(y / 32), byte((x + y) / 64), byte(127 + (x/64%2)*128)}
			for c, v := range values {
				offset := 1 + x*step + c*depth/8
				row[offset] = v
				if depth == 16 {
					row[offset+1] = v
				}
			}
		}
		if _, err = z.Write(row); err != nil {
			return err
		}
	}
	if err = z.Close(); err != nil {
		return err
	}
	return pngChunk(f, "IEND", nil)
}
