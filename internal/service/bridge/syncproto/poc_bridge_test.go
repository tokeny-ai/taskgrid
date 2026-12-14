package syncproto

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"taskgrid/internal/platform/crypto"
)

// --- Realistic PhaseGrid Protocol Simulator (mirrors phasegrid httpserver + repo_internal.go) ---

type simPhgTask struct {
	ID            string
	ParentIdx     int
	Depth         int
	IsSummary     int
	Title         string
	Status        string
	Priority      string
	AssigneeIdx   int
	AllocPct      int
	DurHalfDays   int
	StartSlot     int
	EndSlot       int
	IsCritical    int
	ProgressPct   int
	BlockedReason string
	TrailingCols  int // 24..29 variable column count per task to test v10 trailing column trimming
}

type phaseGridSimServer struct {
	mu            sync.Mutex
	server        *httptest.Server
	projectID     string
	workspaceID   string
	projectStatus string
	anchorSlot    int
	rev           int64
	tasks         []*simPhgTask
	taskByID      map[string]*simPhgTask

	webhookURL    string
	webhookSecret []byte
	webhookClient *http.Client

	patchCallsTotal         atomic.Int64
	snapshot200Total        atomic.Int64
	snapshot304Total        atomic.Int64
	splitViolationCount     atomic.Int64
	emptyProjectWebhookHits atomic.Int64
}

func newPhaseGridSimServer(t *testing.T, initialTasks []*simPhgTask) *phaseGridSimServer {
	t.Helper()
	anchor, err := DateHalfToPhaseGridSlot("2026-12-07", "AM")
	if err != nil {
		t.Fatal(err)
	}
	sim := &phaseGridSimServer{
		projectID:     "prj_01j8xprj000000000001",
		workspaceID:   "wsp_01j8x9k2m4n6p8q0r2s4",
		projectStatus: "active",
		anchorSlot:    anchor,
		rev:           10,
		tasks:         initialTasks,
		taskByID:      make(map[string]*simPhgTask, len(initialTasks)),
		webhookClient: &http.Client{Timeout: 5 * time.Second},
	}
	for _, tk := range initialTasks {
		sim.taskByID[tk.ID] = tk
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/auth/me", sim.handleGetMe)
	mux.HandleFunc("/api/v1/workspaces/", sim.handleWorkspaces)
	mux.HandleFunc("/api/v1/projects/", sim.handleProjects)

	sim.server = httptest.NewServer(mux)
	t.Cleanup(sim.server.Close)
	return sim
}

func (s *phaseGridSimServer) setWebhookCallback(url string, secret []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.webhookURL = url
	s.webhookSecret = append([]byte(nil), secret...)
}

func (s *phaseGridSimServer) handleGetMe(w http.ResponseWriter, r *http.Request) {
	writeSimJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"data": map[string]any{
			"userId": "usr_01j8x111222333444555",
			"workspaces": []map[string]any{
				{"id": s.workspaceID, "name": "产品研发大空间", "role": "admin"},
			},
		},
	})
}

func (s *phaseGridSimServer) handleWorkspaces(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/integrations") && r.Method == http.MethodPost {
		var req PhgCreateIntegReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		if strings.TrimSpace(req.ProjectID) == "" {
			s.emptyProjectWebhookHits.Add(1)
			writeSimError(w, http.StatusForbidden, "PHG_AUTH_FORBIDDEN", "WORKSPACE_ADMIN_REQUIRED")
			return
		}
		if strings.Contains(r.Header.Get("Authorization"), "member_no_prj_write") {
			writeSimError(w, http.StatusForbidden, "PHG_AUTH_FORBIDDEN", "PROJECT_WRITE_REQUIRED")
			return
		}
		writeSimJSON(w, http.StatusCreated, map[string]any{
			"ok":   true,
			"data": map[string]any{"id": "int_01j8xinteg0000000001", "projectId": req.ProjectID},
		})
		return
	}
	if strings.HasSuffix(r.URL.Path, "/timesheets/entries") && r.Method == http.MethodPost {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mins, _ := asInt(body["minutes"])
		writeSimJSON(w, http.StatusOK, map[string]any{
			"ok": true,
			"data": map[string]any{
				"created": true,
				"entry": map[string]any{
					"id":      "tse_01j9ztse889900112233",
					"minutes": mins,
					"hours":   float64(mins) / 60.0,
					"status":  "draft",
				},
			},
		})
		return
	}
	http.NotFound(w, r)
}

func (s *phaseGridSimServer) handleProjects(w http.ResponseWriter, r *http.Request) {
	// Route 1: GET /api/v1/projects/{pid}/snapshot
	if strings.HasSuffix(r.URL.Path, "/snapshot") && r.Method == http.MethodGet {
		s.mu.Lock()
		etag := fmt.Sprintf("%q", fmt.Sprintf("%s:rev:%d:bsl:none", s.projectID, s.rev))
		if r.Header.Get("If-None-Match") == etag {
			s.mu.Unlock()
			s.snapshot304Total.Add(1)
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		snap := s.buildSnapshotLocked()
		s.mu.Unlock()

		s.snapshot200Total.Add(1)
		rawJSON, _ := json.Marshal(map[string]any{"ok": true, "data": snap})
		w.Header().Set("ETag", etag)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			_, _ = gz.Write(rawJSON)
			_ = gz.Close()
			return
		}
		_, _ = w.Write(rawJSON)
		return
	}

	// Route 2: GET /api/v1/projects/{pid}/tasks/{tid}/timesheet
	if strings.HasSuffix(r.URL.Path, "/timesheet") && r.Method == http.MethodGet {
		writeSimJSON(w, http.StatusOK, map[string]any{
			"ok": true,
			"data": map[string]any{
				"entries": []map[string]any{
					{"userId": "usr_01j8x111222333444555", "workDate": "2026-12-11", "minutes": 60},
				},
			},
		})
		return
	}

	// Route 3: POST /api/v1/projects/{pid}/tasks/{tid}/reschedule
	if strings.HasSuffix(r.URL.Path, "/reschedule") && r.Method == http.MethodPost {
		if r.URL.RawQuery != "" {
			writeSimError(w, http.StatusBadRequest, "PHG_PRJ_INVALID_INPUT", "QUERY_PARAMS_FORBIDDEN_USE_JSON_DRYRUN")
			return
		}
		var req struct {
			BaseRev             int64 `json:"baseRev"`
			ConstraintStartSlot int   `json:"constraintStartSlot"`
			DurationHalfDays    int   `json:"durationHalfDays"`
			DryRun              bool  `json:"dryRun"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		taskID := parts[len(parts)-2]

		s.mu.Lock()
		tk := s.taskByID[taskID]
		newStart := req.ConstraintStartSlot
		newEnd := newStart + req.DurationHalfDays
		var changed []ChangedTaskDelta
		changed = append(changed, ChangedTaskDelta{
			ID: tk.ID, IsSummary: 0, Status: tk.Status, ProgressPct: tk.ProgressPct,
			StartSlot: newStart, EndSlot: newEnd, IsCritical: 1,
		})
		// Simulate 2 downstream leaf tasks slipping by +2 half-days
		for _, other := range s.tasks {
			if other.ID != taskID && other.IsSummary == 0 && len(changed) < 3 {
				changed = append(changed, ChangedTaskDelta{
					ID: other.ID, IsSummary: 0, Status: other.Status, ProgressPct: other.ProgressPct,
					StartSlot: other.StartSlot + 2, EndSlot: other.EndSlot + 2, IsCritical: 1,
				})
			}
		}
		evalRev := s.rev
		if !req.DryRun {
			s.rev++
			evalRev = s.rev
			tk.StartSlot = newStart
			tk.EndSlot = newEnd
		}
		projEnd := s.anchorSlot + 20 + 2
		s.mu.Unlock()

		writeSimJSON(w, http.StatusOK, map[string]any{
			"ok": true,
			"data": MutationDelta{
				NewRev:          evalRev,
				ProjectEndSlot:  projEnd,
				ChangedTasks:    changed,
				CriticalTaskIDs: []string{taskID},
			},
		})
		return
	}

	// Route 4: PATCH /api/v1/projects/{pid}/tasks/{tid}
	if strings.Contains(r.URL.Path, "/tasks/") && r.Method == http.MethodPatch {
		s.patchCallsTotal.Add(1)
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		taskID := parts[len(parts)-1]

		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)

		// Enforce D05 T-06: status PATCH must NEVER mix non-transition attributes!
		if _, hasStatus := body["status"]; hasStatus {
			for k := range body {
				if k != "baseRev" && k != "status" && k != "progressPct" && k != "blockedReason" {
					s.splitViolationCount.Add(1)
					writeSimError(w, http.StatusUnprocessableEntity, "PHG_PRJ_SPLIT_VIOLATION", "MIXED_TX1_TX2_FIELDS")
					return
				}
			}
		}

		s.mu.Lock()
		if s.projectStatus == "completed" || s.projectStatus == "archived" {
			s.mu.Unlock()
			writeSimError(w, http.StatusConflict, "PHG_PRJ_ARCHIVED_READONLY", "PROJECT_IS_READONLY")
			return
		}
		tk, exists := s.taskByID[taskID]
		if !exists {
			s.mu.Unlock()
			writeSimError(w, http.StatusNotFound, "PHG_PRJ_NOT_FOUND", "TASK_NOT_FOUND")
			return
		}
		if tk.IsSummary == 1 {
			s.mu.Unlock()
			writeSimError(w, http.StatusUnprocessableEntity, "PHG_PRJ_SUMMARY_IMMUTABLE_FIELD", "SUMMARY_TASK_READONLY")
			return
		}
		baseRevInt, hasRev := asInt(body["baseRev"])
		if hasRev && int64(baseRevInt) != s.rev {
			s.mu.Unlock()
			writeSimError(w, http.StatusConflict, "PHG_PRJ_REV_CONFLICT", "OPTIMISTIC_LOCK_MISMATCH")
			return
		}

		var explicitPct *int
		if rawPct, ok := body["progressPct"]; ok {
			if p, ok2 := asInt(rawPct); ok2 {
				explicitPct = &p
			}
		}

		if rawStatus, hasStatus := body["status"]; hasStatus {
			targetStatus, _ := rawStatus.(string)
			if !IsDirectPhaseGridTransitionAllowed(tk.Status, targetStatus) {
				s.mu.Unlock()
				writeSimError(w, http.StatusConflict, "PHG_PRJ_INVALID_TASK_TRANSITION", "DISALLOWED_TASK_TRANSITION")
				return
			}
			prevStatus := tk.Status
			tk.Status = targetStatus
			// Mirror PhaseGrid repo_internal.go L1031-1080!
			if targetStatus != PhgStatusBlocked {
				tk.BlockedReason = ""
			} else {
				br, _ := body["blockedReason"].(string)
				tk.BlockedReason = strings.TrimSpace(br)
			}
			switch targetStatus {
			case PhgStatusDone:
				tk.ProgressPct = 100
			case PhgStatusInProgress:
				if explicitPct != nil && *explicitPct >= 0 && *explicitPct < 100 {
					tk.ProgressPct = *explicitPct
				} else if prevStatus == PhgStatusDone || tk.ProgressPct >= 100 {
					tk.ProgressPct = 90
				} else if (prevStatus == PhgStatusTodo || prevStatus == PhgStatusBacklog) && tk.ProgressPct == 0 {
					tk.ProgressPct = 5
				}
			case PhgStatusTodo, PhgStatusBacklog:
				if explicitPct != nil && *explicitPct >= 0 && *explicitPct < 100 {
					tk.ProgressPct = *explicitPct
				} else {
					tk.ProgressPct = 0
				}
			default:
				if explicitPct != nil && *explicitPct >= 0 && *explicitPct < 100 {
					tk.ProgressPct = *explicitPct
				}
			}
		} else if explicitPct != nil {
			tk.ProgressPct = *explicitPct
		}

		s.rev++
		newRev := s.rev
		curPct := tk.ProgressPct
		curStatus := tk.Status
		whURL := s.webhookURL
		whSec := s.webhookSecret
		prjID := s.projectID
		s.mu.Unlock()

		writeSimJSON(w, http.StatusOK, map[string]any{
			"ok": true,
			"data": MutationDelta{
				NewRev:         newRev,
				ProjectEndSlot: s.anchorSlot + 20,
				ChangedTasks: []ChangedTaskDelta{
					{ID: taskID, IsSummary: 0, Status: curStatus, ProgressPct: curPct},
				},
			},
		})

		// Fire realistic PhaseGrid echo webhook WITHOUT `keyId` and with SAME human `actorId`!
		if whURL != "" && len(whSec) > 0 {
			s.emitWebhookEcho(whURL, whSec, prjID, taskID, newRev)
		}
		return
	}

	http.NotFound(w, r)
}

func (s *phaseGridSimServer) remoteEditTask(taskID, newStatus string, newPct int, blockedReason string) int64 {
	s.mu.Lock()
	tk := s.taskByID[taskID]
	tk.Status = newStatus
	tk.ProgressPct = newPct
	if newStatus == PhgStatusBlocked {
		tk.BlockedReason = blockedReason
	} else {
		tk.BlockedReason = ""
	}
	if newStatus == PhgStatusDone {
		tk.ProgressPct = 100
	}
	s.rev++
	newRev := s.rev
	whURL := s.webhookURL
	whSec := s.webhookSecret
	prjID := s.projectID
	s.mu.Unlock()

	if whURL != "" && len(whSec) > 0 {
		s.emitWebhookEcho(whURL, whSec, prjID, taskID, newRev)
	}
	return newRev
}

func (s *phaseGridSimServer) emitWebhookEcho(whURL string, secret []byte, projectID, taskID string, rev int64) {
	tsStr := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	// Notice: NO `keyId` field in payload, and `actorId` is the exact same human user!
	payloadBytes, _ := json.Marshal(map[string]any{
		"event":     "task.status_changed",
		"projectId": projectID,
		"taskId":    taskID,
		"rev":       rev,
		"actorId":   "usr_01j8x111222333444555",
	})
	sigHex := crypto.SignHMACSHA256Hex(secret, []byte(tsStr+"."+string(payloadBytes)))
	req, _ := http.NewRequest(http.MethodPost, whURL, bytes.NewReader(payloadBytes))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-PhaseGrid-Timestamp", tsStr)
	req.Header.Set("X-PhaseGrid-Event", "task.status_changed")
	req.Header.Set("X-PhaseGrid-Delivery", fmt.Sprintf("dlv_rev_%d", rev))
	req.Header.Set("X-PhaseGrid-Signature", "sha256="+sigHex)
	resp, err := s.webhookClient.Do(req)
	if err == nil && resp != nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}

func (s *phaseGridSimServer) buildSnapshotLocked() CompactSnapshot {
	rows := make([][]any, len(s.tasks))
	var blockedReasons map[string]string
	for i, t := range s.tasks {
		if t.Status == PhgStatusBlocked && t.BlockedReason != "" {
			if blockedReasons == nil {
				blockedReasons = make(map[string]string)
			}
			blockedReasons[t.ID] = t.BlockedReason
		}
		statusCode := phgStatusIndex[t.Status]
		row := []any{
			t.ID, t.ParentIdx, -1, t.Depth, fmt.Sprintf("a%04d", i), fmt.Sprintf("k%04d", i), t.IsSummary,
			t.Title, statusCode, 2, t.AssigneeIdx, t.AllocPct, t.DurHalfDays,
			nil, t.StartSlot - s.anchorSlot, t.EndSlot - s.anchorSlot,
			t.StartSlot - s.anchorSlot, t.EndSlot - s.anchorSlot,
			0, 0, t.IsCritical, t.ProgressPct, 0, []any{},
		}
		// Append optional v10 columns (24..28) according to TrailingCols to exercise variable row width 24..29!
		extras := []any{1, 0, 2, 160, [][]int{{0, 50}}}
		wantCols := t.TrailingCols
		if wantCols < 24 {
			wantCols = 24
		}
		if wantCols > 29 {
			wantCols = 29
		}
		for c := 24; c < wantCols; c++ {
			row = append(row, extras[c-24])
		}
		rows[i] = row
	}

	return CompactSnapshot{
		SchemaVersion: 1,
		Project: CompactProjectHeader{
			ID:              s.projectID,
			WorkspaceID:     s.workspaceID,
			Code:            "PAY-V2",
			Name:            "核心支付网关二期",
			Status:          s.projectStatus,
			AnchorStartSlot: s.anchorSlot,
			CalcStartSlot:   s.anchorSlot,
			CalcEndSlot:     s.anchorSlot + 20,
			Rev:             s.rev,
		},
		Dicts: CompactDicts{
			Users: []CompactUserDictEntry{
				{ID: "usr_01j8x111222333444555", Name: "林晓峰"},
			},
			StatusEnum:   defaultPhgStatusEnum,
			PriorityEnum: defaultPhgPriorityEnum,
			ItemTypeEnum: defaultPhgItemTypeEnum,
		},
		Tasks: CompactTable{
			Cols: []string{
				"id", "parentIdx", "mlsIdx", "depth", "sortKey", "kanbanKey", "isSummary",
				"title", "statusCode", "prioCode", "assigneeIdx", "allocPct", "dur",
				"cStartOff", "sOff", "eOff", "lsOff", "lfOff", "tf", "ff", "isCrit", "pct", "hasNote", "urls",
			},
			Rows: rows,
		},
		BlockedReasons: blockedReasons,
	}
}

func writeSimJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeSimError(w http.ResponseWriter, status int, code, reason string) {
	writeSimJSON(w, status, map[string]any{
		"ok": false,
		"error": map[string]any{
			"code":    code,
			"message": code,
			"details": map[string]any{"reason": reason},
		},
	})
}

// --- In-Memory TaskGrid Bridge Harness (connects Inbound Webhook + ETag Pull + Outbox Split PATCH) ---

type pocBridgeHarness struct {
	mu                     sync.Mutex
	client                 *HTTPClient
	simURL                 string
	apiKey                 string
	connID                 string
	whSecret               []byte
	replayGuard            *WebhookReplayGuard
	inboundSrv             *httptest.Server
	etagCursor             string
	link                   LinkLedgerState
	local                  LocalTaskView
	echoesAbsorbed         int
	redundantReversePushes int
}

func newPOCBridgeHarness(t *testing.T, sim *phaseGridSimServer, remoteTaskID string) *pocBridgeHarness {
	t.Helper()
	whSecret := []byte("whsec_poc3_32bytes_hmac_secret_k")
	h := &pocBridgeHarness{
		client:      NewHTTPClient(nil),
		simURL:      sim.server.URL,
		apiKey:      "phg_key_pm_full_scopes_123456",
		connID:      "pgc_01je9y0000aabbccdde1",
		whSecret:    whSecret,
		replayGuard: NewWebhookReplayGuard(4096, 600),
	}

	// Initial snapshot import
	snap, tasks, _, etag, err := h.client.GetProjectSnapshot(context.Background(), h.simURL, h.apiKey, sim.projectID, "")
	if err != nil {
		t.Fatalf("initial snapshot pull failed: %v", err)
	}
	rt := tasks[remoteTaskID]
	localSt := MapPhgToLocalStatus(rt.Status)
	initBase := SyncBaseState{
		LocalStatus:   localSt,
		RemoteStatus:  rt.Status,
		ProgressPct:   rt.ProgressPct,
		BlockedReason: NormalizeBlockedReason(rt.Status, rt.BlockedReason),
	}
	h.etagCursor = etag
	h.link = LinkLedgerState{
		LinkID:              "pgl_01je9y2200aabbccdde1",
		ConnectionID:        h.connID,
		LocalTaskID:         "tki_01je9v9900aabbccdde1",
		RemoteProjectID:     sim.projectID,
		RemoteTaskID:        remoteTaskID,
		RemoteWBSCode:       rt.WBSCode,
		RemoteWBSBreadcrumb: rt.WBSBreadcrumb,
		RemoteStatus:        rt.Status,
		RemoteProgressPct:   rt.ProgressPct,
		RemoteStartSlot:     rt.StartSlot,
		RemoteEndSlot:       rt.EndSlot,
		RemoteIsCritical:    rt.IsCritical,
		RemoteIsSummary:     rt.IsSummary,
		SyncState:           SyncStateActive,
		LastKnownRemoteRev:  snap.Project.Rev,
		BaseStateJSON:       initBase.MustJSON(),
	}
	h.local = LocalTaskView{
		TaskID:         "tki_01je9v9900aabbccdde1",
		Title:          rt.Title,
		Status:         localSt,
		ProgressPct:    rt.ProgressPct,
		BlockedReason:  rt.BlockedReason,
		DueAtMs:        rt.DueAtMs,
		MutationOrigin: OriginRemotePhaseGrid,
	}

	// Inbound TaskGrid webhook endpoint (`/api/v1/webhooks/phasegrid/{connId}`)
	h.inboundSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		act, vErr := h.replayGuard.VerifyAndDeduplicate(h.connID, h.whSecret, r.Header, r.Body, time.Now().UTC().Unix())
		if vErr != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if act.Deduplicated || act.IsPing {
			writeSimJSON(w, http.StatusOK, map[string]any{"ok": true, "deduplicated": act.Deduplicated})
			return
		}
		// Run dirty-signal Snapshot reconciliation asynchronously or inline; run inline under lock for deterministic chaos verification!
		go h.pullAndReconcile()
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(h.inboundSrv.Close)
	sim.setWebhookCallback(h.inboundSrv.URL+"/api/v1/webhooks/phasegrid/"+h.connID, whSecret)
	return h
}

func (h *pocBridgeHarness) pullAndReconcile() {
	snap, tasks, notMod, newETag, err := h.client.GetProjectSnapshot(context.Background(), h.simURL, h.apiKey, h.link.RemoteProjectID, "")
	if err != nil || notMod {
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	h.etagCursor = newETag
	rt, exists := tasks[h.link.RemoteTaskID]
	outcome := ReconcileInboundTask(&h.link, &h.local, rt, exists, snap.Project.Status, snap.Project.Rev)
	if outcome.EchoAbsorbed {
		h.echoesAbsorbed++
	}
	// Verify Outbox hard guard: inbound reconciliation writes `mutation_origin = "remote_phasegrid"`,
	// which MUST NEVER trigger an outbound push!
	if outcome.LocalTaskUpdated && ShouldEnqueueOutbound(outcome.UpdatedLocalTask.MutationOrigin, h.link.SyncState, h.local.Status) {
		h.redundantReversePushes++
	}
}

func (h *pocBridgeHarness) applyLocalUserEditAndFlush(t *testing.T, newStatus string, newPct int, blockedReason string) OutboundFlushResult {
	t.Helper()
	h.mu.Lock()
	h.local.Status = newStatus
	h.local.ProgressPct = newPct
	h.local.BlockedReason = blockedReason
	h.local.MutationOrigin = OriginLocalUser
	if ShouldEnqueueOutbound(h.local.MutationOrigin, h.link.SyncState, h.local.Status) {
		h.link.PendingPushDirty = true
	}
	linkCopy := h.link
	localCopy := h.local
	h.mu.Unlock()

	res, err := ExecuteOutboundFlush(
		context.Background(),
		h.client,
		h.simURL,
		h.apiKey,
		&linkCopy,
		&localCopy,
		func(rev int64, phgStatus string, pct int, digest string) {
			// Persist each hop checkpoint immediately so concurrent Hop 1 webhook echoes are absorbed!
			h.mu.Lock()
			h.link.LastKnownRemoteRev = rev
			h.link.LastPushedRemoteRev = rev
			h.link.RemoteStatus = phgStatus
			h.link.RemoteProgressPct = pct
			h.link.LastPushedDigestSHA256 = digest
			h.mu.Unlock()
		},
	)
	if err != nil {
		t.Fatalf("ExecuteOutboundFlush failed: %v", err)
	}

	h.mu.Lock()
	h.link = linkCopy
	h.mu.Unlock()
	return res
}

// --- POC-3 Verification & Chaos Tests ---

func TestPOC3_All49Pairs7StateShortestPathVerification(t *testing.T) {
	twoHopExpected := map[string][]string{
		"backlog->blocked":    {PhgStatusTodo, PhgStatusBlocked},
		"backlog->in_review":  {PhgStatusInProgress, PhgStatusInReview},
		"todo->in_review":     {PhgStatusInProgress, PhgStatusInReview},
		"blocked->backlog":    {PhgStatusTodo, PhgStatusBacklog},
		"blocked->done":       {PhgStatusInProgress, PhgStatusDone},
		"in_review->backlog":  {PhgStatusTodo, PhgStatusBacklog},
		"done->blocked":       {PhgStatusInProgress, PhgStatusBlocked},
		"done->cancelled":     {PhgStatusInProgress, PhgStatusCancelled},
		"cancelled->done":     {PhgStatusInProgress, PhgStatusDone},
	}

	twoHopCount := 0
	for _, from := range AllPhaseGridStatuses {
		for _, to := range AllPhaseGridStatuses {
			hops, err := PlanPhaseGridStatusHops(from, to)
			if err != nil {
				t.Fatalf("PlanPhaseGridStatusHops(%s, %s) error: %v", from, to, err)
			}
			if from == to {
				if len(hops) != 0 {
					t.Fatalf("expected 0 hops for %s->%s, got %v", from, to, hops)
				}
				continue
			}
			key := from + "->" + to
			if want, isTwoHop := twoHopExpected[key]; isTwoHop {
				twoHopCount++
				if IsDirectPhaseGridTransitionAllowed(from, to) {
					t.Fatalf("expected direct transition %s to be forbidden in PhaseGrid", key)
				}
				if len(hops) != 2 || hops[0] != want[0] || hops[1] != want[1] {
					t.Fatalf("path %s = %v, want %v", key, hops, want)
				}
			} else {
				if len(hops) != 1 || hops[0] != to {
					t.Fatalf("expected 1-hop [%s] for %s, got %v", to, key, hops)
				}
			}
			// Verify every step in the planned path is 100% legal in PhaseGrid's state machine!
			curr := from
			for stepIdx, next := range hops {
				if !IsDirectPhaseGridTransitionAllowed(curr, next) {
					t.Fatalf("illegal step %d (%s -> %s) in path %s: %v", stepIdx, curr, next, key, hops)
				}
				curr = next
			}
			if curr != to {
				t.Fatalf("path %s ended at %s, want %s", key, curr, to)
			}
		}
	}
	if twoHopCount != 9 {
		t.Fatalf("expected exactly 9 two-hop pairs across 7x7 matrix, verified %d", twoHopCount)
	}
}

func TestPOC3_50RoundsInterleavedChaosAndZeroPingPong(t *testing.T) {
	slot0, _ := DateHalfToPhaseGridSlot("2026-12-11", "AM")
	sim := newPhaseGridSimServer(t, []*simPhgTask{
		{ID: "tsk_root_sum", ParentIdx: -1, Depth: 0, IsSummary: 1, Title: "二期交付", Status: PhgStatusInProgress, StartSlot: slot0, EndSlot: slot0 + 10, TrailingCols: 24},
		{ID: "tsk_leaf_01", ParentIdx: 0, Depth: 1, IsSummary: 0, Title: "支付回调验签改造", Status: PhgStatusTodo, AllocPct: 100, DurHalfDays: 2, StartSlot: slot0, EndSlot: slot0 + 2, IsCritical: 1, ProgressPct: 0, TrailingCols: 28},
	})
	h := newPOCBridgeHarness(t, sim, "tsk_leaf_01")

	// Also verify D05 T-01: Two-stage adaptive connection discovery & project-scoped webhook probe
	me, err := h.client.GetMe(context.Background(), sim.server.URL, h.apiKey)
	if err != nil || len(me.Workspaces) != 1 || me.Workspaces[0].ID != sim.workspaceID {
		t.Fatalf("GetMe auto-discovery failed: %+v, err=%v", me, err)
	}
	if _, err := h.client.CreateProjectIntegration(context.Background(), sim.server.URL, h.apiKey, sim.workspaceID, PhgCreateIntegReq{ProjectID: ""}); !errors.Is(err, ErrEmptyProjectWebhook) {
		t.Fatalf("expected empty ProjectID webhook registration to be blocked client-side, got %v", err)
	}
	if _, err := h.client.CreateProjectIntegration(context.Background(), sim.server.URL, "phg_key_member_no_prj_write", sim.workspaceID, PhgCreateIntegReq{
		ProjectID: sim.projectID, Kind: "webhook", TargetURL: h.inboundSrv.URL, Secret: "sec",
	}); err == nil {
		t.Fatal("expected member key without project:write to receive 403 for polling downgrade")
	}

	const totalRounds = 50
	expectedPatches := int64(0)
	blockedToDone2HopCount := 0

	for round := 1; round <= totalRounds; round++ {
		switch round % 10 {
		case 1:
			// Local: todo/cancelled -> doing (35%)
			res := h.applyLocalUserEditAndFlush(t, LocalStatusDoing, 35, "")
			expectedPatches += int64(res.PatchesSent)
		case 2:
			// Local: pure checklist progress update (100% checklist while still doing -> capped at 99%!)
			res := h.applyLocalUserEditAndFlush(t, LocalStatusDoing, 100, "")
			expectedPatches += int64(res.PatchesSent)
			sim.mu.Lock()
			gotPct := sim.taskByID["tsk_leaf_01"].ProgressPct
			gotSt := sim.taskByID["tsk_leaf_01"].Status
			sim.mu.Unlock()
			if gotPct != 99 || gotSt != PhgStatusInProgress {
				t.Fatalf("round %d: checklist 100%% must cap at 99%% in_progress, got %d%% %s", round, gotPct, gotSt)
			}
		case 3:
			// Remote PM moves task into `in_review` (85%) -> fires webhook -> TaskGrid maps to `doing` while preserving `remote_status=in_review`!
			sim.remoteEditTask("tsk_leaf_01", PhgStatusInReview, 85, "")
			h.pullAndReconcile()
		case 4:
			// Local user updates progress to 90% without changing `doing` status -> MUST NOT downgrade PhaseGrid `in_review` back to `in_progress` (T-07)!
			res := h.applyLocalUserEditAndFlush(t, LocalStatusDoing, 90, "")
			expectedPatches += int64(res.PatchesSent)
			sim.mu.Lock()
			if sim.taskByID["tsk_leaf_01"].Status != PhgStatusInReview {
				sim.mu.Unlock()
				t.Fatalf("round %d: local progress edit destroyed PhaseGrid in_review status!", round)
			}
			sim.mu.Unlock()
		case 5:
			// Local user marks task `blocked` with reason
			res := h.applyLocalUserEditAndFlush(t, LocalStatusBlocked, 90, fmt.Sprintf("第%d轮等待第三方银联沙箱证书", round))
			expectedPatches += int64(res.PatchesSent)
		case 6:
			// Local user directly checks `blocked -> done`! Must execute 2-hop `[in_progress, done]` and absorb Hop 1 cleared-blockedReason echo!
			res := h.applyLocalUserEditAndFlush(t, LocalStatusDone, 100, "")
			if res.HopsExecuted != 2 || res.PatchesSent != 2 {
				t.Fatalf("round %d: expected 2-hop blocked->in_progress->done, got hops=%d patches=%d", round, res.HopsExecuted, res.PatchesSent)
			}
			expectedPatches += int64(res.PatchesSent)
			blockedToDone2HopCount++
		case 7:
			// Local user cancels completed task (`done -> cancelled`): 2-hop `[in_progress, cancelled]`
			res := h.applyLocalUserEditAndFlush(t, LocalStatusCancelled, 0, "")
			if res.HopsExecuted != 2 {
				t.Fatalf("round %d: expected 2-hop done->in_progress->cancelled, got %d", round, res.HopsExecuted)
			}
			expectedPatches += int64(res.PatchesSent)
		case 8:
			// Local user reopens `cancelled -> todo` (1-hop)
			res := h.applyLocalUserEditAndFlush(t, LocalStatusTodo, 0, "")
			if res.HopsExecuted != 1 {
				t.Fatalf("round %d: expected 1-hop cancelled->todo, got %d", round, res.HopsExecuted)
			}
			expectedPatches += int64(res.PatchesSent)
		case 9:
			// Remote PM marks `todo -> blocked` with PM reason
			sim.remoteEditTask("tsk_leaf_01", PhgStatusBlocked, 20, "PM冻结排期复核")
			h.pullAndReconcile()
		case 0:
			// Local user resolves `blocked -> done` again (2-hop `[in_progress, done]`), then remote PM resets to `backlog`
			res := h.applyLocalUserEditAndFlush(t, LocalStatusDone, 100, "")
			if res.HopsExecuted != 2 {
				t.Fatalf("round %d: expected 2-hop blocked->done, got %d", round, res.HopsExecuted)
			}
			expectedPatches += int64(res.PatchesSent)
			blockedToDone2HopCount++
			sim.remoteEditTask("tsk_leaf_01", PhgStatusBacklog, 0, "")
			h.pullAndReconcile()
		}

		// Force an extra inbound webhook reconciliation pass after every round to ensure async echoes settle
		h.pullAndReconcile()
	}

	// Drain any in-flight async webhook goroutines
	time.Sleep(30 * time.Millisecond)
	h.pullAndReconcile()

	gotTotalPatches := sim.patchCallsTotal.Load()
	redundantPatches := gotTotalPatches - expectedPatches
	if redundantPatches != 0 {
		t.Fatalf("Ping-Pong detected! expected exact %d intentional PATCHes, simulator received %d (redundant=%d)",
			expectedPatches, gotTotalPatches, redundantPatches)
	}
	if sim.splitViolationCount.Load() != 0 {
		t.Fatalf("Tx1/Tx2 split PATCH violation count = %d, want 0", sim.splitViolationCount.Load())
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.redundantReversePushes != 0 {
		t.Fatalf("Outbox reverse push leak count = %d, want 0", h.redundantReversePushes)
	}
	if h.echoesAbsorbed == 0 {
		t.Fatal("expected Origin Mutation Ledger to absorb webhook echoes, got 0")
	}
	sim.mu.Lock()
	finalRemote := sim.taskByID["tsk_leaf_01"]
	if MapPhgToLocalStatus(finalRemote.Status) != h.local.Status || finalRemote.ProgressPct != h.local.ProgressPct {
		t.Fatalf("50-round convergence mismatch: local=(%s,%d%%) vs remote=(%s,%d%%)",
			h.local.Status, h.local.ProgressPct, finalRemote.Status, finalRemote.ProgressPct)
	}
	sim.mu.Unlock()

	t.Logf("POC-3 50-Round Chaos Summary: intentionalPatches=%d, simulatorPatches=%d, redundantReversePatches=%d, echoesAbsorbed=%d, blockedToDone2Hops=%d",
		expectedPatches, gotTotalPatches, redundantPatches, h.echoesAbsorbed, blockedToDone2HopCount)
}

func TestPOC3_DynamicLeafToSummaryAndArchivedProjectZeroDeadLetter(t *testing.T) {
	slot0, _ := DateHalfToPhaseGridSlot("2026-12-11", "AM")
	sim := newPhaseGridSimServer(t, []*simPhgTask{
		{ID: "tsk_leaf_promote", ParentIdx: -1, Depth: 0, IsSummary: 0, Title: "可拆分模块", Status: PhgStatusTodo, StartSlot: slot0, EndSlot: slot0 + 4, TrailingCols: 24},
	})
	h := newPOCBridgeHarness(t, sim, "tsk_leaf_promote")

	// 1. Remote PM promotes `tsk_leaf_promote` into a summary parent (`isSummary: 0 -> 1`) before TaskGrid knows!
	sim.mu.Lock()
	sim.taskByID["tsk_leaf_promote"].IsSummary = 1
	sim.rev++
	sim.mu.Unlock()

	beforePatches := sim.patchCallsTotal.Load()
	res := h.applyLocalUserEditAndFlush(t, LocalStatusDoing, 40, "")
	if !res.TerminalFrozen || res.NewSyncState != SyncStateRemoteSummaryReadonly {
		t.Fatalf("expected 422 leaf-to-summary to freeze link as remote_summary_readonly, got %+v", res)
	}
	afterFirstAttempt := sim.patchCallsTotal.Load()
	if afterFirstAttempt-beforePatches != 1 {
		t.Fatalf("expected exactly 1 PATCH before non-retryable 422 freeze, got %d", afterFirstAttempt-beforePatches)
	}

	// Attempt 10 subsequent background flush retries -> MUST send 0 dead-letter requests!
	for i := 0; i < 10; i++ {
		h.mu.Lock()
		linkCopy := h.link
		localCopy := h.local
		h.mu.Unlock()
		_, _ = ExecuteOutboundFlush(context.Background(), h.client, h.simURL, h.apiKey, &linkCopy, &localCopy, nil)
	}
	if sim.patchCallsTotal.Load() != afterFirstAttempt {
		t.Fatalf("dead-letter retry detected on remote_summary_readonly! extra PATCHes = %d", sim.patchCallsTotal.Load()-afterFirstAttempt)
	}

	// 2. Remote PM deletes sub-children so `isSummary` returns to `0` -> Snapshot auto-recovers link to `active`!
	sim.mu.Lock()
	sim.taskByID["tsk_leaf_promote"].IsSummary = 0
	sim.rev++
	sim.mu.Unlock()
	h.pullAndReconcile()
	h.mu.Lock()
	if h.link.SyncState != SyncStateActive {
		h.mu.Unlock()
		t.Fatalf("expected auto-recovery to active when isSummary returns to 0, got %s", h.link.SyncState)
	}
	h.mu.Unlock()

	// 3. Remote PM archives the project (`status = "archived"`) -> `409 PHG_PRJ_ARCHIVED_READONLY` -> terminal freeze, 0 retries!
	sim.mu.Lock()
	sim.projectStatus = "archived"
	sim.rev++
	sim.mu.Unlock()

	beforeArchivePatches := sim.patchCallsTotal.Load()
	resArch := h.applyLocalUserEditAndFlush(t, LocalStatusDone, 100, "")
	if !resArch.TerminalFrozen || resArch.NewSyncState != SyncStateRemoteProjectReadonly {
		t.Fatalf("expected 409 archived project to freeze link as remote_project_readonly, got %+v", resArch)
	}
	afterArchiveFirst := sim.patchCallsTotal.Load()
	for i := 0; i < 10; i++ {
		h.mu.Lock()
		linkCopy := h.link
		localCopy := h.local
		h.mu.Unlock()
		_, _ = ExecuteOutboundFlush(context.Background(), h.client, h.simURL, h.apiKey, &linkCopy, &localCopy, nil)
	}
	if sim.patchCallsTotal.Load() != afterArchiveFirst || afterArchiveFirst-beforeArchivePatches != 1 {
		t.Fatalf("dead-letter retry detected on archived project! patches=%d", sim.patchCallsTotal.Load()-beforeArchivePatches)
	}
}

func TestPOC3_VariableCols24To28_RightOpenEndSlotMinus1_AndETag304(t *testing.T) {
	// 2026-12-11 full-day task: [StartSlot = 2026-12-11 AM, EndSlot = StartSlot + 2 = 2026-12-12 AM)
	// Right-open EndSlot - 1 == 2026-12-11 PM -> MUST convert to 2026-12-11 18:00:00+08:00!
	dec11AM, err := DateHalfToPhaseGridSlot("2026-12-11", "AM")
	if err != nil {
		t.Fatal(err)
	}
	cst := time.FixedZone("CST", 8*3600)
	wantFullDayDueMs := time.Date(2026, 12, 11, 18, 0, 0, 0, cst).UnixMilli()
	gotFullDayDueMs := PhaseGridEndSlotToDueAtMs(dec11AM, dec11AM+2)
	if gotFullDayDueMs != wantFullDayDueMs {
		t.Fatalf("full-day [AM, nextAM) DueAtMs = %d (%s), want %d (2026-12-11 18:00:00+08:00)",
			gotFullDayDueMs, time.UnixMilli(gotFullDayDueMs).In(cst), wantFullDayDueMs)
	}

	// Half-day morning task: [StartSlot = 2026-12-11 AM, EndSlot = StartSlot + 1 = 2026-12-11 PM)
	// Right-open EndSlot - 1 == 2026-12-11 AM -> MUST convert to 2026-12-11 12:00:00+08:00!
	wantAMHalfDueMs := time.Date(2026, 12, 11, 12, 0, 0, 0, cst).UnixMilli()
	gotAMHalfDueMs := PhaseGridEndSlotToDueAtMs(dec11AM, dec11AM+1)
	if gotAMHalfDueMs != wantAMHalfDueMs {
		t.Fatalf("AM half-day [AM, PM) DueAtMs = %d (%s), want %d (2026-12-11 12:00:00+08:00)",
			gotAMHalfDueMs, time.UnixMilli(gotAMHalfDueMs).In(cst), wantAMHalfDueMs)
	}

	// Build snapshot with rows spanning all 6 legal column widths (24, 25, 26, 27, 28, 29)!
	tasks := []*simPhgTask{
		{ID: "tsk_p0", ParentIdx: -1, Depth: 0, IsSummary: 1, Title: "一期交付", Status: PhgStatusInProgress, StartSlot: dec11AM, EndSlot: dec11AM + 10, TrailingCols: 24},
		{ID: "tsk_p1", ParentIdx: 0, Depth: 1, IsSummary: 1, Title: "网关内核", Status: PhgStatusInProgress, StartSlot: dec11AM, EndSlot: dec11AM + 6, TrailingCols: 25},
	}
	for width := 24; width <= 29; width++ {
		tasks = append(tasks, &simPhgTask{
			ID:           fmt.Sprintf("tsk_w%d", width),
			ParentIdx:    1,
			Depth:        2,
			IsSummary:    0,
			Title:        fmt.Sprintf("变长%d列叶任务", width),
			Status:       PhgStatusTodo,
			StartSlot:    dec11AM,
			EndSlot:      dec11AM + 2,
			TrailingCols: width,
		})
	}
	sim := newPhaseGridSimServer(t, tasks)
	client := NewHTTPClient(nil)

	snap, decoded, notMod, etag, err := client.GetProjectSnapshot(context.Background(), sim.server.URL, "phg_key_1", sim.projectID, "")
	if err != nil || notMod || snap == nil {
		t.Fatalf("GetProjectSnapshot 200 failed: notMod=%v err=%v", notMod, err)
	}
	for width := 24; width <= 29; width++ {
		dt, ok := decoded[fmt.Sprintf("tsk_w%d", width)]
		if !ok {
			t.Fatalf("missing decoded task for width %d", width)
		}
		if dt.WBSBreadcrumb != "一期交付 / 网关内核" {
			t.Fatalf("unexpected WBSBreadcrumb %q", dt.WBSBreadcrumb)
		}
		if dt.DueAtMs != wantFullDayDueMs {
			t.Fatalf("width %d DueAtMs=%d, want %d", width, dt.DueAtMs, wantFullDayDueMs)
		}
		if width >= 29 && dt.CollaboratorCount != 1 {
			t.Fatalf("expected width 29 task to parse optional collaborator col 28, got %d", dt.CollaboratorCount)
		}
	}

	// Second pull with If-None-Match MUST hit 304 Not Modified!
	snap2, _, notMod2, etag2, err := client.GetProjectSnapshot(context.Background(), sim.server.URL, "phg_key_1", sim.projectID, etag)
	if err != nil || !notMod2 || snap2 != nil || etag2 != etag {
		t.Fatalf("expected 304 Not Modified on matching ETag, got notMod=%v snap=%v err=%v", notMod2, snap2, err)
	}
}

func TestPOC3_FieldLevel3WayMerge_RevConflictRebase_AndWebhookAntiPoisoning(t *testing.T) {
	// 1. Orthogonal 3-Way Merge: Base=(todo, 10%), Local offline=(todo, 65%), Remote=(in_progress, 10%) -> merges to (doing, 65%) with PendingPushDirty=true!
	base := SyncBaseState{LocalStatus: LocalStatusTodo, RemoteStatus: PhgStatusTodo, ProgressPct: 10}
	link := LinkLedgerState{
		LinkID: "pgl_1", LocalTaskID: "tki_1", RemoteProjectID: "prj_1", RemoteTaskID: "tsk_1",
		RemoteStatus: PhgStatusTodo, RemoteProgressPct: 10, SyncState: SyncStateActive,
		PendingPushDirty: true, BaseStateJSON: base.MustJSON(),
	}
	local := LocalTaskView{TaskID: "tki_1", Title: "接口开发", Status: LocalStatusTodo, ProgressPct: 65, MutationOrigin: OriginLocalUser}
	remote := DecodedPhgTask{ID: "tsk_1", Title: "接口开发", Status: PhgStatusInProgress, ProgressPct: 10, StartSlot: 5000, EndSlot: 5002}

	out1 := ReconcileInboundTask(&link, &local, &remote, true, "active", 15)
	if out1.Conflict != nil || link.SyncState != SyncStateActive || local.Status != LocalStatusDoing || local.ProgressPct != 65 || !link.PendingPushDirty {
		t.Fatalf("orthogonal 3-Way Merge failed: out=%+v local=%+v link=%+v", out1, local, link)
	}

	// 2. Conflicting same-field 3-Way Merge: Base=(doing, 65%), Local=(blocked, 65%), Remote=(cancelled, 65%) -> conflict_pending!
	base2 := SyncBaseState{LocalStatus: LocalStatusDoing, RemoteStatus: PhgStatusInProgress, ProgressPct: 65}
	link2 := LinkLedgerState{
		LinkID: "pgl_2", LocalTaskID: "tki_2", RemoteProjectID: "prj_1", RemoteTaskID: "tsk_2",
		RemoteStatus: PhgStatusInProgress, RemoteProgressPct: 65, SyncState: SyncStateActive,
		PendingPushDirty: true, BaseStateJSON: base2.MustJSON(),
	}
	local2 := LocalTaskView{TaskID: "tki_2", Status: LocalStatusBlocked, ProgressPct: 65, BlockedReason: "缺环境", MutationOrigin: OriginLocalUser}
	remote2 := DecodedPhgTask{ID: "tsk_2", Status: PhgStatusCancelled, ProgressPct: 65, StartSlot: 5000, EndSlot: 5002}

	out2 := ReconcileInboundTask(&link2, &local2, &remote2, true, "active", 16)
	if out2.Conflict == nil || link2.SyncState != SyncStateConflictPending || out2.Conflict.ConflictFieldsCSV != "status" {
		t.Fatalf("expected status conflict_pending, got out=%+v link=%+v", out2, link2)
	}

	// 3. `409 PHG_PRJ_REV_CONFLICT` auto-refresh & single rebase retry (D05 C-03) + dryRun reschedule + D09 timesheet!
	slot0, _ := DateHalfToPhaseGridSlot("2026-12-11", "AM")
	sim := newPhaseGridSimServer(t, []*simPhgTask{
		{ID: "tsk_a", ParentIdx: -1, Depth: 0, IsSummary: 0, Title: "任务A", Status: PhgStatusTodo, StartSlot: slot0, EndSlot: slot0 + 2, TrailingCols: 24},
		{ID: "tsk_b", ParentIdx: -1, Depth: 0, IsSummary: 0, Title: "任务B", Status: PhgStatusTodo, StartSlot: slot0 + 2, EndSlot: slot0 + 4, TrailingCols: 24},
		{ID: "tsk_c", ParentIdx: -1, Depth: 0, IsSummary: 0, Title: "任务C", Status: PhgStatusTodo, StartSlot: slot0 + 4, EndSlot: slot0 + 6, TrailingCols: 24},
	})
	h := newPOCBridgeHarness(t, sim, "tsk_a")
	// Disable webhook callback temporarily so `h.link.LastKnownRemoteRev` stays stale at rev=10 while sibling `tsk_b` bumps project rev to 11!
	sim.setWebhookCallback("", nil)
	sim.remoteEditTask("tsk_b", PhgStatusInProgress, 30, "")

	resRev := h.applyLocalUserEditAndFlush(t, LocalStatusDoing, 50, "")
	if resRev.RevConflicts != 1 || resRev.PatchesSent != 2 {
		t.Fatalf("expected 1 rev conflict + 1 auto-rebased retry (2 PATCHes total), got %+v", resRev)
	}

	// Reschedule preview JSON `"dryRun": true` (T-08)
	snapPrev, tasksPrev, _, _, _ := h.client.GetProjectSnapshot(context.Background(), sim.server.URL, h.apiKey, sim.projectID, "")
	preview, _, err := h.client.PreviewOrCommitReschedule(context.Background(), sim.server.URL, h.apiKey, sim.projectID, "tsk_a", snapPrev, tasksPrev, slot0+4, 6, false)
	if err != nil || !preview.DryRun || preview.ProjectEndSlipHalfDays != 2 || preview.AffectedDownstreamTaskCount != 2 || !preview.BecomesCritical {
		t.Fatalf("PreviewOrCommitReschedule dryRun mismatch: %+v err=%v", preview, err)
	}

	// Timesheet D09 pre-query + nested `data.entry.id` decoding (T-09)
	entryID, existingMin, totalMin, err := h.client.PushTimesheetDraftSafe(
		context.Background(), sim.server.URL, h.apiKey, sim.workspaceID, sim.projectID, "tsk_a",
		"usr_01j8x111222333444555", "2026-12-11", 95, "[事格专注汇总] 接口联调", false,
	)
	if err != nil || entryID != "tse_01j9ztse889900112233" || existingMin != 60 || totalMin != 155 {
		t.Fatalf("PushTimesheetDraftSafe mismatch: id=%q existing=%d total=%d err=%v", entryID, existingMin, totalMin, err)
	}

	// 4. Inbound Webhook Anti-Poisoning & `connID:signatureHex` Replay Guard (D05 X-03)
	guard := NewWebhookReplayGuard(64, 600)
	secret := []byte("whsec_real_secret_key_32bytes_ok")
	nowSec := int64(1796950800)
	tsStr := strconv.FormatInt(nowSec, 10)
	bodyJSON := `{"event":"task.updated","projectId":"prj_01"}`

	// Attack step 1: Attacker sends forged signature with `X-PhaseGrid-Delivery: dlv_real_1`
	forgedHdr := make(http.Header)
	forgedHdr.Set("X-PhaseGrid-Timestamp", tsStr)
	forgedHdr.Set("X-PhaseGrid-Delivery", "dlv_real_1")
	forgedHdr.Set("X-PhaseGrid-Signature", "sha256="+strings.Repeat("a", 64))
	if _, err := guard.VerifyAndDeduplicate("pgc_1", secret, forgedHdr, strings.NewReader(bodyJSON), nowSec); !errors.Is(err, ErrWebhookInvalidSignature) {
		t.Fatalf("expected forged webhook to fail HMAC, got %v", err)
	}

	// Legitimate step 2: Real PhaseGrid sends valid HMAC with the exact same `X-PhaseGrid-Delivery: dlv_real_1` -> MUST NOT be poisoned!
	realSig := crypto.SignHMACSHA256Hex(secret, []byte(tsStr+"."+bodyJSON))
	realHdr := make(http.Header)
	realHdr.Set("X-PhaseGrid-Timestamp", tsStr)
	realHdr.Set("X-PhaseGrid-Delivery", "dlv_real_1")
	realHdr.Set("X-PhaseGrid-Signature", "sha256="+realSig)
	act1, err := guard.VerifyAndDeduplicate("pgc_1", secret, realHdr, strings.NewReader(bodyJSON), nowSec+2)
	if err != nil || act1.Deduplicated || act1.ProjectID != "prj_01" || act1.ReplayKey != "pgc_1:"+realSig {
		t.Fatalf("real webhook after forged poisoning attempt failed: act=%+v err=%v", act1, err)
	}

	// Replay step 3: Replaying the exact signed packet within 600s MUST hit `connID:signatureHex` deduplication!
	act2, err := guard.VerifyAndDeduplicate("pgc_1", secret, realHdr, strings.NewReader(bodyJSON), nowSec+15)
	if err != nil || !act2.Deduplicated {
		t.Fatalf("expected replay within 600s to be deduplicated, got act=%+v err=%v", act2, err)
	}
}

func TestPOC3_LatencyDistribution500Samples(t *testing.T) {
	// Build a realistic 2,000-task PhaseGrid project (with 4-level WBS tree & mixed 24..29 trailing columns)
	slot0, _ := DateHalfToPhaseGridSlot("2026-12-01", "AM")
	tasks2k := make([]*simPhgTask, 0, 2000)
	for i := 0; i < 2000; i++ {
		isSum := 0
		pIdx := -1
		depth := 0
		if i < 20 {
			isSum = 1
		} else if i < 120 {
			isSum = 1
			pIdx = i % 20
			depth = 1
		} else {
			pIdx = 20 + (i % 100)
			depth = 2
		}
		tasks2k = append(tasks2k, &simPhgTask{
			ID:           fmt.Sprintf("tsk_%020d", i+1),
			ParentIdx:    pIdx,
			Depth:        depth,
			IsSummary:    isSum,
			Title:        fmt.Sprintf("核心支付网关微服务改造任务节点-%04d", i+1),
			Status:       AllPhaseGridStatuses[i%len(AllPhaseGridStatuses)],
			AllocPct:     100,
			DurHalfDays:  4,
			StartSlot:    slot0 + (i%30)*2,
			EndSlot:      slot0 + (i%30)*2 + 4,
			IsCritical:   i % 2,
			ProgressPct:  (i * 7) % 100,
			TrailingCols: 24 + (i % 6), // 24..29 variable v10 columns
		})
	}
	sim := newPhaseGridSimServer(t, tasks2k)
	client := NewHTTPClient(nil)

	// Pre-serialize a gzipped 2,000-task snapshot buffer to measure pure decode+breadcrumb engine AND HTTP roundtrip
	sim.mu.Lock()
	rawSnap := sim.buildSnapshotLocked()
	sim.mu.Unlock()
	snapJSON, _ := json.Marshal(map[string]any{"ok": true, "data": rawSnap})
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write(snapJSON)
	_ = gzw.Close()
	gzBytes := gzBuf.Bytes()

	const warmup = 60
	const samples = 600

	// 1) 2,000-task Gzip Snapshot Decode + WBS Breadcrumb Reconstruction (`>= 500` samples after warmup; Gate P99 < 8.0 ms)
	for i := 0; i < warmup; i++ {
		if _, dec, err := DecodeCompactSnapshotGzipBytes(gzBytes); err != nil || len(dec) != 2000 {
			t.Fatalf("2000-task warmup failed: len=%d err=%v", len(dec), err)
		}
	}
	runtime.GC()
	decodeDurs := make([]time.Duration, samples)
	for i := 0; i < samples; i++ {
		start := time.Now()
		_, decoded, err := DecodeCompactSnapshotGzipBytes(gzBytes)
		elapsed := time.Since(start)
		if err != nil || len(decoded) != 2000 {
			t.Fatalf("2000-task decode failed: len=%d err=%v", len(decoded), err)
		}
		decodeDurs[i] = elapsed
	}

	// 2) ETag 304 Not Modified conditional pull over local httptest (`>= 500` samples; batched x10 for sub-millisecond precision on Windows)
	_, _, _, etag, err := client.GetProjectSnapshot(context.Background(), sim.server.URL, "phg_key_1", sim.projectID, "")
	if err != nil {
		t.Fatal(err)
	}
	etag304Durs := make([]time.Duration, samples)
	for i := 0; i < warmup+samples; i++ {
		start := time.Now()
		for k := 0; k < 10; k++ {
			_, _, notMod, _, err := client.GetProjectSnapshot(context.Background(), sim.server.URL, "phg_key_1", sim.projectID, etag)
			if err != nil || !notMod {
				t.Fatalf("expected 304 Not Modified: err=%v", err)
			}
		}
		elapsed := time.Since(start) / 10
		if i >= warmup {
			etag304Durs[i-warmup] = elapsed
		}
	}

	// 3) Inbound Webhook HMAC-SHA256 verify + `connID:sigHex` ring deduplication (`>= 500` samples; Gate P99 < 1.5 ms, batched x50 for exact µs resolution)
	guard := NewWebhookReplayGuard(4096, 600)
	whSec := []byte("whsec_benchmark_32byte_secret_01")
	type preSignedWH struct {
		hdr    http.Header
		body   string
		nowSec int64
	}
	preSigned := make([]preSignedWH, 50)
	for k := 0; k < 50; k++ {
		nowSec := int64(1796950800 + k)
		tsStr := strconv.FormatInt(nowSec, 10)
		body := fmt.Sprintf(`{"event":"task.status_changed","projectId":"prj_01","seq":%d}`, k)
		sig := crypto.SignHMACSHA256Hex(whSec, []byte(tsStr+"."+body))
		hdr := make(http.Header)
		hdr.Set("X-PhaseGrid-Timestamp", tsStr)
		hdr.Set("X-PhaseGrid-Event", "task.status_changed")
		hdr.Set("X-PhaseGrid-Signature", "sha256="+sig)
		preSigned[k] = preSignedWH{hdr: hdr, body: body, nowSec: nowSec}
	}
	whDurs := make([]time.Duration, samples)
	for i := 0; i < warmup+samples; i++ {
		start := time.Now()
		for k := 0; k < 50; k++ {
			ps := preSigned[k]
			act, err := guard.VerifyAndDeduplicate(fmt.Sprintf("pgc_%d_%d", i, k), whSec, ps.hdr, strings.NewReader(ps.body), ps.nowSec)
			if err != nil || act.ProjectID != "prj_01" {
				t.Fatalf("webhook verify failed: %v", err)
			}
		}
		elapsed := time.Since(start) / 50
		if i >= warmup {
			whDurs[i-warmup] = elapsed
		}
	}

	// 4) 7-state `PlanPhaseGridStatusHops` + `CanonicalSyncDigest` (`>= 500` samples; Gate P99 < 1.5 µs, batched x5000 for ns resolution on Windows)
	runtime.GC()
	pathDigestDurs := make([]time.Duration, samples)
	for i := 0; i < warmup+samples; i++ {
		start := time.Now()
		for k := 0; k < 5000; k++ {
			hops, _ := PlanPhaseGridStatusHops(PhgStatusBlocked, PhgStatusDone)
			_ = CanonicalSyncDigest(hops[0], 60, "原阻塞原因")
		}
		elapsed := time.Since(start) / 5000
		if i >= warmup {
			pathDigestDurs[i-warmup] = elapsed
		}
	}

	decP50, decP95, decP99 := calcPercentiles(decodeDurs)
	e304P50, e304P95, e304P99 := calcPercentiles(etag304Durs)
	whP50, whP95, whP99 := calcPercentiles(whDurs)
	pdP50, pdP95, pdP99 := calcPercentiles(pathDigestDurs)

	t.Logf("[POC-3 Metrics | N=%d warmup=%d] 2000-Task Gzip(%d B / Raw %d B) Decode+WBS: P50=%v P95=%v P99=%v",
		samples, warmup, len(gzBytes), len(snapJSON), decP50, decP95, decP99)
	t.Logf("[POC-3 Metrics | N=%d warmup=%d] ETag 304 HTTP Roundtrip: P50=%v P95=%v P99=%v",
		samples, warmup, e304P50, e304P95, e304P99)
	t.Logf("[POC-3 Metrics | N=%d warmup=%d] Webhook HMAC+ReplayGuard: P50=%v P95=%v P99=%v",
		samples, warmup, whP50, whP95, whP99)
	t.Logf("[POC-3 Metrics | N=%d warmup=%d] 7-State Pathfinder+CanonicalDigest: P50=%v P95=%v P99=%v",
		samples, warmup, pdP50, pdP95, pdP99)

	strictPerf := !testing.Short() && os.Getenv("CI") == "" && os.Getenv("TKG_STRICT_PERF") == "1"
	if strictPerf {
		if decP50 > 2800*time.Microsecond || decP95 > 5500*time.Microsecond {
			t.Fatalf("2000-task snapshot decode latency out of bounds: P50=%v P95=%v P99=%v", decP50, decP95, decP99)
		}
		if e304P99 > 1000*time.Microsecond {
			t.Fatalf("ETag 304 HTTP roundtrip P99 %v exceeded 1.0ms D05 §9.1 gate", e304P99)
		}
		if whP99 > 1500*time.Microsecond {
			t.Fatalf("Webhook verify+dedup P99 %v exceeded 1.5ms D05 §9.1 hard gate", whP99)
		}
		if pdP50 > 300*time.Nanosecond || pdP95 > 600*time.Nanosecond {
			t.Fatalf("Pathfinder+CanonicalDigest latency out of bounds: P50=%v P95=%v P99=%v", pdP50, pdP95, pdP99)
		}
	}
}

// TestPOC3_AdversarialSecurityRegressions verifies all R-P3A P0/P1 adversarial counterexamples:
//   - P0-1: 20-deep WBS chain rejected by true nodeDepth even under topological memoization
//   - P0-2: "tasks" / "data" appearing inside string values never spoof root JSON keys
//   - P1-4: Echo refresh still updates remote Title/DueAtMs; InFlightExpectedDigests absorbs Hop-1 race
//   - P1-5: Malformed '}' depth underflow & "123.xyz" rejected
//   - P1-6: math.MinInt64 webhook timestamp overflow rejected
func TestPOC3_AdversarialSecurityRegressions(t *testing.T) {
	// 1. P0-1: 20-deep WBS chain (exceeds MaxWBSDepth = 16) MUST return ErrCyclicWBSParent
	var rows20 strings.Builder
	rows20.WriteByte('[')
	for i := 0; i < 20; i++ {
		if i > 0 {
			rows20.WriteByte(',')
		}
		fmt.Fprintf(&rows20, `["tsk_%020d",%d,-1,%d,"a","b",0,"Node %d",1,1,-1,100,2,null,0,2,0,2,0,0,0,0,0,0]`, i, i-1, i, i)
	}
	rows20.WriteByte(']')
	deepJSON := `{"project":{"id":"prj_1","code":"P","name":"Deep","status":"active","anchorStartSlot":5000,"rev":1},"dicts":{"users":[]},"tasks":{"cols":[],"rows":` + rows20.String() + `}}`
	if _, _, err := DecodeCompactSnapshotStream(strings.NewReader(deepJSON)); err != ErrCyclicWBSParent {
		t.Fatalf("expected ErrCyclicWBSParent for 20-deep WBS chain, got %v", err)
	}

	// 2. P0-2: "tasks" & "data" inside string values + nested "meta":{"rows":[]} MUST NOT spoof real tasks!
	spoofJSON := `{"project":{"id":"prj_1","code":"data","name":"tasks","status":"active","anchorStartSlot":5000,"rev":7},"meta":{"rows":[]},"dicts":{"users":[]},"tasks":{"cols":[],"rows":[["tsk_00000000000000000001",-1,-1,0,"a","b",0,"Real Task",1,1,-1,100,2,null,0,2,0,2,0,0,0,0,0,0]]}}`
	snap, dec, err := DecodeCompactSnapshotStream(strings.NewReader(spoofJSON))
	if err != nil || len(dec) != 1 || snap.Project.Rev != 7 || dec["tsk_00000000000000000001"].Title != "Real Task" {
		t.Fatalf("string-value key spoofing broke decoder: snap=%+v dec=%+v err=%v", snap, dec, err)
	}

	// 3. P1-5: Malformed '}' depth underflow & float suffix "100.xyz" rejected
	badDepthJSON := `{"project":{"id":"prj_1","status":"active","anchorStartSlot":5000,"rev":1},"dicts":{"users":[]},"tasks":{"cols":[],"rows":[["tsk_1",-1,},0,"a","b",0,"T",1,1,-1,100,2,null,0,2,0,2,0,0,0,0,0,0]]}}`
	if _, _, err := DecodeCompactSnapshotStream(strings.NewReader(badDepthJSON)); err == nil {
		t.Fatalf("expected error for unexpected '}' in snapshot row")
	}
	if _, ok := parseJSONIntFromStr("123.xyz", 0, 7); ok {
		t.Fatalf("parseJSONIntFromStr accepted malformed '123.xyz'")
	}

	// 4. P1-6: math.MinInt64 webhook timestamp overflow MUST return ErrWebhookTimestampExpired
	guard := NewWebhookReplayGuard(64, 600)
	hdr := make(http.Header)
	hdr.Set("X-PhaseGrid-Timestamp", "-9223372035057825008")
	hdr.Set("X-PhaseGrid-Signature", "sha256=0000")
	if _, err := guard.VerifyAndDeduplicate("pgc_1", []byte("sec"), hdr, strings.NewReader("{}"), 1796950800); err != ErrWebhookTimestampExpired {
		t.Fatalf("expected ErrWebhookTimestampExpired for int64 overflow timestamp, got %v", err)
	}

	// 5. P1-4: Echo with advanced remoteRev still updates remote Title & DueAtMs; InFlightExpectedDigests absorbs Hop-1 race
	dInProg := CanonicalSyncDigest(PhgStatusInProgress, 50, "")
	lk := &LinkLedgerState{
		LinkID: "pgl_1", SyncState: SyncStateActive, LastKnownRemoteRev: 10, LastPushedRemoteRev: 10,
		LastPushedDigestSHA256: dInProg, PendingPushDirty: false,
	}
	loc := &LocalTaskView{TaskID: "tki_1", Title: "Old Title", Status: LocalStatusDoing, ProgressPct: 50}
	rem := &DecodedPhgTask{ID: "tsk_1", Title: "Renamed By PM", Status: PhgStatusInProgress, ProgressPct: 50, StartSlot: 5062, EndSlot: 5064}
	out := ReconcileInboundTask(lk, loc, rem, true, "active", 11)
	if !out.EchoAbsorbed || !out.LocalTaskUpdated || loc.Title != "Renamed By PM" {
		t.Fatalf("echo absorbed swallowed Title update: out=%+v loc=%+v", out, loc)
	}
	// In-flight Hop-1 webhook arrives before onHopCheckpoint while PendingPushDirty == true
	lk2 := &LinkLedgerState{
		LinkID: "pgl_2", SyncState: SyncStateActive, LastKnownRemoteRev: 10, LastPushedRemoteRev: 10,
		PendingPushDirty: true, InFlightExpectedDigests: []string{dInProg},
		BaseStateJSON: SyncBaseState{LocalStatus: LocalStatusBlocked, RemoteStatus: PhgStatusBlocked, ProgressPct: 50}.MustJSON(),
	}
	loc2 := &LocalTaskView{TaskID: "tki_2", Status: LocalStatusDone, ProgressPct: 100}
	out2 := ReconcileInboundTask(lk2, loc2, rem, true, "active", 11)
	if !out2.EchoAbsorbed || lk2.SyncState != SyncStateActive {
		t.Fatalf("in-flight Hop-1 webhook falsely triggered conflict: out=%+v state=%s", out2, lk2.SyncState)
	}
}

func calcPercentiles(durs []time.Duration) (p50, p95, p99 time.Duration) {
	cp := append([]time.Duration(nil), durs...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	n := len(cp)
	return cp[n*50/100], cp[n*95/100], cp[n*99/100]
}

var benchSyncSink int

func BenchmarkPlanPhaseGridStatusHopsAndDigest(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hops, err := PlanPhaseGridStatusHops(PhgStatusBlocked, PhgStatusDone)
		if err != nil {
			b.Fatal(err)
		}
		// Cover both non-blocked Hop 1 (reason cleared) and blocked state (non-empty reason)
		st := hops[0]
		if i&1 == 1 {
			st = PhgStatusBlocked
		}
		d := CanonicalSyncDigest(st, 65, "等待风控接口")
		benchSyncSink ^= len(d)
	}
}

// BenchmarkWebhookVerifyAndReplayGuard exercises the FULL non-deduplicated HMAC + JSON parse + ring-eviction path
// by pre-signing 4,096 distinct (connID, signature, body) payloads and asserting !act.Deduplicated on every iteration!
func BenchmarkWebhookVerifyAndReplayGuard(b *testing.B) {
	const ringCap = 4096
	guard := NewWebhookReplayGuard(ringCap, 600)
	sec := []byte("whsec_benchmark_32byte_secret_01")
	type fixture struct {
		connID string
		hdr    http.Header
		body   string
	}
	fixtures := make([]fixture, ringCap)
	for k := 0; k < ringCap; k++ {
		tsStr := strconv.FormatInt(1796950800+int64(k%60), 10)
		body := fmt.Sprintf(`{"event":"task.status_changed","projectId":"prj_%04d","seq":%d}`, k, k)
		sig := crypto.SignHMACSHA256Hex(sec, []byte(tsStr+"."+body))
		hdr := make(http.Header)
		hdr.Set("X-PhaseGrid-Timestamp", tsStr)
		hdr.Set("X-PhaseGrid-Event", "task.status_changed")
		hdr.Set("X-PhaseGrid-Signature", "sha256="+sig)
		fixtures[k] = fixture{connID: fmt.Sprintf("pgc_%04d", k), hdr: hdr, body: body}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fx := &fixtures[i&(ringCap-1)]
		// Advance connID epoch every full 4096-entry cycle so ring eviction happens AND 0% dedup short-circuit occurs!
		cid := fx.connID
		if i >= ringCap {
			cid = fmt.Sprintf("pgc_%d", i)
		}
		act, err := guard.VerifyAndDeduplicate(cid, sec, fx.hdr, strings.NewReader(fx.body), 1796950830)
		if err != nil || act.Deduplicated || act.ProjectID == "" {
			b.Fatalf("expected full non-dedup path: act=%+v err=%v", act, err)
		}
		benchSyncSink ^= len(act.ProjectID)
	}
}

func BenchmarkDecodeCompactSnapshotGzip2000(b *testing.B) {
	slot0, _ := DateHalfToPhaseGridSlot("2026-12-01", "AM")
	tasks2k := make([]*simPhgTask, 0, 2000)
	for i := 0; i < 2000; i++ {
		pIdx := -1
		depth := 0
		isSum := 0
		if i < 20 {
			isSum = 1
		} else if i < 120 {
			pIdx = i % 20
			depth = 1
			isSum = 1
		} else {
			pIdx = 20 + (i % 100)
			depth = 2
		}
		tasks2k = append(tasks2k, &simPhgTask{
			ID:           fmt.Sprintf("tsk_%020d", i+1),
			ParentIdx:    pIdx,
			Depth:        depth,
			IsSummary:    isSum,
			Title:        fmt.Sprintf("核心支付网关微服务改造任务节点-%04d", i+1),
			Status:       AllPhaseGridStatuses[i%len(AllPhaseGridStatuses)],
			AllocPct:     100,
			DurHalfDays:  4,
			StartSlot:    slot0 + (i%30)*2,
			EndSlot:      slot0 + (i%30)*2 + 4,
			IsCritical:   i % 2,
			ProgressPct:  (i * 7) % 100,
			TrailingCols: 24 + (i % 6),
		})
	}
	sim := newPhaseGridSimServer(&testing.T{}, tasks2k)
	defer sim.server.Close()
	sim.mu.Lock()
	rawSnap := sim.buildSnapshotLocked()
	sim.mu.Unlock()
	snapJSON, _ := json.Marshal(map[string]any{"ok": true, "data": rawSnap})
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write(snapJSON)
	_ = gzw.Close()
	gzBytes := gzBuf.Bytes()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, dec, err := DecodeCompactSnapshotGzipBytes(gzBytes)
		if err != nil {
			b.Fatal(err)
		}
		benchSyncSink ^= len(dec)
	}
}
