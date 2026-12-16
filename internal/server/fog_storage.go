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
)

type fogTile struct {
	fogCoord
	Bits []byte `json:"bits,omitempty"`
}

func (b *fogBlock) tile(c fogCoord) fogTile {
	full := true
	for _, row := range b.rows {
		if row != ^uint64(0) {
			full = false
			break
		}
	}
	t := fogTile{fogCoord: c}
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
	sheets map[fogAudience]fogSheet
	count  int
	dirty  bool
	used   time.Time
}

// Owned exclusively by the fog worker. Even a slow disk cannot block
// the game mutex or a connection's writer.
type fogStore struct {
	dir      string
	live     map[string]fogManifest
	loaded   map[string]*fogData
	counts   map[string]int
	usage    map[string]int
	retry    map[string]time.Time
	resident int
	version  uint64
}

func (fs *fogStore) path(key string) string { return filepath.Join(fs.dir, key+".fog") }

func (fs *fogStore) recount(key string, count int) {
	fs.usage[fs.live[key].campaign] += count - fs.counts[key]
	fs.counts[key] = count
}

func (fs *fogStore) reconcile(live map[string]fogManifest) error {
	prior := fs.live
	fs.live = live
	fs.retry = map[string]time.Time{}
	for key, d := range fs.loaded {
		if _, ok := live[key]; !ok {
			for _, sheet := range d.sheets {
				fs.resident -= len(sheet)
			}
			delete(fs.loaded, key)
			continue
		}
		for a, sheet := range d.sheets {
			if !live[key].floors[a.floor] {
				delete(d.sheets, a)
				fs.resident -= len(sheet)
				if !a.preview {
					d.count -= len(sheet)
					d.dirty = true
				}
			}
		}
	}
	fs.usage = map[string]int{}
	fs.counts = map[string]int{}
	for key, d := range fs.loaded {
		fs.recount(key, d.count)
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
		var count uint32
		err = binary.Read(file, binary.LittleEndian, &count)
		file.Close()
		if err != nil || count > fogSceneLimit {
			problems = append(problems, fmt.Errorf("invalid fog header %s", key))
			continue
		}
		fs.recount(key, int(count))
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
	var count uint32
	if err = binary.Read(file, binary.LittleEndian, &count); err != nil || count > fogSceneLimit {
		return fmt.Errorf("invalid fog header %s", key)
	}
	stream, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer stream.Close()
	decoder := json.NewDecoder(io.LimitReader(stream, 32<<20))
	manifest := fs.live[key]
	for i := uint32(0); i < count; i++ {
		var rec fogRecord
		if err := decoder.Decode(&rec); err != nil {
			return err
		}
		t := rec.Tile
		if len(t.Bits) != 0 && len(t.Bits) != 512 || rec.Viewer == "" {
			return fmt.Errorf("invalid fog tile %s", key)
		}
		if !manifest.floors[rec.Floor] {
			d.dirty = true
			continue
		}
		a := fogAudience{manifest.grid, rec.Viewer, rec.Floor, false}
		sheet := d.sheets[a]
		if sheet == nil {
			sheet = fogSheet{}
			d.sheets[a] = sheet
		}
		if len(sheet) >= fogFloorLimit || sheet[t.fogCoord] != nil {
			return fmt.Errorf("invalid fog index %s", key)
		}
		b := &fogBlock{version: fs.version}
		for j := range b.rows {
			if len(t.Bits) == 0 {
				b.rows[j] = ^uint64(0)
			} else {
				b.rows[j] = binary.LittleEndian.Uint64(t.Bits[j*8:])
			}
		}
		sheet[t.fogCoord] = b
		d.count++
	}
	if decoder.Decode(new(fogRecord)) != io.EOF {
		return fmt.Errorf("invalid fog checksum %s", key)
	}
	return nil
}

func (fs *fogStore) write(key string, d *fogData) error {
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
	err = binary.Write(buf, binary.LittleEndian, uint32(d.count))
	stream, _ := gzip.NewWriterLevel(buf, gzip.BestSpeed)
	encoder := json.NewEncoder(stream)
	for a, sheet := range d.sheets {
		if a.preview {
			continue
		}
		for coord, b := range sheet {
			if err != nil {
				break
			}
			err = encoder.Encode(fogRecord{a.viewer, a.floor, b.tile(coord)})
		}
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
