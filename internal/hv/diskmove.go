package hv

import (
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strings"
)

// DiskMove points one of a VM's disks somewhere else on the migration
// target: another directory (a different storage pool, or the same shared
// storage mounted at another path), or, for disks defined as a pool volume,
// another pool.
type DiskMove struct {
	// Path is the disk's new file path, for disks whose source is a file.
	Path string
	// Pool is the new pool name, for disks whose source is a pool volume.
	Pool string
}

// RewriteDisks points the disks named in moves (by target device, e.g.
// "vda") at their new place in domXML. Like StripSecLabels it edits the
// text in place, so the rest of the definition is sent exactly as libvirt
// wrote it. The bool reports whether anything changed.
func RewriteDisks(domXML string, moves map[string]DiskMove) (string, bool, error) {
	if len(moves) == 0 {
		return domXML, false, nil
	}
	type edit struct {
		from, to int64
		text     string
	}
	var edits []edit
	dec := xml.NewDecoder(strings.NewReader(domXML))
	depth := 0
	inDisk := -1 // depth of the open <disk>, -1 outside one
	var srcFrom, srcTo int64
	var dev string
	for {
		start := dec.InputOffset()
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", false, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			switch {
			case t.Name.Local == "disk" && inDisk < 0:
				inDisk, srcFrom, srcTo, dev = depth, -1, -1, ""
			case inDisk >= 0 && depth == inDisk+1 && t.Name.Local == "source":
				srcFrom, srcTo = start, dec.InputOffset()
			case inDisk >= 0 && depth == inDisk+1 && t.Name.Local == "target":
				for _, a := range t.Attr {
					if a.Name.Local == "dev" {
						dev = a.Value
					}
				}
			}
		case xml.EndElement:
			if inDisk >= 0 && depth == inDisk && t.Name.Local == "disk" {
				if mv, ok := moves[dev]; ok && srcFrom >= 0 {
					tag := domXML[srcFrom:srcTo]
					if nt := rewriteSourceTag(tag, mv); nt != tag {
						edits = append(edits, edit{srcFrom, srcTo, nt})
					}
				}
				inDisk = -1
			}
			depth--
		}
	}
	if len(edits) == 0 {
		return domXML, false, nil
	}
	var b strings.Builder
	last := int64(0)
	for _, e := range edits {
		b.WriteString(domXML[last:e.from])
		b.WriteString(e.text)
		last = e.to
	}
	b.WriteString(domXML[last:])
	return b.String(), true, nil
}

var (
	fileAttrRe = regexp.MustCompile(`\bfile=(['"])[^'"]*(['"])`)
	poolAttrRe = regexp.MustCompile(`\bpool=(['"])[^'"]*(['"])`)
)

// rewriteSourceTag replaces the file or pool attribute of a <source> start
// tag, keeping everything else (and self-closing or not) as it was.
func rewriteSourceTag(tag string, mv DiskMove) string {
	attr := func(re *regexp.Regexp, name, val string) string {
		return re.ReplaceAllLiteralString(tag, name+"='"+xmlAttrEscape(val)+"'")
	}
	switch {
	case mv.Path != "" && fileAttrRe.MatchString(tag):
		return attr(fileAttrRe, "file", mv.Path)
	case mv.Pool != "" && poolAttrRe.MatchString(tag):
		return attr(poolAttrRe, "pool", mv.Pool)
	}
	return tag
}

func xmlAttrEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return strings.ReplaceAll(b.String(), "'", "&#39;")
}
