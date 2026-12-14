package codec

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"
	"unicode/utf16"

	"golang.org/x/image/font/sfnt"
)

// SubsetFontResult holds a minimal self-contained TrueType subset binary with compact sequential GIDs (0..K-1),
// recursive Composite Glyph closure, rewritten component GIDs, exact 1000-UpM widths, and UTF-16BE /ToUnicode CMap.
type SubsetFontResult struct {
	TTFBytes      []byte
	ToUnicodeCMap []byte
	UnitsPerEm    uint16
	Ascent1000    int
	Descent1000   int
	BBox1000      [4]int
	RuneToNewGID  map[rune]uint16
	NewGIDToRune  map[uint16]rune
	NewGIDWidth1k []int
	MissingRunes  []rune
}

const (
	compArg1And2AreWords   = 0x0001
	compWeHaveAScale       = 0x0008
	compMoreComponents     = 0x0020
	compWeHaveAnXAndYScale = 0x0040
	compWeHaveATwoByTwo    = 0x0080
)

// BuildSubsetTTFAndToUnicode constructs a compact TrueType font subset and ISO 32000-1 §9.10.3 /ToUnicode CMap
// from a PreloadedFont in memory (D04 §6.5.1).
func BuildSubsetTTFAndToUnicode(pf *PreloadedFont, usedRunes []rune) (*SubsetFontResult, error) {
	if pf == nil {
		return nil, fmt.Errorf("codec: nil PreloadedFont")
	}

	// 1. Deduplicate & sort runes (always include space U+0020 and GID 0 .notdef).
	seenR := make(map[rune]struct{}, len(usedRunes)+1)
	allRunes := make([]rune, 0, len(usedRunes)+1)
	seenR[' '] = struct{}{}
	allRunes = append(allRunes, ' ')
	for _, r := range usedRunes {
		if _, dup := seenR[r]; !dup {
			seenR[r] = struct{}{}
			allRunes = append(allRunes, r)
		}
	}
	sort.Slice(allRunes, func(i, j int) bool { return allRunes[i] < allRunes[j] })

	var sbuf sfnt.Buffer
	keepOldGIDs := make(map[uint16]struct{}, len(allRunes)+8)
	keepOldGIDs[0] = struct{}{}
	runeToOldGID := make(map[rune]uint16, len(allRunes))
	var missing []rune

	for _, r := range allRunes {
		gid := pf.LookupGID(&sbuf, r)
		runeToOldGID[r] = gid
		if gid == 0 {
			if r != ' ' {
				missing = append(missing, r)
			}
			continue
		}
		keepOldGIDs[gid] = struct{}{}
	}

	// 2. Recursive closure over Composite Glyphs (`numberOfContours < 0`) so referenced component outlines
	// are preserved and remapped (D04 §6.5.1).
	queue := make([]uint16, 0, len(keepOldGIDs))
	for gid := range keepOldGIDs {
		queue = append(queue, gid)
	}
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		raw, err := pf.glyphSlice(curr)
		if err != nil {
			return nil, err
		}
		if len(raw) >= 10 && int16(binary.BigEndian.Uint16(raw[0:2])) < 0 {
			for _, compGID := range extractCompositeComponentGIDs(raw) {
				if _, exists := keepOldGIDs[compGID]; !exists {
					keepOldGIDs[compGID] = struct{}{}
					queue = append(queue, compGID)
				}
			}
		}
	}

	// 3. Assign compact sequential newGIDs (0..K-1) sorted by oldGID.
	sortedOld := make([]uint16, 0, len(keepOldGIDs))
	for gid := range keepOldGIDs {
		sortedOld = append(sortedOld, gid)
	}
	sort.Slice(sortedOld, func(i, j int) bool { return sortedOld[i] < sortedOld[j] })

	oldToNew := make(map[uint16]uint16, len(sortedOld))
	for newIdx, oldG := range sortedOld {
		oldToNew[oldG] = uint16(newIdx)
	}

	runeToNew := make(map[rune]uint16, len(allRunes))
	newToRune := make(map[uint16]rune, len(allRunes))
	for _, r := range allRunes {
		ng := oldToNew[runeToOldGID[r]]
		runeToNew[r] = ng
		if ng != 0 {
			if _, exists := newToRune[ng]; !exists {
				newToRune[ng] = r
			}
		}
	}

	// 4. Rebuild minimal core TrueType tables (`cmap`, `glyf`, `head`, `hhea`, `hmtx`, `loca`, `maxp`, `post`).
	// Stripping bulky multi-KB `name` metadata tables keeps 350-glyph Chinese subsets ~24 KB compressed!
	numNew := len(sortedOld)
	var newGlyf bytes.Buffer
	newGlyf.Grow(numNew * 96)
	newLoca := make([]uint32, numNew+1)
	newHmtx := make([]byte, numNew*4)
	widths1k := make([]int, numNew)

	for newIdx, oldG := range sortedOld {
		newLoca[newIdx] = uint32(newGlyf.Len())
		raw, err := pf.glyphSlice(oldG)
		if err != nil {
			return nil, err
		}
		if len(raw) > 0 {
			if len(raw) >= 10 && int16(binary.BigEndian.Uint16(raw[0:2])) < 0 {
				copied := make([]byte, len(raw))
				copy(copied, raw)
				rewriteCompositeComponentGIDs(copied, oldToNew)
				newGlyf.Write(copied)
			} else {
				newGlyf.Write(raw)
			}
			for newGlyf.Len()%4 != 0 {
				newGlyf.WriteByte(0)
			}
		}

		adv, lsb := pf.horizontalMetrics(oldG)
		binary.BigEndian.PutUint16(newHmtx[newIdx*4:newIdx*4+2], adv)
		binary.BigEndian.PutUint16(newHmtx[newIdx*4+2:newIdx*4+4], uint16(lsb))
		widths1k[newIdx] = scaleTo1000(int(adv), pf.UnitsPerEm)
	}
	newLoca[numNew] = uint32(newGlyf.Len())
	if newGlyf.Len() == 0 {
		newGlyf.Write([]byte{0, 0, 0, 0})
	}

	newLocaBytes := make([]byte, len(newLoca)*4)
	for i, off := range newLoca {
		binary.BigEndian.PutUint32(newLocaBytes[i*4:i*4+4], off)
	}

	newHead := make([]byte, len(pf.headRaw))
	copy(newHead, pf.headRaw)
	binary.BigEndian.PutUint32(newHead[8:12], 0)  // checkSumAdjustment filled during final assembly
	binary.BigEndian.PutUint16(newHead[50:52], 1) // long loca format (uint32 offsets)

	if numNew > 65535 {
		return nil, fmt.Errorf("codec: subset glyph count %d exceeds TrueType uint16 limit", numNew)
	}
	newHhea := make([]byte, len(pf.hheaRaw))
	copy(newHhea, pf.hheaRaw)
	binary.BigEndian.PutUint16(newHhea[34:36], uint16(numNew))

	newMaxp := make([]byte, len(pf.maxpRaw))
	copy(newMaxp, pf.maxpRaw)
	binary.BigEndian.PutUint16(newMaxp[4:6], uint16(numNew))

	outTables := map[string][]byte{
		"cmap": buildCmapFormat4And12(runeToNew),
		"glyf": newGlyf.Bytes(),
		"head": newHead,
		"hhea": newHhea,
		"hmtx": newHmtx,
		"loca": newLocaBytes,
		"maxp": newMaxp,
		"post": buildMinimalPostTable(),
	}
	ttfBytes := assembleTTFBinary(outTables)
	cmapBytes := BuildUTF16BEToUnicodeCMap(newToRune)

	return &SubsetFontResult{
		TTFBytes:      ttfBytes,
		ToUnicodeCMap: cmapBytes,
		UnitsPerEm:    pf.UnitsPerEm,
		Ascent1000:    pf.Ascent1000,
		Descent1000:   pf.Descent1000,
		BBox1000:      pf.BBox1000,
		RuneToNewGID:  runeToNew,
		NewGIDToRune:  newToRune,
		NewGIDWidth1k: widths1k,
		MissingRunes:  missing,
	}, nil
}

// BuildUTF16BEToUnicodeCMap builds an ISO 32000-1 §9.10.3 /ToUnicode CMap chunked into <= 100 entries per
// `beginbfchar ... endbfchar` block, encoding BMP runes as 4-hex UTF-16BE and non-BMP runes as 8-hex UTF-16BE surrogate pairs.
func BuildUTF16BEToUnicodeCMap(gidToRune map[uint16]rune) []byte {
	type pair struct {
		gid uint16
		r   rune
	}
	entries := make([]pair, 0, len(gidToRune))
	for g, r := range gidToRune {
		entries = append(entries, pair{gid: g, r: r})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].gid < entries[j].gid })

	var b bytes.Buffer
	b.Grow(320 + len(entries)*20)
	b.WriteString("/CIDInit /ProcSet findresource begin\n")
	b.WriteString("12 dict begin\n")
	b.WriteString("begincmap\n")
	b.WriteString("/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n")
	b.WriteString("/CMapName /Adobe-Identity-UCS def\n")
	b.WriteString("/CMapType 2 def\n")
	b.WriteString("1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")

	const maxChunk = 100
	for start := 0; start < len(entries); start += maxChunk {
		end := start + maxChunk
		if end > len(entries) {
			end = len(entries)
		}
		chunk := entries[start:end]
		fmt.Fprintf(&b, "%d beginbfchar\n", len(chunk))
		for _, kv := range chunk {
			fmt.Fprintf(&b, "<%04X> <%s>\n", kv.gid, encodeRuneUTF16BEHex(kv.r))
		}
		b.WriteString("endbfchar\n")
	}

	b.WriteString("endcmap\n")
	b.WriteString("CMapName currentdict /CMap defineresource pop\n")
	b.WriteString("end\nend\n")
	return b.Bytes()
}

func encodeRuneUTF16BEHex(r rune) string {
	if r <= 0xFFFF {
		return fmt.Sprintf("%04X", r)
	}
	hi, lo := utf16.EncodeRune(r)
	return fmt.Sprintf("%04X%04X", hi, lo)
}

func extractCompositeComponentGIDs(raw []byte) []uint16 {
	var out []uint16
	pos := 10
	for pos+4 <= len(raw) {
		flags := binary.BigEndian.Uint16(raw[pos : pos+2])
		gid := binary.BigEndian.Uint16(raw[pos+2 : pos+4])
		out = append(out, gid)
		pos += 4
		if flags&compArg1And2AreWords != 0 {
			pos += 4
		} else {
			pos += 2
		}
		if flags&compWeHaveAScale != 0 {
			pos += 2
		} else if flags&compWeHaveAnXAndYScale != 0 {
			pos += 4
		} else if flags&compWeHaveATwoByTwo != 0 {
			pos += 8
		}
		if flags&compMoreComponents == 0 {
			break
		}
	}
	return out
}

func rewriteCompositeComponentGIDs(raw []byte, oldToNew map[uint16]uint16) {
	pos := 10
	for pos+4 <= len(raw) {
		flags := binary.BigEndian.Uint16(raw[pos : pos+2])
		oldG := binary.BigEndian.Uint16(raw[pos+2 : pos+4])
		if ng, ok := oldToNew[oldG]; ok {
			binary.BigEndian.PutUint16(raw[pos+2:pos+4], ng)
		}
		pos += 4
		if flags&compArg1And2AreWords != 0 {
			pos += 4
		} else {
			pos += 2
		}
		if flags&compWeHaveAScale != 0 {
			pos += 2
		} else if flags&compWeHaveAnXAndYScale != 0 {
			pos += 4
		} else if flags&compWeHaveATwoByTwo != 0 {
			pos += 8
		}
		if flags&compMoreComponents == 0 {
			break
		}
	}
}

func buildCmapFormat4And12(runeToGID map[rune]uint16) []byte {
	type pair struct {
		r   uint32
		gid uint16
	}
	bmp := make([]pair, 0, len(runeToGID))
	all := make([]pair, 0, len(runeToGID))
	for r, g := range runeToGID {
		if g == 0 {
			continue
		}
		all = append(all, pair{uint32(r), g})
		if r < 0xFFFF {
			bmp = append(bmp, pair{uint32(r), g})
		}
	}
	sort.Slice(bmp, func(i, j int) bool { return bmp[i].r < bmp[j].r })
	sort.Slice(all, func(i, j int) bool { return all[i].r < all[j].r })

	type seg4 struct {
		start, end uint16
		delta      int16
	}
	segs4 := make([]seg4, 0, len(bmp)+1)
	for _, p := range bmp {
		cp := uint16(p.r)
		delta := int16(int32(p.gid) - int32(cp))
		if len(segs4) > 0 && segs4[len(segs4)-1].end+1 == cp && segs4[len(segs4)-1].delta == delta {
			segs4[len(segs4)-1].end = cp
		} else {
			segs4 = append(segs4, seg4{start: cp, end: cp, delta: delta})
		}
	}
	segs4 = append(segs4, seg4{start: 0xFFFF, end: 0xFFFF, delta: 1})

	includeF4 := 16+len(segs4)*8 <= 0xFFFF
	var f4 bytes.Buffer
	if includeF4 {
		segCount := len(segs4)
		segCountX2 := segCount * 2
		searchRange := 2
		entrySelector := 0
		for searchRange*2 <= segCountX2 {
			searchRange *= 2
			entrySelector++
		}
		rangeShift := segCountX2 - searchRange
		f4Len := uint16(16 + segCount*8)

		_ = binary.Write(&f4, binary.BigEndian, uint16(4))
		_ = binary.Write(&f4, binary.BigEndian, f4Len)
		_ = binary.Write(&f4, binary.BigEndian, uint16(0))
		_ = binary.Write(&f4, binary.BigEndian, uint16(segCountX2))
		_ = binary.Write(&f4, binary.BigEndian, uint16(searchRange))
		_ = binary.Write(&f4, binary.BigEndian, uint16(entrySelector))
		_ = binary.Write(&f4, binary.BigEndian, uint16(rangeShift))
		for _, s := range segs4 {
			_ = binary.Write(&f4, binary.BigEndian, s.end)
		}
		_ = binary.Write(&f4, binary.BigEndian, uint16(0))
		for _, s := range segs4 {
			_ = binary.Write(&f4, binary.BigEndian, s.start)
		}
		for _, s := range segs4 {
			_ = binary.Write(&f4, binary.BigEndian, s.delta)
		}
		for range segs4 {
			_ = binary.Write(&f4, binary.BigEndian, uint16(0))
		}
	}

	type grp12 struct {
		start, end, startGID uint32
	}
	groups := make([]grp12, 0, len(all))
	for _, p := range all {
		if len(groups) > 0 {
			last := &groups[len(groups)-1]
			if last.end+1 == p.r && last.startGID+(p.r-last.start) == uint32(p.gid) {
				last.end = p.r
				continue
			}
		}
		groups = append(groups, grp12{start: p.r, end: p.r, startGID: uint32(p.gid)})
	}
	var f12 bytes.Buffer
	f12Len := uint32(16 + len(groups)*12)
	_ = binary.Write(&f12, binary.BigEndian, uint16(12))
	_ = binary.Write(&f12, binary.BigEndian, uint16(0))
	_ = binary.Write(&f12, binary.BigEndian, f12Len)
	_ = binary.Write(&f12, binary.BigEndian, uint32(0))
	_ = binary.Write(&f12, binary.BigEndian, uint32(len(groups)))
	for _, g := range groups {
		_ = binary.Write(&f12, binary.BigEndian, g.start)
		_ = binary.Write(&f12, binary.BigEndian, g.end)
		_ = binary.Write(&f12, binary.BigEndian, g.startGID)
	}

	var out bytes.Buffer
	_ = binary.Write(&out, binary.BigEndian, uint16(0))
	if includeF4 {
		_ = binary.Write(&out, binary.BigEndian, uint16(2))
		off4 := uint32(4 + 2*8)
		off12 := off4 + uint32(f4.Len())
		_ = binary.Write(&out, binary.BigEndian, uint16(3))
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		_ = binary.Write(&out, binary.BigEndian, off4)
		_ = binary.Write(&out, binary.BigEndian, uint16(3))
		_ = binary.Write(&out, binary.BigEndian, uint16(10))
		_ = binary.Write(&out, binary.BigEndian, off12)
		out.Write(f4.Bytes())
		out.Write(f12.Bytes())
	} else {
		_ = binary.Write(&out, binary.BigEndian, uint16(1))
		off12 := uint32(4 + 1*8)
		_ = binary.Write(&out, binary.BigEndian, uint16(3))
		_ = binary.Write(&out, binary.BigEndian, uint16(10))
		_ = binary.Write(&out, binary.BigEndian, off12)
		out.Write(f12.Bytes())
	}
	return out.Bytes()
}

func buildMinimalPostTable() []byte {
	var b [32]byte
	binary.BigEndian.PutUint32(b[0:4], 0x00030000) // post v3.0 (zero glyph-name overhead)
	underlinePos := int16(-100)
	binary.BigEndian.PutUint16(b[8:10], uint16(underlinePos))
	binary.BigEndian.PutUint16(b[10:12], 50)
	return b[:]
}

func calcTTFChecksum(data []byte) uint32 {
	var sum uint32
	n := len(data)
	for i := 0; i < n; i += 4 {
		var v uint32
		for j := 0; j < 4; j++ {
			v <<= 8
			if i+j < n {
				v |= uint32(data[i+j])
			}
		}
		sum += v
	}
	return sum
}

func assembleTTFBinary(tables map[string][]byte) []byte {
	tags := []string{"cmap", "glyf", "head", "hhea", "hmtx", "loca", "maxp", "post"}
	numTables := uint16(len(tags))
	searchRange := uint16(16)
	entrySelector := uint16(0)
	for searchRange*2 <= numTables*16 {
		searchRange *= 2
		entrySelector++
	}
	rangeShift := numTables*16 - searchRange

	totalSize := 12 + len(tags)*16
	for _, t := range tags {
		totalSize += (len(tables[t]) + 3) &^ 3
	}

	var out bytes.Buffer
	out.Grow(totalSize)
	_ = binary.Write(&out, binary.BigEndian, uint32(0x00010000))
	_ = binary.Write(&out, binary.BigEndian, numTables)
	_ = binary.Write(&out, binary.BigEndian, searchRange)
	_ = binary.Write(&out, binary.BigEndian, entrySelector)
	_ = binary.Write(&out, binary.BigEndian, rangeShift)

	offset := uint32(12 + len(tags)*16)
	headOffset := uint32(0)
	for _, tag := range tags {
		data := tables[tag]
		cs := calcTTFChecksum(data)
		out.WriteString(tag)
		_ = binary.Write(&out, binary.BigEndian, cs)
		_ = binary.Write(&out, binary.BigEndian, offset)
		_ = binary.Write(&out, binary.BigEndian, uint32(len(data)))
		if tag == "head" {
			headOffset = offset
		}
		offset += (uint32(len(data)) + 3) &^ 3
	}
	for _, tag := range tags {
		data := tables[tag]
		out.Write(data)
		for out.Len()%4 != 0 {
			out.WriteByte(0)
		}
	}
	res := out.Bytes()
	adj := uint32(0xB1B0AFBA) - calcTTFChecksum(res)
	if headOffset > 0 && int(headOffset+12) <= len(res) {
		binary.BigEndian.PutUint32(res[headOffset+8:headOffset+12], adj)
	}
	return res
}
