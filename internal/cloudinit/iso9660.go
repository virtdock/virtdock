package cloudinit

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
)

// A minimal ISO 9660 writer for the NoCloud seed: one directory with a few
// small files, labelled "cidata". Besides the plain ISO 9660 names (upper
// case, "USER_DATA.;1") it writes a Joliet tree, which keeps the real names
// ("user-data"): Linux, FreeBSD, Windows (cloudbase-init) and Talos read
// those. cloud-localds and genisoimage -J build the same kind of image.

const sector = 2048

type isoFile struct {
	name string
	data []byte
}

// buildISO returns an ISO image with files in its root directory.
func buildISO(label string, files []isoFile, now time.Time) ([]byte, error) {
	if len(files) == 0 {
		return nil, fmt.Errorf("no files")
	}
	files = append([]isoFile(nil), files...)
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })

	// Fixed layout: system area, PVD, Joliet SVD, terminator, four path
	// tables, two root directories, then the file data.
	const (
		pvdAt, svdAt, termAt                 = 16, 17, 18
		lPathAt, mPathAt, jlPathAt, jmPathAt = 19, 20, 21, 22
		rootAt, jrootAt                      = 23, 24
		dataAt                               = 25
	)
	locs := make([]uint32, len(files))
	next := uint32(dataAt)
	for i, f := range files {
		locs[i] = next
		next += uint32((len(f.data) + sector - 1) / sector) // #nosec G115 -- seed files are a few KiB
	}
	total := next

	root := dirSector(rootAt, files, locs, now, isoName)
	jroot := dirSector(jrootAt, files, locs, now, jolietName)
	if len(root) > sector || len(jroot) > sector {
		return nil, fmt.Errorf("too many files for one directory sector")
	}

	img := make([]byte, int(total)*sector)
	put := func(at uint32, b []byte) { copy(img[int(at)*sector:], b) }
	put(pvdAt, volumeDescriptor(1, label, total, lPathAt, mPathAt, rootAt, now))
	put(svdAt, volumeDescriptor(2, label, total, jlPathAt, jmPathAt, jrootAt, now))
	put(termAt, append([]byte{255}, []byte("CD001\x01")...))
	put(lPathAt, pathTable(rootAt, binary.LittleEndian))
	put(mPathAt, pathTable(rootAt, binary.BigEndian))
	put(jlPathAt, pathTable(jrootAt, binary.LittleEndian))
	put(jmPathAt, pathTable(jrootAt, binary.BigEndian))
	put(rootAt, root)
	put(jrootAt, jroot)
	for i, f := range files {
		put(locs[i], f.data)
	}
	return img, nil
}

// isoName is the plain ISO 9660 name: d-characters only, with a version.
func isoName(n string) []byte {
	up := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		}
		return '_'
	}, n)
	return []byte(up + ".;1")
}

// jolietName is the name in UCS-2, big-endian.
func jolietName(n string) []byte { return ucs2(n) }

func ucs2(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.BigEndian.PutUint16(b[2*i:], c)
	}
	return b
}

func dirSector(self uint32, files []isoFile, locs []uint32, now time.Time, name func(string) []byte) []byte {
	var b bytes.Buffer
	b.Write(dirRecord([]byte{0}, self, sector, true, now)) // "."
	b.Write(dirRecord([]byte{1}, self, sector, true, now)) // ".." of the root is the root
	for i, f := range files {
		b.Write(dirRecord(name(f.name), locs[i], uint32(len(f.data)), false, now)) // #nosec G115 -- seed files are a few KiB
	}
	return b.Bytes()
}

func dirRecord(name []byte, loc, size uint32, dir bool, now time.Time) []byte {
	n := 33 + len(name)
	if n%2 == 1 {
		n++
	}
	r := make([]byte, n)
	r[0] = byte(n) // #nosec G115 -- 33 + a seed file name: well under 255
	both32(r[2:], loc)
	both32(r[10:], size)
	recDate(r[18:], now)
	if dir {
		r[25] = 2
	}
	both16(r[28:], 1)
	r[32] = byte(len(name)) // #nosec G115 -- seed file names are a few characters
	copy(r[33:], name)
	return r
}

func volumeDescriptor(typ byte, label string, total, lPath, mPath, root uint32, now time.Time) []byte {
	d := make([]byte, sector)
	d[0] = typ
	copy(d[1:], "CD001")
	d[6] = 1
	joliet := typ == 2
	text := func(off, size int, s string) {
		if joliet {
			b := ucs2(s)
			for i := 0; i+1 < size; i += 2 {
				d[off+i], d[off+i+1] = 0, ' '
			}
			copy(d[off:off+size], b)
			return
		}
		for i := 0; i < size; i++ {
			d[off+i] = ' '
		}
		copy(d[off:off+size], s)
	}
	text(8, 32, "")       // system identifier
	text(40, 32, label)   // volume identifier
	both32(d[80:], total) // volume space size
	if joliet {
		copy(d[88:], "%/E") // UCS-2 level 3
	}
	both16(d[120:], 1)      // volume set size
	both16(d[124:], 1)      // volume sequence number
	both16(d[128:], sector) // logical block size
	both32(d[132:], 10)     // path table size: the root's entry
	binary.LittleEndian.PutUint32(d[140:], lPath)
	binary.BigEndian.PutUint32(d[148:], mPath)
	copy(d[156:], dirRecord([]byte{0}, root, sector, true, now))
	text(190, 128, "")         // volume set
	text(318, 128, "")         // publisher
	text(446, 128, "")         // data preparer
	text(574, 128, "VIRTDOCK") // application
	text(702, 37, "")
	text(739, 37, "")
	text(776, 37, "")
	decDate(d[813:], now)         // created
	decDate(d[830:], now)         // modified
	decDate(d[847:], time.Time{}) // expires: never
	decDate(d[864:], time.Time{}) // effective: now
	d[881] = 1                    // file structure version
	return d
}

func pathTable(root uint32, order binary.ByteOrder) []byte {
	p := make([]byte, 10)
	p[0] = 1 // length of the directory identifier
	order.PutUint32(p[2:], root)
	order.PutUint16(p[6:], 1) // parent: itself
	return p
}

func both16(b []byte, v uint16) {
	binary.LittleEndian.PutUint16(b, v)
	binary.BigEndian.PutUint16(b[2:], v)
}

func both32(b []byte, v uint32) {
	binary.LittleEndian.PutUint32(b, v)
	binary.BigEndian.PutUint32(b[4:], v)
}

// recDate writes the 7-byte date of a directory record, in UTC.
func recDate(b []byte, t time.Time) {
	t = t.UTC()
	b[0] = byte(t.Year() - 1900) // #nosec G115 -- years 1900..2155
	b[1] = byte(t.Month())       // #nosec G115 -- 1..12
	b[2] = byte(t.Day())         // #nosec G115 -- 1..31
	b[3] = byte(t.Hour())        // #nosec G115 -- 0..23
	b[4] = byte(t.Minute())      // #nosec G115 -- 0..59
	b[5] = byte(t.Second())      // #nosec G115 -- 0..59
	b[6] = 0
}

// decDate writes the 17-byte date of a volume descriptor; the zero time
// is "not specified".
func decDate(b []byte, t time.Time) {
	if t.IsZero() {
		copy(b, "0000000000000000")
		b[16] = 0
		return
	}
	t = t.UTC()
	copy(b, fmt.Sprintf("%04d%02d%02d%02d%02d%02d00", t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second()))
	b[16] = 0
}
