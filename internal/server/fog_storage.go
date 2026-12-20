package server

import (
	"bufio"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"planar/internal/identity"
)

// Limits count uncompressed tiles, including cold scenes in a campaign.
// Disk usage is normally much smaller because rows are compressed together.
const (
	fogCampaignLimit = 65536
	fogResidentLimit = 131072
	fogDetailHeader  = 1 << 31
	fogFileLimit     = 64 << 20 // Uncompressed JSON.
)

type fogTile struct {
	fogCoord
	Bits   []byte `json:"bits,omitempty"`
	Detail []byte `json:"detail,omitempty"`
}

func (b *fogBlock) tile(c fogCoord) fogTile {
	full := true
	for _, row := range b.rows {
		if row != ^uint64(0) {
			full = false
			break
		}
	}
	t := fogTile{fogCoord: c, Detail: b.detail}
	if !full {
		t.Bits = make([]byte, 512)
		for i, row := range b.rows {
			binary.LittleEndian.PutUint64(t.Bits[i*8:], row)
		}
	}
	return t
}

type fogRecord struct {
	Viewer, Floor string
	Tile          fogTile
}

type fogManifest struct {
	grid     fogGrid
	campaign string
	floors   map[string]bool
}

type fogData struct {
	sheets       map[fogAudience]fogSheet
	count        int
	floorDetails map[fogAudience]int
	detailBytes  int // Persisted sheets only.
	dirty        bool
	used         time.Time
}

// Owned exclusively by the fog worker. Even a slow disk cannot block
// the game mutex or a connection's writer.
type fogStore struct {
	dir            string
	live           map[string]fogManifest
	loaded         map[string]*fogData
	counts         map[string]int
	usage          map[string]int
	retry          map[string]time.Time
	resident       int
	detailCounts   map[string]int
	detailUsage    map[string]int
	residentDetail int
	version        uint64
}

func (fs *fogStore) path(key string) string { return filepath.Join(fs.dir, key+".fog") }

func (fs *fogStore) recount(key string, count, detailBytes int) {
	campaign := fs.live[key].campaign
	fs.usage[campaign] += count - fs.counts[key]
	fs.counts[key] = count
	fs.detailUsage[campaign] += detailBytes - fs.detailCounts[key]
	fs.detailCounts[key] = detailBytes
}

func (fs *fogStore) releaseSheet(d *fogData, a fogAudience, sheet fogSheet) {
	delete(d.sheets, a)
	fs.resident -= len(sheet)
	size := d.floorDetails[a]
	delete(d.floorDetails, a)
	fs.residentDetail -= size
	if !a.preview {
		d.count -= len(sheet)
		d.detailBytes -= size
		d.dirty = true
	}
}

func readFogHeader(r io.Reader) (count, detailBytes int, err error) {
	var tiles, details uint32
	if err = binary.Read(r, binary.LittleEndian, &tiles); err != nil {
		return
	}
	if tiles&fogDetailHeader != 0 {
		tiles &^= fogDetailHeader
		if err = binary.Read(r, binary.LittleEndian, &details); err != nil {
			return
		}
	}
	if tiles > fogSceneLimit || details > fogSceneDetailLimit {
		return 0, 0, errors.New("invalid fog header")
	}
	return int(tiles), int(details), nil
}

func (fs *fogStore) reconcile(live map[string]fogManifest) error {
	prior := fs.live
	fs.live = live
	fs.retry = map[string]time.Time{}
	for key, d := range fs.loaded {
		if _, ok := live[key]; !ok {
			for a, sheet := range d.sheets {
				fs.releaseSheet(d, a, sheet)
			}
			delete(fs.loaded, key)
			continue
		}
		for a, sheet := range d.sheets {
			if !live[key].floors[a.floor] {
				fs.releaseSheet(d, a, sheet)
			}
		}
	}
	fs.usage = map[string]int{}
	fs.counts = map[string]int{}
	fs.detailUsage = map[string]int{}
	fs.detailCounts = map[string]int{}
	for key, d := range fs.loaded {
		fs.recount(key, d.count, d.detailBytes)
	}
	entries, err := os.ReadDir(fs.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var problems []error
	for _, entry := range entries {
		name := entry.Name()
		key := strings.TrimSuffix(strings.TrimSuffix(name, ".tmp"), ".fog")
		if !identity.ValidHex(key, 16) || entry.IsDir() || name != key+".fog" && name != key+".fog.tmp" {
			continue
		}
		path := filepath.Join(fs.dir, name)
		if _, ok := live[key]; !ok || strings.HasSuffix(name, ".tmp") {
			if err := os.Remove(path); err != nil {
				problems = append(problems, err)
			}
			continue
		}
		if fs.loaded[key] != nil {
			continue
		}
		file, err := os.Open(path)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		count, detailBytes, err := readFogHeader(file)
		file.Close()
		if err != nil {
			problems = append(problems, fmt.Errorf("invalid fog header %s", key))
			continue
		}
		fs.recount(key, count, detailBytes)
	}
	// A cold file also needs pruning when a floor is deleted.
	for key, m := range live {
		if fs.counts[key] == 0 || fs.loaded[key] != nil {
			continue
		}
		for floor := range prior[key].floors {
			if !m.floors[floor] {
				if _, err := fs.load(key, time.Now()); err != nil {
					problems = append(problems, err)
				}
				break
			}
		}
	}
	return errors.Join(problems...)
}

func (fs *fogStore) read(key string, d *fogData) error {
	file, err := os.Open(fs.path(key))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	count, detailBytes, err := readFogHeader(file)
	if err != nil {
		return fmt.Errorf("invalid fog header %s", key)
	}
	stream, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer stream.Close()
	limited := &io.LimitedReader{R: stream, N: fogFileLimit + 1}
	decoder := json.NewDecoder(limited)
	manifest := fs.live[key]
	for i := 0; i < count; i++ {
		var rec fogRecord
		if err := decoder.Decode(&rec); err != nil {
			return err
		}
		if err := fs.addRecord(d, key, manifest, rec, &detailBytes); err != nil {
			return err
		}
	}
	if decoder.Decode(new(fogRecord)) != io.EOF || limited.N == 0 || detailBytes != 0 {
		return fmt.Errorf("invalid fog checksum %s", key)
	}
	return nil
}

type fogFileWriter struct {
	io.Writer
	remaining int
}

func (w *fogFileWriter) Write(data []byte) (int, error) {
	if len(data) > w.remaining {
		return 0, errors.New("fog file size limit")
	}
	n, err := w.Writer.Write(data)
	w.remaining -= n
	return n, err
}

func (fs *fogStore) write(key string, d *fogData) error {
	if d.count > fogSceneLimit || d.detailBytes > fogSceneDetailLimit {
		return errors.New("fog scene storage limit")
	}
	if err := os.MkdirAll(fs.dir, 0700); err != nil {
		return err
	}
	path := fs.path(key)
	file, err := os.OpenFile(path+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(path + ".tmp")
	buf := bufio.NewWriter(file)
	header := uint32(d.count)
	if d.detailBytes > 0 {
		header |= fogDetailHeader
	}
	err = binary.Write(buf, binary.LittleEndian, header)
	if err == nil && d.detailBytes > 0 {
		err = binary.Write(buf, binary.LittleEndian, uint32(d.detailBytes))
	}
	stream, _ := gzip.NewWriterLevel(buf, gzip.BestSpeed)
	encoder := json.NewEncoder(&fogFileWriter{Writer: stream, remaining: fogFileLimit})
	count, detailBytes := 0, 0
	for a, sheet := range d.sheets {
		if a.preview {
			continue
		}
		if len(sheet) > fogFloorLimit {
			err = errors.New("fog floor tile limit")
			break
		}
		floorBytes := 0
		for coord, b := range sheet {
			if err != nil {
				break
			}
			tile := b.tile(coord)
			if err = validateFogDetail(tile.Detail, tile.Bits); err != nil {
				break
			}
			count++
			floorBytes += len(tile.Detail)
			if floorBytes > fogFloorDetailLimit || count > d.count || detailBytes+floorBytes > d.detailBytes {
				err = errors.New("fog sheet exceeds storage budget")
				break
			}
			err = encoder.Encode(fogRecord{a.viewer, a.floor, tile})
		}
		detailBytes += floorBytes
		if err != nil {
			break
		}
	}
	if err == nil && (count != d.count || detailBytes != d.detailBytes) {
		err = errors.New("fog storage counts do not match")
	}
	err = errors.Join(err, stream.Close(), buf.Flush())
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err = os.Rename(path+".tmp", path); err != nil {
		return err
	}
	d.dirty = false
	return nil
}

func (fs *fogStore) addRecord(d *fogData, key string, manifest fogManifest, rec fogRecord, detailBytes *int) error {
	t := rec.Tile
	if len(t.Bits) != 0 && len(t.Bits) != 512 || rec.Viewer == "" || validateFogDetail(t.Detail, t.Bits) != nil {
		return fmt.Errorf("invalid fog tile %s", key)
	}
	*detailBytes -= len(t.Detail)
	if *detailBytes < 0 {
		return fmt.Errorf("invalid fog detail size %s", key)
	}
	if !manifest.floors[rec.Floor] {
		d.dirty = true
		return nil
	}
	a := fogAudience{manifest.grid, rec.Viewer, rec.Floor, false}
	if len(t.Detail) > 0 {
		if d.floorDetails == nil {
			d.floorDetails = make(map[fogAudience]int)
		}
		d.floorDetails[a] += len(t.Detail)
		if d.floorDetails[a] > fogFloorDetailLimit {
			return fmt.Errorf("fog floor detail limit %s", key)
		}
	}
	sheet := d.sheets[a]
	if sheet == nil {
		sheet = fogSheet{}
		d.sheets[a] = sheet
	}
	if len(sheet) >= fogFloorLimit || sheet[t.fogCoord] != nil {
		return fmt.Errorf("invalid fog index %s", key)
	}
	b := &fogBlock{version: fs.version, detail: t.Detail}
	for j := range b.rows {
		if len(t.Bits) == 0 {
			b.rows[j] = ^uint64(0)
		} else {
			b.rows[j] = binary.LittleEndian.Uint64(t.Bits[j*8:])
		}
	}
	sheet[t.fogCoord] = b
	d.count++
	d.detailBytes += len(t.Detail)
	return nil
}
