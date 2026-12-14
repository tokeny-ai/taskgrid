package codec

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"fmt"
	"io"
	"sync"

	"golang.org/x/image/font/sfnt"
)

// Embedded SIL OFL-1.1 Chinese + Latin subset TrueType fonts and license text (TKG-DOC-03 §3 & D04 §6.5.1).
var (
	//go:embed assets/tkg_sans_regular.ttf.gz
	embeddedSansRegularGZ []byte

	//go:embed assets/tkg_sans_bold.ttf.gz
	embeddedSansBoldGZ []byte

	//go:embed assets/OFL.txt
	EmbeddedFontLicenseOFL string
)

// PreloadedFont caches the once-decompressed read-only TrueType tables and thread-safe rune->GID lookup map,
// enabling concurrent zero-I/O PDF generation across all tenants (D04 §9.2).
type PreloadedFont struct {
	Name             string
	Bold             bool
	Parsed           *sfnt.Font
	UnitsPerEm       uint16
	Ascent1000       int
	Descent1000      int
	BBox1000         [4]int
	headRaw          []byte
	hheaRaw          []byte
	maxpRaw          []byte
	hmtxRaw          []byte
	glyfRaw          []byte
	locaOffsets      []uint32
	origNumGlyphs    int
	origNumHMetrics  int

	gidMu    sync.RWMutex
	gidCache map[rune]uint16
}

// FontRegistry holds the singleton Regular and Bold preloaded fonts.
type FontRegistry struct {
	Regular *PreloadedFont
	Bold    *PreloadedFont
}

var (
	defaultFontsOnce sync.Once
	defaultFonts     *FontRegistry
	defaultFontsErr  error
)

// DefaultFonts decompresses and parses the embedded Regular & Bold `.ttf.gz` assets exactly once.
func DefaultFonts() (*FontRegistry, error) {
	defaultFontsOnce.Do(func() {
		reg, err := loadPreloadedFontFromGZ("TKGSans-Regular", false, embeddedSansRegularGZ)
		if err != nil {
			defaultFontsErr = fmt.Errorf("codec: load regular font: %w", err)
			return
		}
		bold, err := loadPreloadedFontFromGZ("TKGSans-Bold", true, embeddedSansBoldGZ)
		if err != nil {
			defaultFontsErr = fmt.Errorf("codec: load bold font: %w", err)
			return
		}
		defaultFonts = &FontRegistry{
			Regular: reg,
			Bold:    bold,
		}
	})
	return defaultFonts, defaultFontsErr
}

func loadPreloadedFontFromGZ(name string, bold bool, gzData []byte) (*PreloadedFont, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gzData))
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	rawTTF, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	parsed, err := sfnt.Parse(rawTTF)
	if err != nil {
		return nil, err
	}

	tables, err := parseTTFDirectoryBytes(rawTTF)
	if err != nil {
		return nil, err
	}
	sliceTable := func(tag string) ([]byte, error) {
		e, ok := tables[tag]
		if !ok {
			return nil, fmt.Errorf("missing required TTF table %q", tag)
		}
		end := uint64(e.offset) + uint64(e.length)
		if end > uint64(len(rawTTF)) {
			return nil, fmt.Errorf("TTF table %q out of bounds", tag)
		}
		return rawTTF[e.offset : e.offset+e.length], nil
	}

	headRaw, err := sliceTable("head")
	if err != nil || len(headRaw) < 54 {
		return nil, fmt.Errorf("invalid head table: %w", err)
	}
	hheaRaw, err := sliceTable("hhea")
	if err != nil || len(hheaRaw) < 36 {
		return nil, fmt.Errorf("invalid hhea table: %w", err)
	}
	maxpRaw, err := sliceTable("maxp")
	if err != nil || len(maxpRaw) < 6 {
		return nil, fmt.Errorf("invalid maxp table: %w", err)
	}
	locaRaw, err := sliceTable("loca")
	if err != nil {
		return nil, err
	}
	hmtxRaw, err := sliceTable("hmtx")
	if err != nil {
		return nil, err
	}
	glyfRaw, err := sliceTable("glyf")
	if err != nil {
		return nil, err
	}

	upm := binary.BigEndian.Uint16(headRaw[18:20])
	indexToLocFormat := int16(binary.BigEndian.Uint16(headRaw[50:52]))
	origNumGlyphs := int(binary.BigEndian.Uint16(maxpRaw[4:6]))
	origNumHMetrics := int(binary.BigEndian.Uint16(hheaRaw[34:36]))
	if upm == 0 || origNumGlyphs == 0 || origNumHMetrics == 0 || len(hmtxRaw) < origNumHMetrics*4 {
		return nil, fmt.Errorf("malformed TTF metrics (upm=%d, glyphs=%d, hmetrics=%d)", upm, origNumGlyphs, origNumHMetrics)
	}

	locaOffsets := make([]uint32, origNumGlyphs+1)
	if indexToLocFormat == 0 {
		if len(locaRaw) < (origNumGlyphs+1)*2 {
			return nil, fmt.Errorf("short loca table truncated")
		}
		for i := 0; i <= origNumGlyphs; i++ {
			locaOffsets[i] = uint32(binary.BigEndian.Uint16(locaRaw[i*2:i*2+2])) * 2
		}
	} else {
		if len(locaRaw) < (origNumGlyphs+1)*4 {
			return nil, fmt.Errorf("long loca table truncated")
		}
		for i := 0; i <= origNumGlyphs; i++ {
			locaOffsets[i] = binary.BigEndian.Uint32(locaRaw[i*4 : i*4+4])
		}
	}

	ascent := int(int16(binary.BigEndian.Uint16(hheaRaw[4:6])))
	descent := int(int16(binary.BigEndian.Uint16(hheaRaw[6:8])))
	xMin := int(int16(binary.BigEndian.Uint16(headRaw[36:38])))
	yMin := int(int16(binary.BigEndian.Uint16(headRaw[38:40])))
	xMax := int(int16(binary.BigEndian.Uint16(headRaw[40:42])))
	yMax := int(int16(binary.BigEndian.Uint16(headRaw[42:44])))

	pf := &PreloadedFont{
		Name:            name,
		Bold:            bold,
		Parsed:          parsed,
		UnitsPerEm:      upm,
		Ascent1000:      scaleTo1000(ascent, upm),
		Descent1000:     scaleTo1000(descent, upm),
		BBox1000:        [4]int{scaleTo1000(xMin, upm), scaleTo1000(yMin, upm), scaleTo1000(xMax, upm), scaleTo1000(yMax, upm)},
		headRaw:         headRaw,
		hheaRaw:         hheaRaw,
		maxpRaw:         maxpRaw,
		hmtxRaw:         hmtxRaw,
		glyfRaw:         glyfRaw,
		locaOffsets:     locaOffsets,
		origNumGlyphs:   origNumGlyphs,
		origNumHMetrics: origNumHMetrics,
		gidCache:        make(map[rune]uint16, 1024),
	}

	// Pre-warm common ASCII (0x20..0x7E) into gidCache at startup
	var sbuf sfnt.Buffer
	for r := rune(0x20); r <= 0x7E; r++ {
		if gid, err := parsed.GlyphIndex(&sbuf, r); err == nil {
			pf.gidCache[r] = uint16(gid)
		}
	}
	return pf, nil
}

// LookupGID maps a Unicode rune to its original TrueType GlyphID, falling back smoothly to GID 0 (.notdef).
// Only real existing font glyphs (out != 0) are cached, bounded to 16,384 entries to prevent unbounded memory growth.
func (pf *PreloadedFont) LookupGID(sbuf *sfnt.Buffer, r rune) uint16 {
	pf.gidMu.RLock()
	gid, ok := pf.gidCache[r]
	pf.gidMu.RUnlock()
	if ok {
		return gid
	}

	g, err := pf.Parsed.GlyphIndex(sbuf, r)
	var out uint16
	if err == nil {
		out = uint16(g)
	}
	if out != 0 {
		pf.gidMu.Lock()
		if len(pf.gidCache) < 16384 {
			pf.gidCache[r] = out
		}
		pf.gidMu.Unlock()
	}
	return out
}

func (pf *PreloadedFont) glyphSlice(oldGID uint16) ([]byte, error) {
	idx := int(oldGID)
	if idx < 0 || idx >= pf.origNumGlyphs {
		return nil, nil
	}
	start := pf.locaOffsets[idx]
	end := pf.locaOffsets[idx+1]
	if end <= start {
		return nil, nil
	}
	if int(end) > len(pf.glyfRaw) {
		return nil, fmt.Errorf("codec: glyph %d out of glyf bounds (%d > %d)", idx, end, len(pf.glyfRaw))
	}
	return pf.glyfRaw[start:end], nil
}

func (pf *PreloadedFont) horizontalMetrics(oldGID uint16) (adv uint16, lsb int16) {
	idx := int(oldGID)
	if idx < pf.origNumHMetrics {
		off := idx * 4
		adv = binary.BigEndian.Uint16(pf.hmtxRaw[off : off+2])
		lsb = int16(binary.BigEndian.Uint16(pf.hmtxRaw[off+2 : off+4]))
		return adv, lsb
	}
	lastOff := (pf.origNumHMetrics - 1) * 4
	adv = binary.BigEndian.Uint16(pf.hmtxRaw[lastOff : lastOff+2])
	lsbOff := pf.origNumHMetrics*4 + (idx-pf.origNumHMetrics)*2
	if lsbOff+2 <= len(pf.hmtxRaw) {
		lsb = int16(binary.BigEndian.Uint16(pf.hmtxRaw[lsbOff : lsbOff+2]))
	}
	return adv, lsb
}

func scaleTo1000(val int, upm uint16) int {
	if upm == 0 {
		return val
	}
	if val >= 0 {
		return (val*1000 + int(upm)/2) / int(upm)
	}
	return -((-val*1000 + int(upm)/2) / int(upm))
}

type ttfTableDirEntry struct {
	offset uint32
	length uint32
}

func parseTTFDirectoryBytes(raw []byte) (map[string]ttfTableDirEntry, error) {
	if len(raw) < 12 {
		return nil, fmt.Errorf("TTF header too short")
	}
	ver := binary.BigEndian.Uint32(raw[0:4])
	if ver != 0x00010000 && ver != 0x74727565 {
		return nil, fmt.Errorf("unsupported sfnt version 0x%08x", ver)
	}
	numTables := int(binary.BigEndian.Uint16(raw[4:6]))
	if numTables <= 0 || numTables > 128 || len(raw) < 12+numTables*16 {
		return nil, fmt.Errorf("invalid TTF table directory count %d", numTables)
	}
	out := make(map[string]ttfTableDirEntry, numTables)
	for i := 0; i < numTables; i++ {
		off := 12 + i*16
		tag := string(raw[off : off+4])
		out[tag] = ttfTableDirEntry{
			offset: binary.BigEndian.Uint32(raw[off+8 : off+12]),
			length: binary.BigEndian.Uint32(raw[off+12 : off+16]),
		}
	}
	return out, nil
}
