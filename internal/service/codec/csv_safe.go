package codec

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
)

const (
	// Hard limits for safe CSV import (D04 §5.1.1, §6.5.3 & §8.1 TKG_CODEC_CSV_TOO_LARGE).
	MaxCSVFileBytes     = 2 << 20 // 2 MiB
	MaxCSVLineBytes     = 16 << 10 // 16 KiB single logical line limit
	MaxCSVColumnsPerRow = 32
	MaxCSVDataRows      = 1000
)

var (
	ErrCSVTooLarge      = errors.New("codec: TKG_CODEC_CSV_TOO_LARGE (exceeds 2MiB, 16KiB/line, 32 cols, or 1000 rows)")
	ErrCSVInvalidHeader = errors.New("codec: TKG_CODEC_CSV_INVALID_HEADER (missing required title/标题 column)")
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// sanitizeCSVCell strips all leading Unicode whitespace, control characters (`\x00..0x1F`), and format characters
// (e.g. UTF-8 BOM `\uFEFF`, zero-width space `\u200B`) and prefixes a protective single quote `'` whenever the raw first
// byte is `< 0x20` or the first effective character is `=|+|-|@|||\t|\r|\n`, neutralizing Excel / WPS / LibreOffice Calc
// formula & DDE pipe execution (D04 §6.5.3 & X-06).
func sanitizeCSVCell(val string) string {
	if val == "" {
		return ""
	}
	if val[0] < 0x20 {
		return "'" + val
	}
	trimmedLeft := strings.TrimLeftFunc(val, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	})
	if len(trimmedLeft) > 0 {
		switch trimmedLeft[0] {
		case '=', '+', '-', '@', '|', '\t', '\r', '\n':
			return "'" + val
		}
	}
	return val
}

// SanitizeCSVCell exports the OWASP / D04 §6.5.3 formula-injection cell sanitizer.
func SanitizeCSVCell(val string) string {
	return sanitizeCSVCell(val)
}

// UnsanitizeCSVCell symmetrically removes a single protective leading `'` added by SanitizeCSVCell
// (only when the remaining substring would itself trigger formula/DDE escaping) and strips unsafe C0 control bytes.
func UnsanitizeCSVCell(val string) string {
	cleaned := stripUnsafeC0Controls(val)
	if strings.HasPrefix(cleaned, "'") && len(cleaned) > 1 {
		rest := cleaned[1:]
		if sanitizeCSVCell(rest) != rest {
			return rest
		}
	}
	return cleaned
}

func stripUnsafeC0Controls(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || (r >= 0x20 && r != 0x7F) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// CSVTaskRecord represents an exported/imported TaskGrid task row.
type CSVTaskRecord struct {
	ID             string
	Title          string
	Status         string
	Priority       string
	Visibility     string
	OwnerUserID    string
	ListName       string
	PlanDayYMD     int
	EstimateMin    int
	ProgressPct    int
	PhaseGridBadge string
	Notes          string
}

// ExportTasksCSVStream writes UTF-8 BOM (`0xEF 0xBB 0xBF`) followed by OWASP-sanitized CSV rows,
// enforcing the 4-param Private Vault visibility guard (`team` OR (`private` && `owner == viewerActorID` && `allowPrivateVault`)) (D04 §6.5.3 & T-09).
func ExportTasksCSVStream(w io.Writer, records []CSVTaskRecord, viewerActorID string, allowPrivateVault bool) (int, error) {
	if _, err := w.Write(utf8BOM); err != nil {
		return 0, err
	}
	cw := csv.NewWriter(w)
	header := []string{"任务ID", "标题", "状态", "优先级", "可见性", "清单", "计划日", "预计分钟", "进度%", "序格关联", "备注"}
	if err := cw.Write(header); err != nil {
		return 0, err
	}

	written := 0
	for _, rec := range records {
		if !isVisibleUnderGuard(rec.Visibility, rec.OwnerUserID, viewerActorID, allowPrivateVault) {
			continue
		}
		planDayStr := ""
		if rec.PlanDayYMD > 0 {
			planDayStr = strconv.Itoa(rec.PlanDayYMD)
		}
		row := []string{
			sanitizeCSVCell(rec.ID),
			sanitizeCSVCell(rec.Title),
			sanitizeCSVCell(rec.Status),
			sanitizeCSVCell(rec.Priority),
			sanitizeCSVCell(rec.Visibility),
			sanitizeCSVCell(rec.ListName),
			sanitizeCSVCell(planDayStr),
			strconv.Itoa(rec.EstimateMin),
			strconv.Itoa(rec.ProgressPct),
			sanitizeCSVCell(rec.PhaseGridBadge),
			sanitizeCSVCell(rec.Notes),
		}
		if err := cw.Write(row); err != nil {
			return written, err
		}
		written++
	}
	cw.Flush()
	return written, cw.Error()
}

// ReadTasksCSVStream streams and parses a CSV task import while strictly enforcing:
//   - Total stream size `<= 2 MiB`
//   - Single logical CSV record byte length `<= 16 KiB` (`16,384` bytes)
//   - Column count per row `<= 32`
//   - Data row count `<= 1,000`
//
// Ref: D04 §6.5.3 & §8.1 (`TKG_CODEC_CSV_TOO_LARGE` / `TKG_CODEC_CSV_INVALID_HEADER`).
func ReadTasksCSVStream(r io.Reader) ([]CSVTaskRecord, error) {
	lr := &countingLineGuardReader{
		r:            bufio.NewReaderSize(r, 32*1024),
		maxTotalByte: MaxCSVFileBytes,
		maxLineByte:  MaxCSVLineBytes,
	}

	// Peek & strip optional UTF-8 BOM (`0xEF 0xBB 0xBF`)
	if bomPeek, err := lr.r.Peek(3); err == nil && bytes.Equal(bomPeek, utf8BOM) {
		_, _ = lr.r.Discard(3)
		lr.totalBytes += 3
	}

	cr := csv.NewReader(lr)
	cr.FieldsPerRecord = -1 // allow checking column cap <= 32 explicitly with ErrCSVTooLarge
	cr.ReuseRecord = false

	headerRow, err := cr.Read()
	if err != nil {
		if errors.Is(err, ErrCSVTooLarge) {
			return nil, ErrCSVTooLarge
		}
		if errors.Is(err, io.EOF) {
			return nil, ErrCSVInvalidHeader
		}
		return nil, fmt.Errorf("%w: %v", ErrCSVInvalidHeader, err)
	}
	lr.resetRecordCounter()
	if len(headerRow) == 0 || len(headerRow) > MaxCSVColumnsPerRow {
		return nil, ErrCSVTooLarge
	}

	colIdx := map[string]int{}
	for i, h := range headerRow {
		key := strings.ToLower(strings.TrimSpace(UnsanitizeCSVCell(h)))
		colIdx[key] = i
	}
	titleCol, hasTitle := findFirstCol(colIdx, "标题", "title", "任务标题", "name")
	if !hasTitle {
		return nil, ErrCSVInvalidHeader
	}
	idCol, _ := findFirstCol(colIdx, "任务id", "id", "taskid")
	statusCol, _ := findFirstCol(colIdx, "状态", "status")
	prioCol, _ := findFirstCol(colIdx, "优先级", "priority")
	visCol, _ := findFirstCol(colIdx, "可见性", "visibility")
	listCol, _ := findFirstCol(colIdx, "清单", "list", "listname")
	planCol, _ := findFirstCol(colIdx, "计划日", "planday", "plandayymd")
	estCol, _ := findFirstCol(colIdx, "预计分钟", "estimatemin", "estimate")
	pctCol, _ := findFirstCol(colIdx, "进度%", "进度", "progress", "progresspct")
	pgCol, _ := findFirstCol(colIdx, "序格关联", "phasegrid")
	noteCol, _ := findFirstCol(colIdx, "备注", "notes", "description")

	var out []CSVTaskRecord
	totalDataRows := 0
	for {
		row, err := cr.Read()
		if err != nil {
			if errors.Is(err, ErrCSVTooLarge) {
				return nil, ErrCSVTooLarge
			}
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("%w: %v", ErrCSVInvalidHeader, err)
		}
		lr.resetRecordCounter()

		totalDataRows++
		if len(row) > MaxCSVColumnsPerRow || totalDataRows > MaxCSVDataRows {
			return nil, ErrCSVTooLarge
		}

		getCell := func(idx int) string {
			if idx < 0 || idx >= len(row) {
				return ""
			}
			return UnsanitizeCSVCell(row[idx])
		}
		title := strings.TrimSpace(getCell(titleCol))
		if title == "" {
			continue
		}
		planYMD, _ := strconv.Atoi(strings.TrimSpace(getCell(planCol)))
		estMin, _ := strconv.Atoi(strings.TrimSpace(getCell(estCol)))
		pct, _ := strconv.Atoi(strings.TrimSpace(getCell(pctCol)))

		status := strings.TrimSpace(getCell(statusCol))
		if status == "" {
			status = "todo"
		}
		prio := strings.TrimSpace(getCell(prioCol))
		if prio == "" {
			prio = "p2"
		}
		vis := strings.TrimSpace(getCell(visCol))
		if vis != "team" && vis != "private" {
			vis = "private"
		}

		out = append(out, CSVTaskRecord{
			ID:             strings.TrimSpace(getCell(idCol)),
			Title:          title,
			Status:         status,
			Priority:       prio,
			Visibility:     vis,
			ListName:       strings.TrimSpace(getCell(listCol)),
			PlanDayYMD:     planYMD,
			EstimateMin:    estMin,
			ProgressPct:    pct,
			PhaseGridBadge: strings.TrimSpace(getCell(pgCol)),
			Notes:          getCell(noteCol),
		})
	}
	return out, nil
}

func findFirstCol(m map[string]int, candidates ...string) (int, bool) {
	for _, c := range candidates {
		if idx, ok := m[c]; ok {
			return idx, true
		}
	}
	return -1, false
}

// countingLineGuardReader enforces both total byte limit (`<= 2 MiB`) and per-logical-record byte limit (`<= 16 KiB`)
// in streaming fashion so a 2 MiB single-line bomb fails immediately upon crossing 16 KiB!
type countingLineGuardReader struct {
	r            *bufio.Reader
	totalBytes   int64
	recordBytes  int64
	maxTotalByte int64
	maxLineByte  int64
}

func (g *countingLineGuardReader) resetRecordCounter() {
	g.recordBytes = 0
}

func (g *countingLineGuardReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	// Read at most 1 byte or up to next newline chunk so recordBytes catches >16KiB immediately before csv.Reader buffers megabytes.
	maxChunk := len(p)
	remLine := int(g.maxLineByte - g.recordBytes + 2)
	if remLine < 1 {
		remLine = 1
	}
	if maxChunk > remLine {
		maxChunk = remLine
	}

	for i := 0; i < maxChunk; i++ {
		b, err := g.r.ReadByte()
		if err != nil {
			if i > 0 && errors.Is(err, io.EOF) {
				return i, nil
			}
			return i, err
		}
		g.totalBytes++
		g.recordBytes++
		if g.totalBytes > g.maxTotalByte || g.recordBytes > g.maxLineByte {
			return i, ErrCSVTooLarge
		}
		p[i] = b
		if b == '\n' {
			return i + 1, nil
		}
	}
	return maxChunk, nil
}

func isVisibleUnderGuard(visibility, ownerUserID, viewerActorID string, allowPrivateVault bool) bool {
	if visibility == "team" {
		return true
	}
	return visibility == "private" && ownerUserID != "" && ownerUserID == viewerActorID && allowPrivateVault
}
