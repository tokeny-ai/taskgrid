package codec

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode/utf16"
)

const mmToPt = 72.0 / 25.4

// DailyPlannerInput describes the data rendered into a 100% watermark-free A4 portrait Daily Timebox Planner PDF.
type DailyPlannerInput struct {
	WorkspaceName string
	UserName      string
	DateLabel     string // e.g. "2026-12-11 (周五)"
	DayYMD        int
	CapacityMin   int
	ScheduledMin  int
	FocusMin      int
	Timeblocks    []DailyPlannerBlock
	Tasks         []DailyPlannerTask
}

type DailyPlannerBlock struct {
	Title     string
	StartTick int16
	EndTick   int16
	BlockKind string // task_exec | fixed_event | focus_buffer
	ColorHex  string
	IsLocked  bool
}

type DailyPlannerChecklistItem struct {
	Title   string
	Checked bool
}

type DailyPlannerTask struct {
	Title          string
	Status         string
	Priority       string
	EstimateMin    int
	ProgressPct    int
	PhaseGridBadge string // e.g. "PRJ-CORE · 关键路径"
	Checklists     []string
	CheckedCount   int
	ChecklistItems []DailyPlannerChecklistItem
}

// WeeklyReportInput describes an A4 landscape Team Weekly Execution Report PDF.
type WeeklyReportInput struct {
	WorkspaceName string
	WeekRange     string
	GeneratedAt   string
	DoneCount     int
	DoingCount    int
	BlockedCount  int
	TotalFocusMin int
	Members       []WeeklyMemberStat
	Highlights    []DailyPlannerTask
}

type WeeklyMemberStat struct {
	Name      string
	DoneCount int
	FocusMin  int
	Blocked   int
}

// pdfDrawOp records vector drawing operations so all rendered F1 (Regular) and F2 (Bold) text runes
// are 100% automatically harvested into the dynamic TrueType subset — structurally preventing missing .notdef glyphs.
type pdfDrawOpKind uint8

const (
	opFillRect pdfDrawOpKind = iota
	opStrokeRect
	opLine
	opText
)

type pdfDrawOp struct {
	kind       pdfDrawOpKind
	bold       bool
	x, y, w, h float64
	r, g, b    float64
	lw         float64
	fontSize   float64
	text       string
}

type pdfCanvas struct {
	ops       []pdfDrawOp
	regRunes  map[rune]struct{}
	boldRunes map[rune]struct{}
}

func newPDFCanvas() *pdfCanvas {
	return &pdfCanvas{
		ops:       make([]pdfDrawOp, 0, 128),
		regRunes:  map[rune]struct{}{' ': {}},
		boldRunes: map[rune]struct{}{' ': {}},
	}
}

func (c *pdfCanvas) fillRect(x, y, w, h, r, g, b float64) {
	c.ops = append(c.ops, pdfDrawOp{kind: opFillRect, x: x, y: y, w: w, h: h, r: r, g: g, b: b})
}

func (c *pdfCanvas) strokeRect(x, y, w, h, r, g, b, lw float64) {
	c.ops = append(c.ops, pdfDrawOp{kind: opStrokeRect, x: x, y: y, w: w, h: h, r: r, g: g, b: b, lw: lw})
}

func (c *pdfCanvas) line(x1, y1, x2, y2, r, g, b, lw float64) {
	c.ops = append(c.ops, pdfDrawOp{kind: opLine, x: x1, y: y1, w: x2, h: y2, r: r, g: g, b: b, lw: lw})
}

func (c *pdfCanvas) text(bold bool, fontSize, x, y, r, g, b float64, s string) {
	if s == "" {
		return
	}
	target := c.regRunes
	if bold {
		target = c.boldRunes
	}
	for _, rn := range s {
		if rn >= 0x20 {
			target[rn] = struct{}{}
		}
	}
	c.ops = append(c.ops, pdfDrawOp{kind: opText, bold: bold, fontSize: fontSize, x: x, y: y, r: r, g: g, b: b, text: s})
}

func (c *pdfCanvas) emitStream(subReg, subBold *SubsetFontResult) []byte {
	var cs bytes.Buffer
	cs.Grow(len(c.ops) * 64)
	for _, op := range c.ops {
		switch op.kind {
		case opFillRect:
			fmt.Fprintf(&cs, "q %.3f %.3f %.3f rg %.2f %.2f %.2f %.2f re f Q\n", op.r, op.g, op.b, op.x, op.y, op.w, op.h)
		case opStrokeRect:
			fmt.Fprintf(&cs, "q %.2f w %.3f %.3f %.3f RG %.2f %.2f %.2f %.2f re S Q\n", op.lw, op.r, op.g, op.b, op.x, op.y, op.w, op.h)
		case opLine:
			fmt.Fprintf(&cs, "q %.2f w %.3f %.3f %.3f RG %.2f %.2f m %.2f %.2f l S Q\n", op.lw, op.r, op.g, op.b, op.x, op.y, op.w, op.h)
		case opText:
			fontRes := "F1"
			sub := subReg
			if op.bold {
				fontRes = "F2"
				sub = subBold
			}
			drawText(&cs, fontRes, sub, op.fontSize, op.x, op.y, op.r, op.g, op.b, op.text)
		}
	}
	return cs.Bytes()
}

// RenderDailyPlannerPDF renders an ISO 32000-1 compliant pure-Go vector A4 Daily Timebox Planner PDF
// with dynamic TrueType subsetting, UTF-16BE /ToUnicode CMap, and zero watermarks (D04 §6.5).
func RenderDailyPlannerPDF(ctx context.Context, fonts *FontRegistry, in DailyPlannerInput) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fonts == nil {
		var err error
		fonts, err = DefaultFonts()
		if err != nil {
			return nil, err
		}
	}

	const pageW = 595.28
	const pageH = 841.89
	const margin = 34.0
	cv := newPDFCanvas()

	title := fmt.Sprintf("事格 TaskGrid · 每日时间块行动手账 (%s)", fallbackStr(in.DateLabel, fmt.Sprintf("%d", in.DayYMD)))
	subTitle := fmt.Sprintf("空间：%s   成员：%s   排程：%d/%d 分钟   已专注：%d 分钟",
		fallbackStr(in.WorkspaceName, "个人工作台"),
		fallbackStr(in.UserName, "执行成员"),
		in.ScheduledMin, maxInt(in.CapacityMin, 360), in.FocusMin)

	// Header banner
	cv.fillRect(margin, pageH-margin-54, pageW-2*margin, 54, 0.96, 0.97, 1.0)
	cv.strokeRect(margin, pageH-margin-54, pageW-2*margin, 54, 0.78, 0.82, 0.98, 0.8)
	cv.text(true, 14, margin+14, pageH-margin-22, 0.06, 0.09, 0.16, title)
	cv.text(false, 9, margin+14, pageH-margin-41, 0.35, 0.42, 0.52, subTitle)

	// Left Column: 15m Timebox Timeline (08:00..21:00 -> ticks 32..84)
	colLeftX := margin
	colLeftW := 252.0
	gridTopY := pageH - margin - 82
	const startHour = 8
	const endHour = 21
	const hourH = 48.0

	cv.text(true, 10.5, colLeftX, gridTopY+10, 0.06, 0.09, 0.16, "今日 15 分钟时间块轴 (08:00 - 21:00)")

	for h := startHour; h <= endHour; h++ {
		y := gridTopY - float64(h-startHour)*hourH
		cv.line(colLeftX+36, y, colLeftX+colLeftW, y, 0.88, 0.91, 0.94, 0.5)
		cv.text(false, 8, colLeftX, y-3, 0.45, 0.52, 0.61, fmt.Sprintf("%02d:00", h))
		if h < endHour {
			yHalf := y - hourH/2
			cv.line(colLeftX+36, yHalf, colLeftX+colLeftW, yHalf, 0.94, 0.95, 0.97, 0.35)
		}
	}

	sortedBlocks := append([]DailyPlannerBlock(nil), in.Timeblocks...)
	sort.Slice(sortedBlocks, func(i, j int) bool {
		if sortedBlocks[i].StartTick != sortedBlocks[j].StartTick {
			return sortedBlocks[i].StartTick < sortedBlocks[j].StartTick
		}
		return sortedBlocks[i].EndTick < sortedBlocks[j].EndTick
	})
	for _, b := range sortedBlocks {
		st := b.StartTick
		et := b.EndTick
		if st < int16(startHour*4) {
			st = int16(startHour * 4)
		}
		if et > int16(endHour*4) {
			et = int16(endHour * 4)
		}
		if et <= st {
			continue
		}
		yTop := gridTopY - float64(st-int16(startHour*4))*(hourH/4.0)
		hPt := float64(et-st) * (hourH / 4.0)
		yBot := yTop - hPt + 1.5
		r, g, bl := parseHexRGB(b.ColorHex, 0.31, 0.27, 0.90)
		cv.fillRect(colLeftX+40, yBot, colLeftW-42, hPt-3, 0.92+r*0.08, 0.92+g*0.08, 0.92+bl*0.08)
		cv.fillRect(colLeftX+40, yBot, 3.2, hPt-3, r, g, bl)
		cv.strokeRect(colLeftX+40, yBot, colLeftW-42, hPt-3, r*0.85, g*0.85, bl*0.85, 0.5)

		cv.text(true, 8.5, colLeftX+47, yTop-11, 0.08, 0.11, 0.20, truncateRunes(b.Title, 18))
		if hPt >= 22 {
			cv.text(false, 7.2, colLeftX+47, yTop-21, 0.35, 0.42, 0.52, formatTickRange(b.StartTick, b.EndTick))
		}
	}

	// Right Column: Priority Action Checklist & PhaseGrid Badges
	colRightX := margin + colLeftW + 18
	colRightW := pageW - margin - colRightX
	cv.text(true, 10.5, colRightX, gridTopY+10, 0.06, 0.09, 0.16, "今日核心行动清单与子步骤")

	curY := gridTopY - 8
	if len(in.Tasks) == 0 {
		cv.fillRect(colRightX, curY-42, colRightW, 42, 0.98, 0.98, 0.99)
		cv.strokeRect(colRightX, curY-42, colRightW, 42, 0.87, 0.90, 0.94, 0.6)
		cv.text(false, 8.5, colRightX+14, curY-24, 0.45, 0.52, 0.61, "今日暂无排期或到期的行动任务")
	}
	for idx, tk := range in.Tasks {
		if curY < margin+42 || idx >= 18 {
			break
		}
		items := tk.ChecklistItems
		if len(items) == 0 && len(tk.Checklists) > 0 {
			items = make([]DailyPlannerChecklistItem, len(tk.Checklists))
			for ci, title := range tk.Checklists {
				items[ci] = DailyPlannerChecklistItem{Title: title, Checked: ci < tk.CheckedCount}
			}
		}
		const maxStepsPerTask = 8
		shownSteps := minInt(len(items), maxStepsPerTask)
		extraSteps := len(items) - shownSteps
		extraLine := 0
		if extraSteps > 0 {
			extraLine = 1
		}
		cardH := 36.0 + float64(shownSteps+extraLine)*12.5
		if shownSteps > 0 {
			cardH += 4.0
		}
		if curY-cardH < margin+28 {
			availLines := int((curY - (margin + 28) - 40.0) / 12.5)
			if availLines < 0 {
				break
			}
			if availLines < shownSteps {
				shownSteps = availLines
				extraSteps = len(items) - shownSteps
				extraLine = 0
				if extraSteps > 0 && curY-(36.0+float64(shownSteps+1)*12.5+4.0) >= margin+28 {
					extraLine = 1
				}
				cardH = 36.0 + float64(shownSteps+extraLine)*12.5
				if shownSteps+extraLine > 0 {
					cardH += 4.0
				}
			}
			if curY-cardH < margin+28 {
				break
			}
		}
		cv.fillRect(colRightX, curY-cardH, colRightW, cardH, 1.0, 1.0, 1.0)
		cv.strokeRect(colRightX, curY-cardH, colRightW, cardH, 0.87, 0.90, 0.94, 0.6)

		pr := strings.ToUpper(fallbackStr(tk.Priority, "P2"))
		prR, prG, prB := priorityRGB(pr)
		cv.fillRect(colRightX+8, curY-16, 20, 11, prR, prG, prB)
		cv.text(true, 7.2, colRightX+12, curY-13, 1.0, 1.0, 1.0, pr)

		cv.text(true, 9.0, colRightX+33, curY-13.5, 0.06, 0.09, 0.16, truncateRunes(tk.Title, 24))
		metaLine := fmt.Sprintf("[%s]  预估 %dm  进度 %d%%", statusCN(tk.Status), tk.EstimateMin, tk.ProgressPct)
		if len(items) > 0 {
			doneSub := 0
			for _, it := range items {
				if it.Checked {
					doneSub++
				}
			}
			metaLine += fmt.Sprintf("  子步骤 %d/%d", doneSub, len(items))
		}
		if tk.PhaseGridBadge != "" {
			metaLine += "  · " + truncateRunes(tk.PhaseGridBadge, 14)
		}
		cv.text(false, 7.4, colRightX+8, curY-27, 0.40, 0.46, 0.56, metaLine)

		ckY := curY - 41
		for ci := 0; ci < shownSteps; ci++ {
			it := items[ci]
			boxX := colRightX + 10
			boxY := ckY - 0.5
			if it.Checked {
				cv.fillRect(boxX, boxY, 6.2, 6.2, 0.31, 0.27, 0.90)
				cv.line(boxX+1.4, boxY+3.1, boxX+2.7, boxY+1.6, 1.0, 1.0, 1.0, 0.9)
				cv.line(boxX+2.7, boxY+1.6, boxX+4.9, boxY+4.7, 1.0, 1.0, 1.0, 0.9)
				cv.text(false, 7.6, colRightX+20, ckY, 0.52, 0.58, 0.66, truncateRunes(it.Title, 26))
			} else {
				cv.strokeRect(boxX, boxY, 6.2, 6.2, 0.58, 0.64, 0.72, 0.7)
				cv.text(false, 7.6, colRightX+20, ckY, 0.20, 0.25, 0.33, truncateRunes(it.Title, 26))
			}
			ckY -= 12.5
		}
		if extraLine > 0 {
			cv.text(false, 7.2, colRightX+20, ckY, 0.50, 0.56, 0.64, fmt.Sprintf("... 另有 %d 项子步骤", extraSteps))
		}
		curY -= cardH + 7
	}

	// Clean zero-watermark footer line (auto-harvested into regRunes!)
	cv.line(margin, margin+14, pageW-margin, margin+14, 0.88, 0.91, 0.94, 0.5)
	cv.text(false, 7.5, margin, margin+4, 0.52, 0.58, 0.66, fmt.Sprintf("事格 TaskGrid 行动手账 · %s", fallbackStr(in.DateLabel, "")))

	subReg, err := BuildSubsetTTFAndToUnicode(fonts.Regular, mapKeysRunes(cv.regRunes))
	if err != nil {
		return nil, err
	}
	subBold, err := BuildSubsetTTFAndToUnicode(fonts.Bold, mapKeysRunes(cv.boldRunes))
	if err != nil {
		return nil, err
	}
	return assemblePDF14(pageW, pageH, cv.emitStream(subReg, subBold), fonts.Regular.Name, subReg, fonts.Bold.Name, subBold, title)
}

// RenderWeeklyReportPDF renders a pure-Go A4 landscape Team Weekly Execution Report PDF.
func RenderWeeklyReportPDF(ctx context.Context, fonts *FontRegistry, in WeeklyReportInput) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fonts == nil {
		var err error
		fonts, err = DefaultFonts()
		if err != nil {
			return nil, err
		}
	}

	const pageW = 841.89
	const pageH = 595.28
	const margin = 36.0
	cv := newPDFCanvas()

	title := fmt.Sprintf("事格 TaskGrid · 团队执行周报 (%s)", fallbackStr(in.WeekRange, "本周"))
	summary := fmt.Sprintf("空间：%s   已完成：%d   进行中：%d   阻塞：%d   累计专注：%d 分钟",
		fallbackStr(in.WorkspaceName, "团队空间"), in.DoneCount, in.DoingCount, in.BlockedCount, in.TotalFocusMin)

	cv.fillRect(margin, pageH-margin-54, pageW-2*margin, 54, 0.96, 0.97, 1.0)
	cv.strokeRect(margin, pageH-margin-54, pageW-2*margin, 54, 0.78, 0.82, 0.98, 0.8)
	cv.text(true, 14, margin+14, pageH-margin-22, 0.06, 0.09, 0.16, title)
	cv.text(false, 9.5, margin+14, pageH-margin-41, 0.35, 0.42, 0.52, summary)

	y := pageH - margin - 82
	cv.text(true, 11, margin, y, 0.06, 0.09, 0.16, "成员交付与专注分布")
	y -= 18
	for i, m := range in.Members {
		if i >= 12 || y < margin+60 {
			break
		}
		cv.fillRect(margin, y-22, 340, 22, 0.99, 0.99, 1.0)
		cv.strokeRect(margin, y-22, 340, 22, 0.88, 0.91, 0.94, 0.5)
		cv.text(true, 8.8, margin+8, y-14, 0.08, 0.11, 0.20, truncateRunes(m.Name, 14))
		cv.text(false, 8.2, margin+120, y-14, 0.35, 0.42, 0.52,
			fmt.Sprintf("完成 %d · 阻塞 %d · 专注 %dm", m.DoneCount, m.Blocked, m.FocusMin))
		y -= 28
	}

	rx := margin + 364
	rw := pageW - margin - rx
	ry := pageH - margin - 82
	cv.text(true, 11, rx, ry, 0.06, 0.09, 0.16, "核心交付与序格联动事项")
	ry -= 18
	for i, tk := range in.Highlights {
		if i >= 12 || ry < margin+60 {
			break
		}
		cv.fillRect(rx, ry-26, rw, 26, 1.0, 1.0, 1.0)
		cv.strokeRect(rx, ry-26, rw, 26, 0.88, 0.91, 0.94, 0.5)
		cv.text(true, 8.8, rx+8, ry-11, 0.06, 0.09, 0.16, truncateRunes(tk.Title, 32))
		cv.text(false, 7.6, rx+8, ry-21, 0.40, 0.46, 0.56,
			fmt.Sprintf("[%s] 进度 %d%% %s", statusCN(tk.Status), tk.ProgressPct, truncateRunes(tk.PhaseGridBadge, 24)))
		ry -= 32
	}

	subReg, err := BuildSubsetTTFAndToUnicode(fonts.Regular, mapKeysRunes(cv.regRunes))
	if err != nil {
		return nil, err
	}
	subBold, err := BuildSubsetTTFAndToUnicode(fonts.Bold, mapKeysRunes(cv.boldRunes))
	if err != nil {
		return nil, err
	}
	return assemblePDF14(pageW, pageH, cv.emitStream(subReg, subBold), fonts.Regular.Name, subReg, fonts.Bold.Name, subBold, title)
}

type pdfBuilder struct {
	objects [][]byte
}

func newPDFBuilder() *pdfBuilder {
	return &pdfBuilder{objects: make([][]byte, 0, 24)}
}

func (b *pdfBuilder) allocObj() int {
	b.objects = append(b.objects, nil)
	return len(b.objects)
}

func (b *pdfBuilder) setObj(id int, body string) {
	b.objects[id-1] = []byte(body)
}

func (b *pdfBuilder) addObj(body string) int {
	id := b.allocObj()
	b.setObj(id, body)
	return id
}

func (b *pdfBuilder) addFlateStream(raw []byte, extraDict string) int {
	var zbuf bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&zbuf, zlib.BestCompression)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	comp := zbuf.Bytes()

	var obj bytes.Buffer
	if extraDict != "" {
		fmt.Fprintf(&obj, "<< %s /Filter /FlateDecode /Length %d >>\nstream\n", extraDict, len(comp))
	} else {
		fmt.Fprintf(&obj, "<< /Filter /FlateDecode /Length %d >>\nstream\n", len(comp))
	}
	obj.Write(comp)
	obj.WriteString("\nendstream")
	id := b.allocObj()
	b.objects[id-1] = obj.Bytes()
	return id
}

func (b *pdfBuilder) bytes(catalogID, infoID int) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")
	offsets := make([]int, len(b.objects)+1)
	for i, body := range b.objects {
		offsets[i+1] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", i+1)
		out.Write(body)
		out.WriteString("\nendobj\n")
	}
	xrefOffset := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(b.objects)+1)
	for i := 1; i <= len(b.objects); i++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root %d 0 R /Info %d 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		len(b.objects)+1, catalogID, infoID, xrefOffset)
	return out.Bytes()
}

func assemblePDF14(pageW, pageH float64, contentStream []byte, regName string, subReg *SubsetFontResult, boldName string, subBold *SubsetFontResult, title string) ([]byte, error) {
	w := newPDFBuilder()
	catalogID := w.allocObj()
	pagesID := w.allocObj()

	addType0 := func(name string, sub *SubsetFontResult, bold bool) int {
		tag := pdfSubsetTag(name, sub.TTFBytes)
		baseName := tag + "+" + name
		fontStreamID := w.addFlateStream(sub.TTFBytes, fmt.Sprintf("/Length1 %d", len(sub.TTFBytes)))
		toUnicodeID := w.addFlateStream(sub.ToUnicodeCMap, "")
		stemV := 80
		if bold {
			stemV = 140
		}
		descID := w.addObj(fmt.Sprintf(
			"<< /Type /FontDescriptor /FontName /%s /Flags 4 /FontBBox [%d %d %d %d] /ItalicAngle 0 /Ascent %d /Descent %d /CapHeight %d /StemV %d /FontFile2 %d 0 R >>",
			baseName, sub.BBox1000[0], sub.BBox1000[1], sub.BBox1000[2], sub.BBox1000[3],
			sub.Ascent1000, sub.Descent1000, sub.Ascent1000, stemV, fontStreamID,
		))
		wArr := buildPDFCIDWidthArray(sub.NewGIDWidth1k)
		cidID := w.addObj(fmt.Sprintf(
			"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /%s /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor %d 0 R /DW 1000 /W %s /CIDToGIDMap /Identity >>",
			baseName, descID, wArr,
		))
		return w.addObj(fmt.Sprintf(
			"<< /Type /Font /Subtype /Type0 /BaseFont /%s /Encoding /Identity-H /DescendantFonts [%d 0 R] /ToUnicode %d 0 R >>",
			baseName, cidID, toUnicodeID,
		))
	}

	f1ID := addType0(regName, subReg, false)
	f2ID := addType0(boldName, subBold, true)
	contentID := w.addFlateStream(contentStream, "")
	pageID := w.addObj(fmt.Sprintf(
		"<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /Font << /F1 %d 0 R /F2 %d 0 R >> >> /Contents %d 0 R >>",
		pagesID, pageW, pageH, f1ID, f2ID, contentID,
	))
	w.setObj(pagesID, fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count 1 >>", pageID))
	w.setObj(catalogID, fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", pagesID))
	infoID := w.addObj(fmt.Sprintf("<< /Title %s /Creator (TaskGrid Vector Engine) /Producer (TaskGrid Pure-Go PDF 1.4) >>", encodeUTF16BEHexString(title)))
	return w.bytes(catalogID, infoID), nil
}

func pdfSubsetTag(name string, ttfBytes []byte) string {
	h := sha256.New()
	h.Write([]byte(name))
	if len(ttfBytes) > 4096 {
		h.Write(ttfBytes[:4096])
	} else {
		h.Write(ttfBytes)
	}
	fmt.Fprintf(h, ":%d", len(ttfBytes))
	sum := h.Sum(nil)
	var tag [6]byte
	for i := 0; i < 6; i++ {
		tag[i] = 'A' + (sum[i] % 26)
	}
	return string(tag[:])
}

func buildPDFCIDWidthArray(widths []int) string {
	if len(widths) == 0 {
		return "[]"
	}
	var sb strings.Builder
	sb.WriteString("[0 [")
	for i, w := range widths {
		if i > 0 {
			sb.WriteByte(' ')
		}
		fmt.Fprintf(&sb, "%d", w)
	}
	sb.WriteString("]]")
	return sb.String()
}

func encodeUTF16BEHexString(s string) string {
	u16 := utf16.Encode([]rune(s))
	buf := make([]byte, 2+len(u16)*2)
	buf[0] = 0xFE
	buf[1] = 0xFF
	for i, v := range u16 {
		buf[2+i*2] = byte(v >> 8)
		buf[3+i*2] = byte(v)
	}
	return "<" + strings.ToUpper(hex.EncodeToString(buf)) + ">"
}

func drawText(cs *bytes.Buffer, fontRes string, sub *SubsetFontResult, fontSize, x, y, r, g, b float64, text string) {
	if text == "" {
		return
	}
	var hexBuf strings.Builder
	for _, rn := range text {
		if rn < 0x20 {
			continue
		}
		gid := sub.RuneToNewGID[rn]
		fmt.Fprintf(&hexBuf, "%04X", gid)
	}
	if hexBuf.Len() == 0 {
		return
	}
	fmt.Fprintf(cs, "BT %.3f %.3f %.3f rg /%s %.2f Tf 1 0 0 1 %.2f %.2f Tm <%s> Tj ET\n",
		r, g, b, fontRes, fontSize, x, y, hexBuf.String())
}

func formatTickRange(st, et int16) string {
	sm := int(st) * 15
	em := int(et) * 15
	return fmt.Sprintf("%02d:%02d - %02d:%02d", sm/60, sm%60, em/60, em%60)
}

func statusCN(st string) string {
	switch st {
	case "done":
		return "已完成"
	case "doing":
		return "进行中"
	case "blocked":
		return "阻塞"
	case "triage":
		return "待分诊"
	default:
		return "待办"
	}
}

func priorityRGB(p string) (float64, float64, float64) {
	switch p {
	case "P0":
		return 0.86, 0.15, 0.15
	case "P1":
		return 0.85, 0.47, 0.02
	case "P2":
		return 0.31, 0.27, 0.90
	default:
		return 0.39, 0.45, 0.55
	}
}

func parseHexRGB(hexStr string, defR, defG, defB float64) (float64, float64, float64) {
	s := strings.TrimPrefix(strings.TrimSpace(hexStr), "#")
	if len(s) != 6 {
		return defR, defG, defB
	}
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != 3 {
		return defR, defG, defB
	}
	return math.Round(float64(raw[0])/255.0*1000) / 1000,
		math.Round(float64(raw[1])/255.0*1000) / 1000,
		math.Round(float64(raw[2])/255.0*1000) / 1000
}

func mapKeysRunes(m map[rune]struct{}) []rune {
	out := make([]rune, 0, len(m))
	for r := range m {
		out = append(out, r)
	}
	return out
}

func truncateRunes(s string, maxLen int) string {
	rs := []rune(s)
	if len(rs) <= maxLen {
		return s
	}
	return string(rs[:maxLen]) + "…"
}

func fallbackStr(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
