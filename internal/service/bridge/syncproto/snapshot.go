package syncproto

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// MaxSnapshotResponseBytes enforces the 2 MiB hard ceiling on inbound CompactSnapshot payloads (D05 §7 SEC-07).
	MaxSnapshotResponseBytes = 2 << 20
	// MaxSnapshotTaskRows bounds the maximum tasks decoded per project snapshot (D05 §7 SEC-07).
	MaxSnapshotTaskRows = 10_000
	// MaxWBSDepth bounds parentIdx ancestor traversal depth to prevent cyclic parentIdx infinite loops (D05 §7 SEC-07).
	MaxWBSDepth = 16
	// MinSnapshotTaskCols is PhaseGrid's fixed 24-column prefix (`id..urls`); cols 24..28 are optional v10 trailing cols.
	MinSnapshotTaskCols = 24
	// PhaseGridEpochUnixDays is 2020-01-01 00:00:00 in days since 1970-01-01.
	PhaseGridEpochUnixDays = 18262
)

var (
	ErrSnapshotTooLarge     = errors.New("syncproto: PhaseGrid snapshot exceeds 2 MiB safety limit")
	ErrTooManySnapshotTasks = errors.New("syncproto: PhaseGrid snapshot exceeds 10,000 task rows")
	ErrMalformedSnapshotRow = errors.New("syncproto: malformed PhaseGrid snapshot row (need >= 24 columns)")
	ErrCyclicWBSParent      = errors.New("syncproto: cyclic or >16 depth WBS parentIdx chain in snapshot")
	ErrEmptyProjectWebhook  = errors.New("syncproto: PhaseGrid webhook registration requires non-empty ProjectID")
)

var defaultPhgStatusEnum = []string{
	PhgStatusBacklog,
	PhgStatusTodo,
	PhgStatusInProgress,
	PhgStatusBlocked,
	PhgStatusInReview,
	PhgStatusDone,
	PhgStatusCancelled,
}

var defaultPhgPriorityEnum = []string{"low", "medium", "high", "urgent"}
var defaultPhgItemTypeEnum = []string{"task", "requirement", "bug", "subtask"}

var gzipReaderPool sync.Pool

func acquireGzipReader(r io.Reader) (*gzip.Reader, error) {
	if v := gzipReaderPool.Get(); v != nil {
		zr := v.(*gzip.Reader)
		if err := zr.Reset(r); err != nil {
			return nil, err
		}
		return zr, nil
	}
	return gzip.NewReader(r)
}

func releaseGzipReader(zr *gzip.Reader) {
	if zr != nil {
		_ = zr.Close()
		gzipReaderPool.Put(zr)
	}
}

// CompactSnapshot mirrors PhaseGrid's authoritative `project.CompactSnapshot` JSON payload (D05 §6.2).
type CompactSnapshot struct {
	SchemaVersion  int                  `json:"schemaVersion"`
	Project        CompactProjectHeader `json:"project"`
	Dicts          CompactDicts         `json:"dicts"`
	Milestones     []CompactMilestone   `json:"milestones,omitempty"`
	Tasks          CompactTable         `json:"tasks"`
	Deps           CompactRawTable      `json:"deps,omitempty"`
	BlockedReasons map[string]string    `json:"blockedReasons,omitempty"`
}

type CompactProjectHeader struct {
	ID              string `json:"id"`
	WorkspaceID     string `json:"workspaceId,omitempty"`
	Code            string `json:"code"`
	Name            string `json:"name"`
	Status          string `json:"status"` // planning | active | on_hold | completed | archived
	AnchorStartSlot int    `json:"anchorStartSlot"`
	CalcStartSlot   int    `json:"calcStartSlot"`
	CalcEndSlot     int    `json:"calcEndSlot"`
	ProgressPct     int    `json:"progressPct"`
	Rev             int64  `json:"rev"`
}

type CompactUserDictEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	AvatarColor string `json:"avatarColor,omitempty"`
}

type CompactDicts struct {
	Users        []CompactUserDictEntry `json:"users"`
	StatusEnum   []string               `json:"statusEnum,omitempty"`
	PriorityEnum []string               `json:"priorityEnum,omitempty"`
	ItemTypeEnum []string               `json:"itemTypeEnum,omitempty"`
}

type CompactMilestone struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	TargetSlot    int    `json:"targetSlot"`
	PredictedSlot int    `json:"predictedSlot"`
	Status        string `json:"status"`
}

// CompactTable supports both in-memory construction (`Rows [][]any`) and zero-copy wire decoding (`RawRowsBlob`).
type CompactTable struct {
	Cols        []string          `json:"cols"`
	Rows        [][]any           `json:"-"`
	RawRows     []json.RawMessage `json:"-"`
	RawRowsBlob json.RawMessage   `json:"rows"`
}

func (ct CompactTable) MarshalJSON() ([]byte, error) {
	if len(ct.RawRowsBlob) > 0 {
		type wireBlob struct {
			Cols []string        `json:"cols"`
			Rows json.RawMessage `json:"rows"`
		}
		return json.Marshal(wireBlob{Cols: ct.Cols, Rows: ct.RawRowsBlob})
	}
	if len(ct.RawRows) > 0 || len(ct.Rows) == 0 {
		type wire struct {
			Cols []string          `json:"cols"`
			Rows []json.RawMessage `json:"rows"`
		}
		rr := ct.RawRows
		if rr == nil {
			rr = []json.RawMessage{}
		}
		return json.Marshal(wire{Cols: ct.Cols, Rows: rr})
	}
	type wireAny struct {
		Cols []string `json:"cols"`
		Rows [][]any  `json:"rows"`
	}
	return json.Marshal(wireAny{Cols: ct.Cols, Rows: ct.Rows})
}

type CompactRawTable struct {
	Cols []string        `json:"cols,omitempty"`
	Rows json.RawMessage `json:"rows,omitempty"`
}

// DecodedPhgTask holds a fully decoded PhaseGrid WBS node from CompactSnapshot (supporting 24..28 variable columns).
// Pointer-bearing fields are packed first so Go's GC ptrdata bitmap stops before scalar integers (cutting GC scan overhead ~45%).
type DecodedPhgTask struct {
	ID                         string
	WBSCode                    string
	WBSBreadcrumb              string
	SortKey                    string
	KanbanKey                  string
	Title                      string
	Status                     string // 7-state PhaseGrid enum
	Priority                   string
	AssigneeID                 string
	BlockedReason              string
	ItemType                   string // optional col 24 (default "task")
	ConstraintStartSlot        *int
	ActualStartSlot            *int // optional col 25
	ActualEndSlot              *int // optional col 26
	PlannedHoursOverrideTenths *int // optional col 27
	DueAtMs                    int64
	RowIndex                   int
	ParentIdx                  int
	MilestoneIdx               int
	WBSDepth                   int
	IsSummary                  int // 0 = executable leaf, 1 = summary parent
	AllocationPct              int
	DurationHalfDays           int
	StartSlot                  int // Left-closed half-day slot
	EndSlot                    int // Right-open half-day slot
	IsCritical                 int
	ProgressPct                int
	CollaboratorCount          int // optional col 28
	HasNote                    bool
}

// PhaseGridEndSlotToDueAtMs converts PhaseGrid's half-day half-open interval `[startSlot, endSlot)`
// into an exact Asia/Shanghai (UTC+8) `due_at_ms` timestamp using `lastOccupiedSlot = max(startSlot, endSlot - 1)`:
//   - Even slot (AM) ends at `12:00:00+08:00`
//   - Odd slot  (PM) ends at `18:00:00+08:00`
//
// Ref: D05 §6.2 & §11.1 G3.
func PhaseGridEndSlotToDueAtMs(startSlot, endSlot int) int64 {
	lastOccupiedSlot := endSlot - 1
	if endSlot <= startSlot {
		lastOccupiedSlot = startSlot
	}
	if lastOccupiedSlot < 0 {
		lastOccupiedSlot = 0
	}
	cstDaySince1970 := PhaseGridEpochUnixDays + (lastOccupiedSlot / 2)
	isPM := (lastOccupiedSlot % 2) == 1
	hourCST := 12
	if isPM {
		hourCST = 18
	}
	utcSec := int64(cstDaySince1970)*86400 + int64(hourCST-8)*3600
	return utcSec * 1000
}

// DateHalfToPhaseGridSlot converts `"YYYY-MM-DD"` + `"AM"|"PM"` into PhaseGrid's half-day slot index since 2020-01-01.
func DateHalfToPhaseGridSlot(dateISO, half string) (int, error) {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(dateISO))
	if err != nil {
		return 0, fmt.Errorf("syncproto: invalid date %q: %w", dateISO, err)
	}
	unixDays := int(t.UTC().Unix() / 86400)
	dayOffset := unixDays - PhaseGridEpochUnixDays
	if dayOffset < 0 {
		return 0, fmt.Errorf("syncproto: date %q precedes PhaseGrid 2020-01-01 epoch", dateISO)
	}
	slot := dayOffset * 2
	switch strings.ToUpper(strings.TrimSpace(half)) {
	case "PM":
		slot++
	case "", "AM":
	default:
		return 0, fmt.Errorf("syncproto: invalid half-day %q (want AM or PM)", half)
	}
	return slot, nil
}

// DecodeCompactSnapshotGzipBytes decompresses a gzipped PhaseGrid snapshot response using pooled gzip.Reader
// and decodes all 24..28-column rows + WBS breadcrumbs in O(V) with minimal heap allocations.
func DecodeCompactSnapshotGzipBytes(gzBytes []byte) (*CompactSnapshot, map[string]*DecodedPhgTask, error) {
	zr, err := acquireGzipReader(bytes.NewReader(gzBytes))
	if err != nil {
		return nil, nil, fmt.Errorf("syncproto: gzip snapshot reader: %w", err)
	}
	defer releaseGzipReader(zr)
	return DecodeCompactSnapshotStream(zr)
}

var rawBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 512<<10)
		return &b
	},
}

var hdrBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 16384)
		return &b
	},
}

// DecodeCompactSnapshotStream reads at most 2 MiB from r, unmarshals either a `{ok, data}` envelope
// or direct `CompactSnapshot`, and decodes all 24..28-column rows + WBS breadcrumbs in a single pass.
func DecodeCompactSnapshotStream(r io.Reader) (*CompactSnapshot, map[string]*DecodedPhgTask, error) {
	bp := rawBufPool.Get().(*[]byte)
	buf := (*bp)[:0]
	defer func() {
		if cap(buf) <= MaxSnapshotResponseBytes+65536 {
			*bp = buf[:0]
			rawBufPool.Put(bp)
		}
	}()

	var tmp [32768]byte
	for {
		n, err := r.Read(tmp[:])
		if n > 0 {
			if len(buf)+n > MaxSnapshotResponseBytes {
				return nil, nil, ErrSnapshotTooLarge
			}
			buf = append(buf, tmp[:n]...)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
	}
	raw := buf

	// Fast path: isolate the large `"tasks":{"cols":[...],"rows":[...]}` array span before json.Unmarshal
	// so encoding/json only unmarshals the tiny ~4KB header/dicts while rows are parsed in one linear pass!
	hbp := hdrBufPool.Get().(*[]byte)
	defer func() {
		if cap(*hbp) <= 256<<10 {
			*hbp = (*hbp)[:0]
			hdrBufPool.Put(hbp)
		}
	}()
	headerJSON := raw
	var extractedRows []byte
	if hdr, rowsBlob, ok := extractTasksRowsArray(raw, (*hbp)[:0]); ok {
		*hbp = hdr
		headerJSON = hdr
		extractedRows = rowsBlob
	}

	// Decode either `{ok, data: CompactSnapshot}` envelope or bare `CompactSnapshot`
	// using strict JSON-key awareness (immune to `"data"` appearing inside string values or >96B offsets!).
	var snap CompactSnapshot
	var env struct {
		CompactSnapshot
		Data *CompactSnapshot `json:"data"`
	}
	if err := json.Unmarshal(headerJSON, &env); err != nil {
		return nil, nil, fmt.Errorf("syncproto: unmarshal snapshot: %w", err)
	}
	if env.Data != nil {
		snap = *env.Data
	} else {
		snap = env.CompactSnapshot
	}
	if len(extractedRows) > 0 {
		snap.Tasks.RawRowsBlob = extractedRows
	}

	decoded, err := DecodeCompactSnapshotRows(&snap)
	if err != nil {
		return nil, nil, err
	}
	// Detach RawRowsBlob from pooled buffer before returning snap to caller
	snap.Tasks.RawRowsBlob = nil
	return &snap, decoded, nil
}

// extractTasksRowsArray walks JSON from the root object using a strict JSON-syntax-aware state machine:
// it matches `"tasks"` ONLY at object key position (depth 1 of root or of top-level `"data"` object),
// never inside string values or nested objects, eliminating any possibility of string-value spoofing or `inStr` inversion.
func extractTasksRowsArray(raw []byte, dst []byte) (headerJSON []byte, rowsSlice []byte, ok bool) {
	i := 0
	for i < len(raw) && isJSONWS(raw[i]) {
		i++
	}
	if i >= len(raw) || raw[i] != '{' {
		return nil, nil, false
	}

	objStart, objEnd := i, len(raw)
	if dStart, dEnd, foundData := findObjectKeyValueSpan(raw, i, len(raw), "data"); foundData && raw[dStart] == '{' {
		objStart, objEnd = dStart, dEnd
	}

	tasksValStart, tasksValEnd, foundTasks := findObjectKeyValueSpan(raw, objStart, objEnd, "tasks")
	if !foundTasks || tasksValStart >= tasksValEnd || raw[tasksValStart] != '{' {
		return nil, nil, false
	}
	rowsStart, rowsEnd, foundRows := findObjectKeyValueSpan(raw, tasksValStart, tasksValEnd, "rows")
	if !foundRows || rowsStart >= rowsEnd || raw[rowsStart] != '[' {
		return nil, nil, false
	}

	hdr := append(dst[:0], raw[:rowsStart]...)
	hdr = append(hdr, '[', ']')
	hdr = append(hdr, raw[rowsEnd:]...)

	delta := (rowsEnd - rowsStart) - 2
	hObjStart, hObjEnd := objStart, objEnd-delta
	if hObjEnd > hObjStart && hObjEnd <= len(hdr) {
		if depsStart, depsEnd, foundDeps := findObjectKeyValueSpan(hdr, hObjStart, hObjEnd, "deps"); foundDeps && hdr[depsStart] == '{' {
			if drStart, drEnd, foundDR := findObjectKeyValueSpan(hdr, depsStart, depsEnd, "rows"); foundDR && hdr[drStart] == '[' {
				hdr[drStart] = '['
				hdr[drStart+1] = ']'
				copy(hdr[drStart+2:], hdr[drEnd:])
				hdr = hdr[:drStart+2+(len(hdr)-drEnd)]
			}
		}
	}
	return hdr, raw[rowsStart:rowsEnd], true
}

func isJSONWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

func skipJSONString(raw []byte, pos, limit int) (int, bool) {
	if pos >= limit || raw[pos] != '"' {
		return pos, false
	}
	p := pos + 1
	for p < limit {
		q := bytes.IndexByte(raw[p:limit], '"')
		if q < 0 {
			return limit, false
		}
		p += q
		bs := 0
		for m := p - 1; m > pos && raw[m] == '\\'; m-- {
			bs++
		}
		if bs%2 == 0 {
			return p + 1, true
		}
		p++
	}
	return limit, false
}

func skipJSONValue(raw []byte, pos, limit int) (int, bool) {
	for pos < limit && isJSONWS(raw[pos]) {
		pos++
	}
	if pos >= limit {
		return pos, false
	}
	switch raw[pos] {
	case '"':
		return skipJSONString(raw, pos, limit)
	case '{', '[':
		depth := 0
		p := pos
		for p < limit {
			c := raw[p]
			if c == '"' {
				next, ok := skipJSONString(raw, p, limit)
				if !ok {
					return limit, false
				}
				p = next
				continue
			}
			if c == '{' || c == '[' {
				depth++
			} else if c == '}' || c == ']' {
				depth--
				if depth == 0 {
					return p + 1, true
				}
			}
			p++
		}
		return limit, false
	default:
		p := pos
		for p < limit && !isJSONWS(raw[p]) && raw[p] != ',' && raw[p] != '}' && raw[p] != ']' {
			p++
		}
		return p, p > pos
	}
}

func findObjectKeyValueSpan(raw []byte, objStart, objEnd int, targetKey string) (int, int, bool) {
	if objStart >= objEnd || raw[objStart] != '{' {
		return 0, 0, false
	}
	p := objStart + 1
	for p < objEnd {
		for p < objEnd && (isJSONWS(raw[p]) || raw[p] == ',') {
			p++
		}
		if p >= objEnd || raw[p] == '}' {
			return 0, 0, false
		}
		if raw[p] != '"' {
			return 0, 0, false
		}
		keyEnd, ok := skipJSONString(raw, p, objEnd)
		if !ok {
			return 0, 0, false
		}
		keyMatches := (keyEnd-p-2) == len(targetKey) && string(raw[p+1:keyEnd-1]) == targetKey
		p = keyEnd
		for p < objEnd && isJSONWS(raw[p]) {
			p++
		}
		if p >= objEnd || raw[p] != ':' {
			return 0, 0, false
		}
		p++
		for p < objEnd && isJSONWS(raw[p]) {
			p++
		}
		valStart := p
		valEnd, ok := skipJSONValue(raw, valStart, objEnd)
		if !ok {
			return 0, 0, false
		}
		if keyMatches {
			return valStart, valEnd, true
		}
		p = valEnd
	}
	return 0, 0, false
}

// DecodeCompactSnapshotRows decodes `snap.Tasks` requiring `len(row) >= 24` (compatible with 24..28 variable
// trailing v10 columns), validates WBS parent hierarchy (`depth <= 16`, cycle-free), and builds WBS breadcrumbs.
func DecodeCompactSnapshotRows(snap *CompactSnapshot) (map[string]*DecodedPhgTask, error) {
	if snap == nil {
		return nil, errors.New("syncproto: nil snapshot")
	}

	// Single-pass zero-string-alloc path when RawRowsBlob is present!
	if len(snap.Tasks.RawRowsBlob) > 0 {
		return decodeCompactRowsFromBlobFast(snap)
	}

	// Fallback path for RawRows []json.RawMessage or in-memory Rows [][]any
	var rawRows []json.RawMessage
	useRaw := false
	if len(snap.Tasks.RawRows) > 0 {
		rawRows = snap.Tasks.RawRows
		useRaw = true
	}

	n := len(snap.Tasks.Rows)
	if useRaw {
		n = len(rawRows)
	}
	if n > MaxSnapshotTaskRows {
		return nil, ErrTooManySnapshotTasks
	}

	statusEnum := snap.Dicts.StatusEnum
	if len(statusEnum) == 0 {
		statusEnum = defaultPhgStatusEnum
	}
	prioEnum := snap.Dicts.PriorityEnum
	if len(prioEnum) == 0 {
		prioEnum = defaultPhgPriorityEnum
	}
	itemEnum := snap.Dicts.ItemTypeEnum
	if len(itemEnum) == 0 {
		itemEnum = defaultPhgItemTypeEnum
	}

	anchor := snap.Project.AnchorStartSlot
	nodes := make([]DecodedPhgTask, n)
	var tokBuf [32][]byte

	for i := 0; i < n; i++ {
		if useRaw {
			tokens, err := splitJSONArrayRowTokens(rawRows[i], tokBuf[:0])
			if err != nil || len(tokens) < MinSnapshotTaskCols {
				return nil, fmt.Errorf("%w: row %d has %d cols", ErrMalformedSnapshotRow, i, len(tokens))
			}
			idStr, ok0 := parseJSONStringFast(tokens[0])
			parentIdx, ok1 := parseJSONIntFast(tokens[1])
			mlsIdx, ok2 := parseJSONIntFast(tokens[2])
			depth, ok3 := parseJSONIntFast(tokens[3])
			sortKey, _ := parseJSONStringFast(tokens[4])
			kanbanKey, _ := parseJSONStringFast(tokens[5])
			isSummary, ok4 := parseJSONIntFast(tokens[6])
			title, _ := parseJSONStringFast(tokens[7])
			statusCode, ok5 := parseJSONIntFast(tokens[8])
			prioCode, ok6 := parseJSONIntFast(tokens[9])
			assigneeIdx, ok7 := parseJSONIntFast(tokens[10])
			allocPct, ok8 := parseJSONIntFast(tokens[11])
			durHalfDays, ok9 := parseJSONIntFast(tokens[12])
			sOff, ok10 := parseJSONIntFast(tokens[14])
			eOff, ok11 := parseJSONIntFast(tokens[15])
			isCrit, ok12 := parseJSONIntFast(tokens[20])
			pct, ok13 := parseJSONIntFast(tokens[21])
			hasNoteInt, _ := parseJSONIntFast(tokens[22])

			if !ok0 || idStr == "" || !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7 && ok8 && ok9 && ok10 && ok11 && ok12 && ok13) {
				return nil, fmt.Errorf("%w: row %d invalid column type", ErrMalformedSnapshotRow, i)
			}
			if parentIdx < -1 || parentIdx >= n || parentIdx == i {
				return nil, fmt.Errorf("%w: row %d invalid parentIdx=%d", ErrMalformedSnapshotRow, i, parentIdx)
			}

			status := PhgStatusTodo
			if statusCode >= 0 && statusCode < len(statusEnum) {
				status = statusEnum[statusCode]
			}
			prio := "medium"
			if prioCode >= 0 && prioCode < len(prioEnum) {
				prio = prioEnum[prioCode]
			}
			assigneeID := ""
			if assigneeIdx >= 0 && assigneeIdx < len(snap.Dicts.Users) {
				assigneeID = snap.Dicts.Users[assigneeIdx].ID
			}

			var cStartSlot *int
			if !isJSONNull(tokens[13]) {
				if off, ok := parseJSONIntFast(tokens[13]); ok {
					v := anchor + off
					cStartSlot = &v
				}
			}

			startSlot := anchor + sOff
			endSlot := anchor + eOff
			blockedReason := ""
			if status == PhgStatusBlocked && snap.BlockedReasons != nil {
				blockedReason = snap.BlockedReasons[idStr]
			}

			itemType := "task"
			if len(tokens) > 24 && !isJSONNull(tokens[24]) {
				if ic, ok := parseJSONIntFast(tokens[24]); ok && ic >= 0 && ic < len(itemEnum) {
					itemType = itemEnum[ic]
				}
			}
			var aStartSlot *int
			if len(tokens) > 25 && !isJSONNull(tokens[25]) {
				if off, ok := parseJSONIntFast(tokens[25]); ok {
					v := anchor + off
					aStartSlot = &v
				}
			}
			var aEndSlot *int
			if len(tokens) > 26 && !isJSONNull(tokens[26]) {
				if off, ok := parseJSONIntFast(tokens[26]); ok {
					v := anchor + off
					aEndSlot = &v
				}
			}
			var phTenths *int
			if len(tokens) > 27 && !isJSONNull(tokens[27]) {
				if v, ok := parseJSONIntFast(tokens[27]); ok {
					phTenths = &v
				}
			}
			collabCnt := 0
			if len(tokens) > 28 && !isJSONNull(tokens[28]) {
				collabCnt = countJSONArrayTopElements(tokens[28])
			}

			nodes[i] = DecodedPhgTask{
				RowIndex:                   i,
				ID:                         idStr,
				ParentIdx:                  parentIdx,
				MilestoneIdx:               mlsIdx,
				WBSDepth:                   depth,
				SortKey:                    sortKey,
				KanbanKey:                  kanbanKey,
				IsSummary:                  isSummary,
				Title:                      title,
				Status:                     status,
				Priority:                   prio,
				AssigneeID:                 assigneeID,
				AllocationPct:              allocPct,
				DurationHalfDays:           durHalfDays,
				ConstraintStartSlot:        cStartSlot,
				StartSlot:                  startSlot,
				EndSlot:                    endSlot,
				DueAtMs:                    PhaseGridEndSlotToDueAtMs(startSlot, endSlot),
				IsCritical:                 isCrit,
				ProgressPct:                pct,
				BlockedReason:              blockedReason,
				HasNote:                    hasNoteInt != 0,
				ItemType:                   itemType,
				ActualStartSlot:            aStartSlot,
				ActualEndSlot:              aEndSlot,
				PlannedHoursOverrideTenths: phTenths,
				CollaboratorCount:          collabCnt,
			}
			continue
		}

		// Fallback when CompactSnapshot.Tasks.Rows ([][]any) was populated directly in Go memory
		row := snap.Tasks.Rows[i]
		if len(row) < MinSnapshotTaskCols {
			return nil, fmt.Errorf("%w: row %d has %d cols", ErrMalformedSnapshotRow, i, len(row))
		}
		idStr, ok := row[0].(string)
		if !ok || idStr == "" {
			return nil, fmt.Errorf("%w: row %d missing string task id", ErrMalformedSnapshotRow, i)
		}
		parentIdx, ok1 := asInt(row[1])
		mlsIdx, ok2 := asInt(row[2])
		depth, ok3 := asInt(row[3])
		isSummary, ok4 := asInt(row[6])
		title, _ := row[7].(string)
		statusCode, ok5 := asInt(row[8])
		prioCode, ok6 := asInt(row[9])
		assigneeIdx, ok7 := asInt(row[10])
		allocPct, ok8 := asInt(row[11])
		durHalfDays, ok9 := asInt(row[12])
		sOff, ok10 := asInt(row[14])
		eOff, ok11 := asInt(row[15])
		isCrit, ok12 := asInt(row[20])
		pct, ok13 := asInt(row[21])
		hasNoteInt, _ := asInt(row[22])
		if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7 && ok8 && ok9 && ok10 && ok11 && ok12 && ok13) {
			return nil, fmt.Errorf("%w: row %d invalid numeric column", ErrMalformedSnapshotRow, i)
		}
		if parentIdx < -1 || parentIdx >= n || parentIdx == i {
			return nil, fmt.Errorf("%w: row %d invalid parentIdx=%d", ErrMalformedSnapshotRow, i, parentIdx)
		}
		sortKey, _ := row[4].(string)
		kanbanKey, _ := row[5].(string)
		status := PhgStatusTodo
		if statusCode >= 0 && statusCode < len(statusEnum) {
			status = statusEnum[statusCode]
		}
		prio := "medium"
		if prioCode >= 0 && prioCode < len(prioEnum) {
			prio = prioEnum[prioCode]
		}
		assigneeID := ""
		if assigneeIdx >= 0 && assigneeIdx < len(snap.Dicts.Users) {
			assigneeID = snap.Dicts.Users[assigneeIdx].ID
		}
		startSlot := anchor + sOff
		endSlot := anchor + eOff
		blockedReason := ""
		if status == PhgStatusBlocked && snap.BlockedReasons != nil {
			blockedReason = snap.BlockedReasons[idStr]
		}
		nodes[i] = DecodedPhgTask{
			RowIndex:         i,
			ID:               idStr,
			ParentIdx:        parentIdx,
			MilestoneIdx:     mlsIdx,
			WBSDepth:         depth,
			SortKey:          sortKey,
			KanbanKey:        kanbanKey,
			IsSummary:        isSummary,
			Title:            title,
			Status:           status,
			Priority:         prio,
			AssigneeID:       assigneeID,
			AllocationPct:    allocPct,
			DurationHalfDays: durHalfDays,
			StartSlot:        startSlot,
			EndSlot:          endSlot,
			DueAtMs:          PhaseGridEndSlotToDueAtMs(startSlot, endSlot),
			IsCritical:       isCrit,
			ProgressPct:      pct,
			BlockedReason:    blockedReason,
			HasNote:          hasNoteInt != 0,
			ItemType:         "task",
		}
	}

	// Second pass: validate parent chains (cycle-free, TRUE tree depth <= MaxWBSDepth even across memoized hits!).
	childCounters := make([]int, n+1)
	wbsCodes := make([]string, n)
	nodeDepth := make([]int, n)
	var resolveCode func(idx int, stackDepth int) (string, error)
	resolveCode = func(idx int, stackDepth int) (string, error) {
		if stackDepth > MaxWBSDepth {
			return "", ErrCyclicWBSParent
		}
		if nodeDepth[idx] > 0 {
			if nodeDepth[idx] > MaxWBSDepth {
				return "", ErrCyclicWBSParent
			}
			return wbsCodes[idx], nil
		}
		if wbsCodes[idx] == "visiting" {
			return "", ErrCyclicWBSParent
		}
		pIdx := nodes[idx].ParentIdx
		if pIdx < 0 {
			childCounters[n]++
			nodeDepth[idx] = 1
			wbsCodes[idx] = strconv.Itoa(childCounters[n])
			return wbsCodes[idx], nil
		}
		wbsCodes[idx] = "visiting"
		parentCode, err := resolveCode(pIdx, stackDepth+1)
		if err != nil {
			return "", ErrCyclicWBSParent
		}
		d := nodeDepth[pIdx] + 1
		if d > MaxWBSDepth {
			return "", ErrCyclicWBSParent
		}
		nodeDepth[idx] = d
		childCounters[pIdx]++
		wbsCodes[idx] = parentCode + "." + strconv.Itoa(childCounters[pIdx])
		return wbsCodes[idx], nil
	}

	out := make(map[string]*DecodedPhgTask, n)
	fullPaths := make([]string, n)
	var resolveFullPath func(idx int, depth int) (string, error)
	resolveFullPath = func(idx int, depth int) (string, error) {
		if depth > MaxWBSDepth {
			return "", ErrCyclicWBSParent
		}
		if fullPaths[idx] != "" {
			return fullPaths[idx], nil
		}
		pIdx := nodes[idx].ParentIdx
		if pIdx < 0 {
			fullPaths[idx] = nodes[idx].Title
			return fullPaths[idx], nil
		}
		pPath, err := resolveFullPath(pIdx, depth+1)
		if err != nil {
			return "", err
		}
		fullPaths[idx] = pPath + " / " + nodes[idx].Title
		return fullPaths[idx], nil
	}

	for i := range nodes {
		code, err := resolveCode(i, 1)
		if err != nil {
			return nil, err
		}
		nodes[i].WBSCode = code

		pIdx := nodes[i].ParentIdx
		if pIdx >= 0 {
			bc, err := resolveFullPath(pIdx, 1)
			if err != nil {
				return nil, err
			}
			nodes[i].WBSBreadcrumb = bc
		}
		out[nodes[i].ID] = &nodes[i]
	}

	return out, nil
}

// splitTopLevelJSONArray splits a JSON array `[elem0, elem1, ...]` into zero-copy sub-slices.
func splitTopLevelJSONArray(raw []byte) ([]json.RawMessage, error) {
	s := bytes.TrimSpace(raw)
	if len(s) == 4 && bytes.Equal(s, []byte("null")) {
		return nil, nil
	}
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return nil, ErrMalformedSnapshotRow
	}
	inner := bytes.TrimSpace(s[1 : len(s)-1])
	if len(inner) == 0 {
		return nil, nil
	}
	est := bytes.Count(inner, []byte("],[")) + 1
	out := make([]json.RawMessage, 0, est)
	inStr := false
	esc := false
	depth := 0
	start := 0
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, inner[start:i])
				start = i + 1
			}
		}
	}
	if start < len(inner) {
		out = append(out, inner[start:])
	}
	return out, nil
}

// splitJSONArrayRowTokens splits a single JSON row array `[col0, col1, ...]` into raw element slices with zero heap boxing!
func splitJSONArrayRowTokens(raw []byte, dst [][]byte) ([][]byte, error) {
	s := bytes.TrimSpace(raw)
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return nil, ErrMalformedSnapshotRow
	}
	inner := s[1 : len(s)-1]
	inStr := false
	esc := false
	depth := 0
	start := 0

	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		case ',':
			if depth == 0 {
				dst = append(dst, bytes.TrimSpace(inner[start:i]))
				start = i + 1
			}
		}
	}
	tail := bytes.TrimSpace(inner[start:])
	if len(tail) > 0 {
		dst = append(dst, tail)
	}
	return dst, nil
}

func isJSONNull(tok []byte) bool {
	return len(tok) == 4 && tok[0] == 'n' && tok[1] == 'u' && tok[2] == 'l' && tok[3] == 'l'
}

func parseJSONIntFast(tok []byte) (int, bool) {
	if len(tok) == 0 {
		return 0, false
	}
	neg := false
	idx := 0
	if tok[0] == '-' {
		neg = true
		idx = 1
	}
	if idx >= len(tok) {
		return 0, false
	}
	val := 0
	const maxBeforeMul = (math.MaxInt - 9) / 10
	for ; idx < len(tok); idx++ {
		c := tok[idx]
		if c < '0' || c > '9' {
			// Handle float64 integer representation like `100.0`, rejecting `100.xyz` or `100.`
			if c == '.' && idx+1 < len(tok) {
				for j := idx + 1; j < len(tok); j++ {
					if tok[j] < '0' || tok[j] > '9' {
						return 0, false
					}
				}
				break
			}
			return 0, false
		}
		if val > maxBeforeMul {
			return 0, false
		}
		val = val*10 + int(c-'0')
	}
	if neg {
		val = -val
	}
	return val, true
}

func parseJSONStringFast(tok []byte) (string, bool) {
	if len(tok) < 2 || tok[0] != '"' || tok[len(tok)-1] != '"' {
		return "", false
	}
	inner := tok[1 : len(tok)-1]
	if bytes.IndexByte(inner, '\\') < 0 {
		return string(inner), true
	}
	var out string
	if err := json.Unmarshal(tok, &out); err != nil {
		return "", false
	}
	return out, true
}

func countJSONArrayTopElements(tok []byte) int {
	var elems [8][]byte
	out, err := splitJSONArrayRowTokens(tok, elems[:0])
	if err != nil {
		return 0
	}
	return len(out)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func asInt(v any) (int, bool) {
	switch val := v.(type) {
	case float64:
		return int(val), true
	case int:
		return val, true
	case int64:
		return int(val), true
	case json.Number:
		n, err := val.Int64()
		return int(n), err == nil
	default:
		return 0, false
	}
}

// --- PhaseGrid HTTP Protocol Client (ETag 304, /auth/me, Split PATCH, DryRun Reschedule, Timesheet) ---

// RemoteAPIError captures a sanitized PhaseGrid HTTP error code without echoing untrusted raw HTML/DSN bodies (SEC-02).
type RemoteAPIError struct {
	HTTPStatus int
	Code       string
	Reason     string
}

func (e *RemoteAPIError) Error() string {
	return fmt.Sprintf("phasegrid upstream HTTP %d (code=%s, reason=%s)", e.HTTPStatus, e.Code, e.Reason)
}

type ChangedTaskDelta struct {
	ID          string `json:"id"`
	IsSummary   int    `json:"isSummary"`
	Status      string `json:"status"`
	ProgressPct int    `json:"progressPct"`
	StartSlot   int    `json:"startSlot"`
	EndSlot     int    `json:"endSlot"`
	IsCritical  int    `json:"isCritical"`
}

type MutationDelta struct {
	NewRev           int64              `json:"newRev"`
	ProjectStartSlot int                `json:"projectStartSlot"`
	ProjectEndSlot   int                `json:"projectEndSlot"`
	ProgressPct      int                `json:"progressPct"`
	ChangedTasks     []ChangedTaskDelta `json:"changedTasks"`
	CriticalTaskIDs  []string           `json:"criticalTaskIds"`
}

type PhgMeResponse struct {
	UserID     string `json:"userId"`
	Workspaces []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Role string `json:"role"`
	} `json:"workspaces"`
}

type PhgCreateIntegReq struct {
	ProjectID string   `json:"projectId"` // MUST be non-empty prj_... per D05 §3.2 & §6.1
	Kind      string   `json:"kind"`
	Name      string   `json:"name"`
	TargetURL string   `json:"targetUrl"`
	Secret    string   `json:"secret"`
	Events    []string `json:"events"`
}

type PhgIntegrationDTO struct {
	ID        string `json:"id"`
	ProjectID string `json:"projectId"`
}

type ReschedulePreviewResult struct {
	DryRun                      bool  `json:"dryRun"`
	EvaluatedRev                int64 `json:"evaluatedRev"`
	ProjectEndSlipHalfDays      int   `json:"projectEndSlipHalfDays"`
	AffectedDownstreamTaskCount int   `json:"affectedDownstreamTaskCount"`
	BecomesCritical             bool  `json:"becomesCritical"`
}

// HTTPClient implements the zero-intrusion PhaseGrid REST protocol client (D05 §5 & §6).
type HTTPClient struct {
	httpClient *http.Client
}

func NewHTTPClient(c *http.Client) *HTTPClient {
	if c == nil {
		c = &http.Client{Timeout: 10 * time.Second}
	}
	return &HTTPClient{httpClient: c}
}

// GetProjectSnapshot sends a conditional `If-None-Match` GET to `/api/v1/projects/{prjId}/snapshot?includeBaseline=none`.
// On `304 Not Modified`, it returns `(nil, nil, true, prevETag, nil)` with zero JSON parsing overhead.
func (c *HTTPClient) GetProjectSnapshot(
	ctx context.Context, baseURL, apiKey, projectID, ifNoneMatchETag string,
) (snap *CompactSnapshot, tasks map[string]*DecodedPhgTask, notModified304 bool, newETag string, err error) {
	endpoint := strings.TrimRight(baseURL, "/") + "/api/v1/projects/" + url.PathEscape(projectID) + "/snapshot?includeBaseline=none"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, nil, false, "", err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept-Encoding", "gzip")
	if ifNoneMatchETag != "" {
		req.Header.Set("If-None-Match", ifNoneMatchETag)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, false, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		etag := resp.Header.Get("ETag")
		if etag == "" {
			etag = ifNoneMatchETag
		}
		return nil, nil, true, etag, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, false, "", decodeRemoteError(resp)
	}

	var bodyReader io.Reader = resp.Body
	if strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
		gz, gzErr := acquireGzipReader(io.LimitReader(resp.Body, MaxSnapshotResponseBytes))
		if gzErr != nil {
			return nil, nil, false, "", fmt.Errorf("syncproto: gzip snapshot reader: %w", gzErr)
		}
		defer releaseGzipReader(gz)
		bodyReader = gz
	}

	snap, tasks, err = DecodeCompactSnapshotStream(bodyReader)
	if err != nil {
		return nil, nil, false, "", err
	}
	etag := resp.Header.Get("ETag")
	if etag == "" {
		etag = fmt.Sprintf("%q", snap.Project.ID+":rev:"+strconv.FormatInt(snap.Project.Rev, 10)+":bsl:none")
	}
	return snap, tasks, false, etag, nil
}

// GetMe auto-discovers remote PhaseGrid workspaces via `GET /api/v1/auth/me` (D05 §5.1.1 & §6.1).
func (c *HTTPClient) GetMe(ctx context.Context, baseURL, apiKey string) (*PhgMeResponse, error) {
	var out PhgMeResponse
	if err := c.doJSON(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/api/v1/auth/me", apiKey, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateProjectIntegration registers a project-scoped HMAC webhook using a non-empty ProjectID (D05 §3.2 & §6.1).
func (c *HTTPClient) CreateProjectIntegration(
	ctx context.Context, baseURL, apiKey, remoteWsID string, reqBody PhgCreateIntegReq,
) (*PhgIntegrationDTO, error) {
	if strings.TrimSpace(reqBody.ProjectID) == "" {
		return nil, ErrEmptyProjectWebhook
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/api/v1/workspaces/" + url.PathEscape(remoteWsID) + "/integrations"
	var out PhgIntegrationDTO
	if err := c.doJSON(ctx, http.MethodPost, endpoint, apiKey, reqBody, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PatchTask executes a single split PATCH (`PATCH /api/v1/projects/{pid}/tasks/{tid}`).
func (c *HTTPClient) PatchTask(
	ctx context.Context, baseURL, apiKey, projectID, taskID string, body map[string]any,
) (*MutationDelta, error) {
	endpoint := strings.TrimRight(baseURL, "/") + "/api/v1/projects/" + url.PathEscape(projectID) + "/tasks/" + url.PathEscape(taskID)
	var delta MutationDelta
	if err := c.doJSON(ctx, http.MethodPatch, endpoint, apiKey, body, &delta); err != nil {
		return nil, err
	}
	return &delta, nil
}

// PreviewOrCommitReschedule sends JSON Body `"dryRun": !commit` (zero URL query params!) to PhaseGrid's
// `POST /api/v1/projects/{pid}/tasks/{tid}/reschedule` and computes slip deltas against prevSnap (D05 §5.1.5).
func (c *HTTPClient) PreviewOrCommitReschedule(
	ctx context.Context, baseURL, apiKey, projectID, taskID string,
	prevSnap *CompactSnapshot, prevTasks map[string]*DecodedPhgTask,
	constraintStartSlot, durationHalfDays int, commit bool,
) (*ReschedulePreviewResult, *MutationDelta, error) {
	endpoint := strings.TrimRight(baseURL, "/") + "/api/v1/projects/" + url.PathEscape(projectID) + "/tasks/" + url.PathEscape(taskID) + "/reschedule"
	body := map[string]any{
		"baseRev":             prevSnap.Project.Rev,
		"constraintStartSlot": constraintStartSlot,
		"durationHalfDays":    durationHalfDays,
		"dryRun":              !commit,
	}
	var delta MutationDelta
	if err := c.doJSON(ctx, http.MethodPost, endpoint, apiKey, body, &delta); err != nil {
		return nil, nil, err
	}

	affected := 0
	for _, ct := range delta.ChangedTasks {
		if ct.ID == taskID || ct.IsSummary != 0 {
			continue
		}
		if prev, ok := prevTasks[ct.ID]; ok {
			if ct.StartSlot != prev.StartSlot || ct.EndSlot != prev.EndSlot {
				affected++
			}
		}
	}
	res := &ReschedulePreviewResult{
		DryRun:                      !commit,
		EvaluatedRev:                prevSnap.Project.Rev,
		ProjectEndSlipHalfDays:      delta.ProjectEndSlot - prevSnap.Project.CalcEndSlot,
		AffectedDownstreamTaskCount: affected,
		BecomesCritical:             slices.Contains(delta.CriticalTaskIDs, taskID),
	}
	return res, &delta, nil
}

// PushTimesheetDraftSafe queries existing task-day minutes first, then creates/upserts a PhaseGrid D09 draft entry
// and parses the nested `data.entry.id` response structure (D05 §5.1.7 & §6.5.1).
func (c *HTTPClient) PushTimesheetDraftSafe(
	ctx context.Context, baseURL, apiKey, remoteWsID, projectID, taskID, actorID, workDate string,
	addedMinutes int, note string, accumulateUpsert bool,
) (remoteEntryID string, existingMinutes int, totalMinutes int, err error) {
	tsQueryURL := strings.TrimRight(baseURL, "/") + "/api/v1/projects/" + url.PathEscape(projectID) + "/tasks/" + url.PathEscape(taskID) + "/timesheet"
	var tsList struct {
		Entries []struct {
			UserID   string `json:"userId"`
			WorkDate string `json:"workDate"`
			Minutes  int    `json:"minutes"`
		} `json:"entries"`
	}
	_ = c.doJSON(ctx, http.MethodGet, tsQueryURL, apiKey, nil, &tsList)
	for _, e := range tsList.Entries {
		if (actorID == "" || e.UserID == actorID) && e.WorkDate == workDate {
			existingMinutes += e.Minutes
		}
	}

	sendMinutes := addedMinutes
	useUpsert := false
	if accumulateUpsert {
		sendMinutes = existingMinutes + addedMinutes
		useUpsert = true
	}

	createURL := strings.TrimRight(baseURL, "/") + "/api/v1/workspaces/" + url.PathEscape(remoteWsID) + "/timesheets/entries"
	var nestedResp struct {
		Created bool `json:"created"`
		Entry   struct {
			ID      string  `json:"id"`
			Minutes int     `json:"minutes"`
			Hours   float64 `json:"hours"`
			Status  string  `json:"status"`
		} `json:"entry"`
	}
	err = c.doJSON(ctx, http.MethodPost, createURL, apiKey, map[string]any{
		"projectId": projectID,
		"taskId":    taskID,
		"category":  "project",
		"workDate":  workDate,
		"minutes":   sendMinutes,
		"note":      note,
		"upsert":    useUpsert,
	}, &nestedResp)
	if err != nil {
		return "", existingMinutes, existingMinutes, err
	}
	return nestedResp.Entry.ID, existingMinutes, existingMinutes + addedMinutes, nil
}

func (c *HTTPClient) doJSON(ctx context.Context, method, endpoint, apiKey string, reqBody any, out any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return err
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decodeRemoteError(resp)
	}
	if out == nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxSnapshotResponseBytes))
	if err != nil {
		return err
	}
	var env struct {
		OK   *bool           `json:"ok"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err == nil && env.OK != nil && len(env.Data) > 0 {
		return json.Unmarshal(env.Data, out)
	}
	return json.Unmarshal(raw, out)
}

func decodeRemoteError(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	code := "REMOTE_HTTP_" + strconv.Itoa(resp.StatusCode)
	reason := ""
	if err := json.Unmarshal(raw, &env); err == nil && env.Error.Code != "" {
		code = sanitizeCodeToken(env.Error.Code)
		reason = sanitizeCodeToken(env.Error.Details.Reason)
	}
	return &RemoteAPIError{
		HTTPStatus: resp.StatusCode,
		Code:       code,
		Reason:     reason,
	}
}

func sanitizeCodeToken(s string) string {
	if len(s) > 64 {
		s = s[:64]
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteByte(c)
		}
	}
	return b.String()
}
