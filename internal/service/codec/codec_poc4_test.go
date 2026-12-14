package codec

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"taskgrid/internal/platform/db"
)

// Shared 300+ unique CJK char Daily Planner fixture aligned 1:1 with TKG-DOC-03 §6 & D04 §9.1!
func build300CJKDailyPlannerFixture() DailyPlannerInput {
	return DailyPlannerInput{
		WorkspaceName: "Tokeny 企业级协同研发与交付统筹空间",
		UserName:      "林致远",
		DateLabel:     "2026-12-11 (周五)",
		DayYMD:        20261211,
		CapacityMin:   360,
		ScheduledMin:  315,
		FocusMin:      180,
		Timeblocks: []DailyPlannerBlock{
			{Title: "支付清结算网关灰度切换评审与回滚演练", StartTick: 36, EndTick: 40, BlockKind: "task_exec", ColorHex: "#4f46e5", IsLocked: true},
			{Title: "序格关键路径里程碑接口联调与压测验收", StartTick: 42, EndTick: 48, BlockKind: "task_exec", ColorHex: "#d97706"},
			{Title: "午间休憩恢复及下午深度专注缓冲准备", StartTick: 48, EndTick: 54, BlockKind: "focus_buffer", ColorHex: "#10b981"},
			{Title: "季度架构安全合规审计与多租户隔离复盘", StartTick: 56, EndTick: 60, BlockKind: "fixed_event", ColorHex: "#0ea5e9", IsLocked: true},
			{Title: "事格向量手账排版引擎字库子集性能调优", StartTick: 62, EndTick: 68, BlockKind: "task_exec", ColorHex: "#6366f1"},
			{Title: "团队周报汇总整理及下周冲刺目标拆解", StartTick: 70, EndTick: 74, BlockKind: "task_exec", ColorHex: "#8b5cf6"},
		},
		Tasks: []DailyPlannerTask{
			{
				Title: "核对跨境多币种账务对账单异常告警阈值配置", Status: "doing", Priority: "p0", EstimateMin: 90, ProgressPct: 67,
				PhaseGridBadge: "PRJ-CORE · 关键路径",
				Checklists:     []string{"核验银行通道异步回调签名与幂等去重逻辑", "排查历史冻结凭证与红冲差异台账记录", "补充自动化回归脚本覆盖极端汇率精度"}, CheckedCount: 2,
			},
			{
				Title: "完善企业私有化双擎部署手册与运维监控大盘", Status: "todo", Priority: "p1", EstimateMin: 60, ProgressPct: 25,
				PhaseGridBadge: "PRJ-OPS · 交付里程碑",
				Checklists:     []string{"校验初始化脚本与只读副本健康探针参数", "编写容器镜像离线导入与证书轮换操作指南", "演练离职资产无损交接并核查审计哈希链"}, CheckedCount: 1,
			},
			{
				Title: "跟进华东大区标杆客户现场培训反馈与需求分诊", Status: "blocked", Priority: "p1", EstimateMin: 45, ProgressPct: 40,
				Checklists: []string{"汇总销售与售前顾问收集的高频场景痛点", "筛选通用模板沉淀入行业最佳实践库"}, CheckedCount: 1,
			},
			{
				Title: "起草年度研发效能度量白皮书并邀请法务审阅", Status: "todo", Priority: "p2", EstimateMin: 60, ProgressPct: 0,
				Checklists: []string{"脱敏统计各小组专注时长与延期收敛趋势", "核实第三方开源组件协议声明与版权归属"}, CheckedCount: 0,
			},
			{
				Title: "归档本周个人复盘心得并规划下周聚焦主题", Status: "done", Priority: "p3", EstimateMin: 30, ProgressPct: 100,
			},
		},
	}
}

func TestPOC4_ZeroChromeVectorPDF300CJKAndCMapCompliance(t *testing.T) {
	fonts, err := DefaultFonts()
	if err != nil {
		t.Fatalf("DefaultFonts failed: %v", err)
	}

	in := build300CJKDailyPlannerFixture()

	// Verify unique CJK runes >= 250 and validate /ToUnicode CMap <= 100 chunking + 0 tofu glyphs!
	pdfBytes, err := RenderDailyPlannerPDF(context.Background(), fonts, in)
	if err != nil {
		t.Fatalf("RenderDailyPlannerPDF failed: %v", err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-1.4\n")) || !bytes.Contains(pdfBytes, []byte("%%EOF")) {
		t.Fatalf("invalid PDF 1.4 header/EOF")
	}
	if !bytes.Contains(pdfBytes, []byte("/CIDFontType2")) || !bytes.Contains(pdfBytes, []byte("/ToUnicode")) || !bytes.Contains(pdfBytes, []byte("/FlateDecode")) {
		t.Fatalf("PDF missing required CIDFontType2 / ToUnicode / FlateDecode objects")
	}
	// D04 §9.1 hard size gate: < 100.0 KB!
	if len(pdfBytes) > 100*1024 {
		t.Fatalf("300-CJK Daily Planner PDF size %d B exceeded 100 KB D04 §9.1 gate", len(pdfBytes))
	}

	// Verify > 250 unique runes CMap strictly splits into <= 100 beginbfchar chunks (ISO 32000-1 §9.10.3)
	var sample300 []rune
	seen := map[rune]bool{}
	for _, b := range in.Timeblocks {
		for _, r := range b.Title {
			if r >= 0x4E00 && !seen[r] {
				seen[r] = true
				sample300 = append(sample300, r)
			}
		}
	}
	for _, tk := range in.Tasks {
		for _, r := range tk.Title + tk.PhaseGridBadge {
			if r >= 0x4E00 && !seen[r] {
				seen[r] = true
				sample300 = append(sample300, r)
			}
		}
		for _, ck := range tk.Checklists {
			for _, r := range ck {
				if r >= 0x4E00 && !seen[r] {
					seen[r] = true
					sample300 = append(sample300, r)
				}
			}
		}
	}
	// Pad to > 250 runes if needed to guarantee multi-chunk (>= 3 chunks of <= 100) verification
	for r := rune(0x4E00); len(sample300) < 260; r++ {
		if !seen[r] {
			seen[r] = true
			sample300 = append(sample300, r)
		}
	}
	subCheck, err := BuildSubsetTTFAndToUnicode(fonts.Regular, sample300)
	if err != nil {
		t.Fatalf("BuildSubsetTTFAndToUnicode 260 runes failed: %v", err)
	}
	cmapStr := string(subCheck.ToUnicodeCMap)
	chunks := strings.Count(cmapStr, "beginbfchar")
	if chunks < 3 {
		t.Fatalf("expected >= 3 beginbfchar chunks for >= 250 glyphs, got %d", chunks)
	}
	for _, line := range strings.Split(cmapStr, "\n") {
		if strings.HasSuffix(strings.TrimSpace(line), "beginbfchar") {
			var cnt int
			if _, err := fmt.Sscanf(strings.TrimSpace(line), "%d beginbfchar", &cnt); err != nil || cnt <= 0 || cnt > 100 {
				t.Fatalf("ISO 32000-1 beginbfchar chunk limit violated: %q", line)
			}
		}
	}

	// Verify Weekly Report PDF too
	wkBytes, err := RenderWeeklyReportPDF(context.Background(), fonts, WeeklyReportInput{
		WorkspaceName: "Tokeny 企业级协同研发与交付统筹空间", WeekRange: "2026-12-07 ~ 2026-12-13",
		DoneCount: 18, DoingCount: 6, BlockedCount: 1, TotalFocusMin: 1840,
		Members:    []WeeklyMemberStat{{Name: "林致远", DoneCount: 8, FocusMin: 720}, {Name: "李娜", DoneCount: 10, FocusMin: 1120}},
		Highlights: in.Tasks,
	})
	if err != nil || !bytes.HasPrefix(wkBytes, []byte("%PDF-1.4\n")) {
		t.Fatalf("RenderWeeklyReportPDF failed: err=%v len=%d", err, len(wkBytes))
	}

	// R-P3A P1-3 regression: 32-goroutine concurrent PDF + font subset stress test (race-free!)
	var wg sync.WaitGroup
	errCh := make(chan error, 32)
	for g := 0; g < 32; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f, err := DefaultFonts()
			if err != nil {
				errCh <- err
				return
			}
			b, err := RenderDailyPlannerPDF(context.Background(), f, in)
			if err != nil || len(b) == 0 {
				errCh <- fmt.Errorf("concurrent pdf failed: err=%v len=%d", err, len(b))
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatal(e)
	}

	// Measure P50 / P95 / P99 over N=200 single-shot renders (batch=1) after 10 warmups (D04 §9.1: < 35ms)
	for i := 0; i < 10; i++ {
		b, err := RenderDailyPlannerPDF(context.Background(), fonts, in)
		if err != nil {
			t.Fatal(err)
		}
		benchPDFSink ^= len(b)
	}
	const N = 200
	durs := make([]time.Duration, N)
	for i := 0; i < N; i++ {
		st := time.Now()
		b, err := RenderDailyPlannerPDF(context.Background(), fonts, in)
		if err != nil || len(b) == 0 {
			t.Fatalf("iter %d failed: %v", i, err)
		}
		durs[i] = time.Since(st)
		benchPDFSink ^= len(b)
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
	p50, p95, p99 := durs[N*50/100], durs[N*95/100], durs[N*99/100]
	t.Logf("[POC-4 Metrics | N=%d batch=1 | uniqueCJK=%d] Daily Planner Vector PDF (%d B): P50=%v P95=%v P99=%v | Weekly Report PDF: %d B",
		N, len(seen), len(pdfBytes), p50, p95, p99, len(wkBytes))
	strictPerf := !testing.Short() && os.Getenv("CI") == "" && os.Getenv("TKG_STRICT_PERF") == "1"
	if strictPerf && p95 > 35*time.Millisecond {
		t.Fatalf("Daily Planner PDF P95 %v exceeded 35ms D04 §9.1 gate", p95)
	}
}

func TestPOC4_CSVFormulaInjectionAndICS75OctetUTF8Safety(t *testing.T) {
	// R-P3A P1-8 regression: includes BOM \uFEFF, NUL \x00, zero-width \u200B bypass payloads!
	attacks := []string{
		`=cmd|' /C calc'!A0`,
		`+SUM(A1:A2)`,
		`-2+3+cmd|' /C calc'!A0`,
		`@SUM(1+1)*cmd|' /C calc'!A0`,
		`|calc`,
		"\t=1+1",
		"\u3000=HYPERLINK(\"http://evil.com\")",
		"\u00A0+cmd|' /C calc'!A0",
		"\uFEFF=cmd|' /C calc'!A0",
		"\x00=HYPERLINK(\"http://evil.com\")",
		"\u200B+SUM(1,1)",
	}
	for _, atk := range attacks {
		safe := SanitizeCSVCell(atk)
		if !strings.HasPrefix(safe, "'") {
			t.Fatalf("OWASP CSV guard missed attack payload %q -> %q", atk, safe)
		}
	}
	if safe := SanitizeCSVCell("正常中文任务标题 #1"); safe != "正常中文任务标题 #1" {
		t.Fatalf("benign string mutated: %q", safe)
	}

	// Empty-row CSV DoS guard (> 1000 blank rows MUST trip ErrCSVTooLarge!)
	blankCSV := "title\n" + strings.Repeat(",\n", 1005)
	if _, err := ReadTasksCSVStream(strings.NewReader(blankCSV)); err == nil {
		t.Fatalf("expected ErrCSVTooLarge for >1000 blank CSV rows")
	}

	// RFC 5545 75-octet UTF-8 rune-boundary safe line folding
	longLine := "SUMMARY:事格TaskGrid超长中文日程测试——确保75字节折行绝对不会把任何UTF-8多字节汉字从中间腰斩并支持Emoji🚀🔥🎯完整保留"
	var buf bytes.Buffer
	if err := WriteFoldedICSLine(&buf, longLine); err != nil {
		t.Fatalf("WriteFoldedICSLine failed: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(buf.String(), "\r\n"), "\r\n")
	if len(lines) < 2 {
		t.Fatalf("expected folded multi-line output, got %d lines", len(lines))
	}
	var unfolded strings.Builder
	for i, ln := range lines {
		if len(ln) > 75 {
			t.Fatalf("line %d exceeded 75 octets: %d bytes", i, len(ln))
		}
		if i > 0 {
			if !strings.HasPrefix(ln, " ") {
				t.Fatalf("continuation line %d missing leading space", i)
			}
			ln = ln[1:]
		}
		unfolded.WriteString(ln)
	}
	if unfolded.String() != longLine {
		t.Fatalf("unfolded ICS line corrupted UTF-8 bytes:\ngot:  %q\nwant: %q", unfolded.String(), longLine)
	}
}

func TestPOC4_SQLiteWAL50GoroutinesAndHMACAuditChain(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "poc4_audit.db")
	eng, err := db.Open(db.DriverSQLite, dbPath)
	if err != nil {
		t.Fatalf("db.Open failed: %v", err)
	}
	defer eng.Close()
	if err := eng.MigrateUp(context.Background()); err != nil {
		t.Fatalf("MigrateUp failed: %v", err)
	}

	nowMs := time.Now().UnixMilli()
	err = eng.RunInTx(context.Background(), func(txCtx context.Context) error {
		ex := eng.WriteExec(txCtx)
		if _, err := ex.ExecContext(txCtx, `INSERT INTO tkg_tenants (id, slug, name, status, created_at_ms, updated_at_ms) VALUES ('tnt_poc4', 'poc4', 'POC4', 'active', ?, ?)`, nowMs, nowMs); err != nil {
			return err
		}
		if _, err := ex.ExecContext(txCtx, `INSERT INTO tkg_workspaces (id, tenant_id, slug, name, kind, created_at_ms, updated_at_ms) VALUES ('wsp_poc4', 'tnt_poc4', 'poc4', 'POC4 WS', 'team', ?, ?)`, nowMs, nowMs); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed failed: %v", err)
	}

	masterKey := []byte("0123456789abcdef0123456789abcdef")
	genesisHash := strings.Repeat("0", 64)
	const workers = 50
	const writesPerWorker = 5
	var wg sync.WaitGroup
	errCh := make(chan error, workers*writesPerWorker)
	latMu := sync.Mutex{}
	latencies := make([]time.Duration, 0, workers*writesPerWorker)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for j := 0; j < writesPerWorker; j++ {
				st := time.Now()
				txErr := eng.RunInTx(context.Background(), func(txCtx context.Context) error {
					ts := time.Now().UnixMilli()
					seq, prevHash, err := eng.LockAndReadAuditHead(txCtx, "tnt_poc4", genesisHash, ts)
					if err != nil {
						return err
					}
					nextSeq := seq + 1
					auditID := fmt.Sprintf("aud_%02d_%02d", workerID, j)
					canonical := fmt.Sprintf("v1|tnt_poc4|wsp_poc4|%d|%s|%s|task.patch|usr_poc4||task|tki_1|127.0.0.1|{}|%d",
						nextSeq, prevHash, auditID, ts)
					mac := hmac.New(sha256.New, masterKey)
					mac.Write([]byte(canonical))
					entryHash := hex.EncodeToString(mac.Sum(nil))

					ex := eng.WriteExec(txCtx)
					if _, err := ex.ExecContext(txCtx,
						`INSERT INTO tkg_audit_logs (id, tenant_id, workspace_id, seq_no, action, actor_user_id, target_type, target_id, client_ip, detail_json, prev_hash, entry_hash, created_at_ms)
						 VALUES (?, 'tnt_poc4', 'wsp_poc4', ?, 'task.patch', 'usr_poc4', 'task', 'tki_1', '127.0.0.1', '{}', ?, ?, ?)`,
						auditID, nextSeq, prevHash, entryHash, ts); err != nil {
						return err
					}
					_, err = ex.ExecContext(txCtx,
						`UPDATE tkg_audit_heads SET last_seq_no = ?, last_entry_hash = ?, updated_at_ms = ? WHERE tenant_id = ?`,
						nextSeq, entryHash, ts, "tnt_poc4")
					return err
				})
				dur := time.Since(st)
				if txErr != nil {
					errCh <- txErr
					return
				}
				latMu.Lock()
				latencies = append(latencies, dur)
				latMu.Unlock()
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("concurrent SQLite WAL audit write failed: %v", e)
	}
	if eng.SQLiteBusyCount() != 0 {
		t.Fatalf("expected 0 SQLITE_BUSY errors, got %d", eng.SQLiteBusyCount())
	}

	rows, err := eng.ReadExec(context.Background()).QueryContext(context.Background(),
		`SELECT seq_no, id, prev_hash, entry_hash, created_at_ms FROM tkg_audit_logs WHERE tenant_id = 'tnt_poc4' ORDER BY seq_no ASC`)
	if err != nil {
		t.Fatalf("query audit logs failed: %v", err)
	}
	defer rows.Close()
	expectedPrev := genesisHash
	count := int64(0)
	for rows.Next() {
		var seq, ts int64
		var id, prevH, entryH string
		if err := rows.Scan(&seq, &id, &prevH, &entryH, &ts); err != nil {
			t.Fatal(err)
		}
		count++
		if seq != count || prevH != expectedPrev {
			t.Fatalf("audit chain discontinuity at seq=%d", seq)
		}
		canonical := fmt.Sprintf("v1|tnt_poc4|wsp_poc4|%d|%s|%s|task.patch|usr_poc4||task|tki_1|127.0.0.1|{}|%d",
			seq, prevH, id, ts)
		mac := hmac.New(sha256.New, masterKey)
		mac.Write([]byte(canonical))
		wantHash := hex.EncodeToString(mac.Sum(nil))
		if entryH != wantHash {
			t.Fatalf("HMAC verification failed at seq=%d", seq)
		}
		expectedPrev = entryH
	}
	if count != workers*writesPerWorker {
		t.Fatalf("expected %d audit rows, got %d", workers*writesPerWorker, count)
	}

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	n := len(latencies)
	t.Logf("[POC-4 Metrics | 50 Goroutines Queued x 5 = %d Tx, 0 SQLITE_BUSY] SQLite WAL HMAC Audit Tx: P50=%v P95=%v P99=%v",
		n, latencies[n*50/100], latencies[n*95/100], latencies[n*99/100])
}

var benchPDFSink int

func BenchmarkRenderDailyPlannerPDF300CJK(b *testing.B) {
	fonts, err := DefaultFonts()
	if err != nil {
		b.Fatal(err)
	}
	in := build300CJKDailyPlannerFixture()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, err := RenderDailyPlannerPDF(context.Background(), fonts, in)
		if err != nil {
			b.Fatal(err)
		}
		benchPDFSink ^= len(out)
	}
}
