package httpserver_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"taskgrid/internal/platform/config"
	"taskgrid/internal/platform/db"
)

func TestPersonalDefaultSpaceAndTeamMemberInvite(t *testing.T) {
	ts, _ := setupTestServer(t, config.ModeStandalone)
	cli := ts.Client()

	resp, err := cli.Get(ts.URL + "/api/v1/auth/bootstrap")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("bootstrap failed: %v", err)
	}
	var boot struct {
		Data struct {
			CSRFToken  string `json:"csrfToken"`
			Workspaces []struct {
				ID        string `json:"id"`
				Kind      string `json:"kind"`
				IsDefault bool   `json:"isDefault"`
			} `json:"workspaces"`
		} `json:"data"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&boot)
	resp.Body.Close()
	ws := boot.Data.Workspaces
	if len(ws) < 2 || ws[0].ID != db.SystemGuestWorkspaceID || ws[0].Kind != "personal" {
		t.Fatalf("expected personal default space first, got %+v", ws)
	}
	var teamID string
	for _, w := range ws {
		if w.Kind == "team" {
			teamID = w.ID
		}
	}
	if teamID != db.SystemGuestTeamWorkspaceID {
		t.Fatalf("expected demo team space, got %+v", ws)
	}

	post := func(path string, body any) int {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, ts.URL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", boot.Data.CSRFToken)
		r, err := cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}

	// Personal snapshot must not contain team lists
	sr, err := cli.Get(ts.URL + "/api/v1/workspaces/" + db.SystemGuestWorkspaceID + "/snapshot")
	if err != nil || sr.StatusCode != 200 {
		t.Fatalf("snapshot failed")
	}
	var sb bytes.Buffer
	_, _ = sb.ReadFrom(sr.Body)
	sr.Body.Close()
	if strings.Contains(sb.String(), `"visibility":"team"`) {
		t.Fatalf("personal space must not seed team lists")
	}

	// Register a second local account (no cookie jar: the guest identity stays active)
	rr, err := cli.Post(ts.URL+"/api/v1/auth/register", "application/json",
		strings.NewReader(`{"email":"wang@taskgrid.local","password":"password123","displayName":"王磊"}`))
	if err != nil || (rr.StatusCode != 200 && rr.StatusCode != 201) {
		t.Fatalf("register failed: %v %d", err, rr.StatusCode)
	}
	rr.Body.Close()

	if code := post("/api/v1/workspaces/"+db.SystemGuestWorkspaceID+"/members", map[string]any{"email": "wang@taskgrid.local"}); code != 409 {
		t.Fatalf("personal space must reject members, got %d", code)
	}
	if code := post("/api/v1/workspaces/"+teamID+"/members", map[string]any{"email": "nobody@taskgrid.local"}); code != 404 {
		t.Fatalf("unknown account must 404, got %d", code)
	}
	if code := post("/api/v1/workspaces/"+teamID+"/members", map[string]any{"email": "wang@taskgrid.local"}); code != 201 {
		t.Fatalf("invite member failed, got %d", code)
	}
	if code := post("/api/v1/workspaces/"+teamID+"/members", map[string]any{"email": "wang@taskgrid.local"}); code != 409 {
		t.Fatalf("duplicate invite must 409, got %d", code)
	}

	// Verify habits seeded + create + checkin + focus logs
	hr, err := cli.Get(ts.URL + "/api/v1/workspaces/" + db.SystemGuestWorkspaceID + "/habits")
	if err != nil || hr.StatusCode != 200 {
		t.Fatalf("list habits failed: %v", err)
	}
	var hOut struct {
		Data struct {
			Habits []struct {
				ID string `json:"id"`
			} `json:"habits"`
		} `json:"data"`
	}
	_ = json.NewDecoder(hr.Body).Decode(&hOut)
	hr.Body.Close()
	if len(hOut.Data.Habits) < 3 {
		t.Fatalf("expected >= 3 seeded habits, got %d", len(hOut.Data.Habits))
	}
	if code := post("/api/v1/workspaces/"+db.SystemGuestWorkspaceID+"/habits/"+hOut.Data.Habits[1].ID+"/checkin", map[string]any{}); code != 200 {
		t.Fatalf("habit checkin failed, got %d", code)
	}
	fr, err := cli.Get(ts.URL + "/api/v1/workspaces/" + db.SystemGuestWorkspaceID + "/focus/logs")
	if err != nil || fr.StatusCode != 200 {
		t.Fatalf("focus logs failed: %v", err)
	}
	fr.Body.Close()
}

func TestTeamManagementSearchRolesLeaveAndInviteLinks(t *testing.T) {
	ts, _ := setupTestServer(t, config.ModeStandalone)
	cli := ts.Client()

	// Bootstrap default standalone owner (林致远)
	resp, err := cli.Get(ts.URL + "/api/v1/auth/bootstrap")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("bootstrap failed: %v", err)
	}
	var boot struct {
		Data struct {
			CSRFToken  string `json:"csrfToken"`
			Workspaces []struct {
				ID          string `json:"id"`
				Kind        string `json:"kind"`
				MemberCount int    `json:"memberCount"`
			} `json:"workspaces"`
		} `json:"data"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&boot)
	resp.Body.Close()
	csrf := boot.Data.CSRFToken
	teamID := db.SystemGuestTeamWorkspaceID

	var initialTeamCount int
	for _, w := range boot.Data.Workspaces {
		if w.ID == teamID {
			initialTeamCount = w.MemberCount
		}
	}
	if initialTeamCount != 2 {
		t.Fatalf("expected demo team space memberCount=2, got %d", initialTeamCount)
	}

	doJSON := func(c *http.Client, method, path, tok string, body any) (int, map[string]any) {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if tok != "" {
			req.Header.Set("X-CSRF-Token", tok)
		}
		r, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(r.Body).Decode(&out)
		return r.StatusCode, out
	}

	// 1. Search seeded org user "王思源" (not yet in team)
	code, sr := doJSON(cli, http.MethodGet, "/api/v1/users/search?q="+url.QueryEscape("王")+"&workspaceId="+teamID, "", nil)
	if code != 200 {
		t.Fatalf("search users failed: %d %+v", code, sr)
	}
	dataMap := sr["data"].(map[string]any)
	users := dataMap["users"].([]any)
	if len(users) == 0 {
		t.Fatalf("expected seeded colleague 王思源 in user search")
	}
	firstUser := users[0].(map[string]any)
	wangID := firstUser["id"].(string)
	if mr, _ := firstUser["memberRole"].(string); mr != "" {
		t.Fatalf("expected 王思源 not yet a member, got memberRole=%q", mr)
	}

	// 2. Add by userId -> role update -> remove
	if code, _ := doJSON(cli, http.MethodPost, "/api/v1/workspaces/"+teamID+"/members", csrf, map[string]any{
		"userId": wangID,
		"role":   "viewer",
	}); code != 201 {
		t.Fatalf("add member by userId failed: %d", code)
	}
	if code, _ := doJSON(cli, http.MethodPatch, "/api/v1/workspaces/"+teamID+"/members/"+wangID, csrf, map[string]any{
		"role": "admin",
	}); code != 200 {
		t.Fatalf("update member role failed: %d", code)
	}
	// Self role change must be rejected (400)
	if code, _ := doJSON(cli, http.MethodPatch, "/api/v1/workspaces/"+teamID+"/members/"+db.SystemGuestUserID, csrf, map[string]any{
		"role": "member",
	}); code != 400 {
		t.Fatalf("expected 400 on self role change, got %d", code)
	}
	// Sole owner cannot leave team (409)
	if code, _ := doJSON(cli, http.MethodPost, "/api/v1/workspaces/"+teamID+"/leave", csrf, map[string]any{}); code != 409 {
		t.Fatalf("expected 409 when sole owner tries to leave, got %d", code)
	}
	// Personal space cannot be left (409)
	if code, _ := doJSON(cli, http.MethodPost, "/api/v1/workspaces/"+db.SystemGuestWorkspaceID+"/leave", csrf, map[string]any{}); code != 409 {
		t.Fatalf("expected 409 when trying to leave personal space, got %d", code)
	}
	// Remove added member
	if code, _ := doJSON(cli, http.MethodDelete, "/api/v1/workspaces/"+teamID+"/members/"+wangID, csrf, nil); code != 200 {
		t.Fatalf("remove member failed: %d", code)
	}

	// 3. Invite links: create (maxUses=1), list, join as user2, verify exhausted for user3, revoke another link
	if code, _ := doJSON(cli, http.MethodPost, "/api/v1/workspaces/"+db.SystemGuestWorkspaceID+"/invite-links", csrf, map[string]any{
		"role": "member", "expiresInHours": 24, "maxUses": 1,
	}); code != 409 {
		t.Fatalf("personal space must reject invite link creation, got %d", code)
	}

	code, invResp := doJSON(cli, http.MethodPost, "/api/v1/workspaces/"+teamID+"/invite-links", csrf, map[string]any{
		"role": "member", "expiresInHours": 24, "maxUses": 1,
	})
	if code != 201 {
		t.Fatalf("create invite link failed: %d %+v", code, invResp)
	}
	linkObj := invResp["data"].(map[string]any)["link"].(map[string]any)
	linkID := linkObj["id"].(string)
	rawToken := linkObj["token"].(string)
	if !strings.HasPrefix(rawToken, "tkg_inv_") {
		t.Fatalf("expected tkg_inv_ token, got %q", rawToken)
	}

	// List must NOT expose token
	code, listResp := doJSON(cli, http.MethodGet, "/api/v1/workspaces/"+teamID+"/invite-links", "", nil)
	if code != 200 {
		t.Fatalf("list invite links failed: %d", code)
	}
	links := listResp["data"].(map[string]any)["links"].([]any)
	if len(links) != 1 {
		t.Fatalf("expected 1 invite link, got %d", len(links))
	}
	if _, hasTok := links[0].(map[string]any)["token"]; hasTok {
		t.Fatalf("list invite links must never expose plaintext token")
	}

	// Register user2 with cookie jar so requests act as user2
	jar2, _ := cookiejar.New(nil)
	cli2 := &http.Client{Jar: jar2}
	if code, _ := doJSON(cli2, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"email": "joiner1@taskgrid.local", "password": "password123", "displayName": "新同事一",
	}); code != 201 {
		t.Fatalf("register user2 failed: %d", code)
	}
	_, b2 := doJSON(cli2, http.MethodGet, "/api/v1/auth/bootstrap", "", nil)
	csrf2 := b2["data"].(map[string]any)["csrfToken"].(string)

	// User2 previews & joins invite link
	code, prevResp := doJSON(cli2, http.MethodGet, "/api/v1/invite-links/"+rawToken, "", nil)
	if code != 200 {
		t.Fatalf("preview invite link failed: %d %+v", code, prevResp)
	}
	if prevResp["data"].(map[string]any)["alreadyMember"].(bool) {
		t.Fatalf("expected user2 alreadyMember=false before join")
	}
	code, joinResp := doJSON(cli2, http.MethodPost, "/api/v1/invite-links/"+rawToken+"/join", csrf2, map[string]any{})
	if code != 200 {
		t.Fatalf("join invite link failed: %d %+v", code, joinResp)
	}
	if joinResp["data"].(map[string]any)["workspaceId"].(string) != teamID {
		t.Fatalf("unexpected workspaceId on join: %+v", joinResp)
	}

	// User3 tries the same maxUses=1 link -> must get 410 Gone
	jar3, _ := cookiejar.New(nil)
	cli3 := &http.Client{Jar: jar3}
	if code, _ := doJSON(cli3, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"email": "joiner2@taskgrid.local", "password": "password123", "displayName": "新同事二",
	}); code != 201 {
		t.Fatalf("register user3 failed: %d", code)
	}
	_, b3 := doJSON(cli3, http.MethodGet, "/api/v1/auth/bootstrap", "", nil)
	csrf3 := b3["data"].(map[string]any)["csrfToken"].(string)
	if code, _ := doJSON(cli3, http.MethodPost, "/api/v1/invite-links/"+rawToken+"/join", csrf3, map[string]any{}); code != 410 {
		t.Fatalf("expected 410 when invite link maxUses reached, got %d", code)
	}

	// User2 leaves team voluntarily -> 200
	if code, _ := doJSON(cli2, http.MethodPost, "/api/v1/workspaces/"+teamID+"/leave", csrf2, map[string]any{}); code != 200 {
		t.Fatalf("expected user2 to leave team cleanly, got %d", code)
	}

	// Owner revokes link -> 200
	if code, _ := doJSON(cli, http.MethodDelete, "/api/v1/workspaces/"+teamID+"/invite-links/"+linkID, csrf, nil); code != 200 {
		t.Fatalf("revoke invite link failed: %d", code)
	}
}

func TestStickyNotesLifecycleTearRestoreAndIsolation(t *testing.T) {
	ts, _ := setupTestServer(t, config.ModeStandalone)
	cli := ts.Client()

	resp, err := cli.Get(ts.URL + "/api/v1/auth/bootstrap")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("bootstrap failed: %v", err)
	}
	var boot struct {
		Data struct {
			CSRFToken string `json:"csrfToken"`
		} `json:"data"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&boot)
	resp.Body.Close()
	csrf := boot.Data.CSRFToken
	wsID := db.SystemGuestWorkspaceID

	doJSON := func(method, path string, body any) (int, map[string]any) {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		r, err := cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(r.Body).Decode(&out)
		return r.StatusCode, out
	}

	// 1. Initial GET seeds starter notes
	code, listRes := doJSON(http.MethodGet, "/api/v1/workspaces/"+wsID+"/notes", nil)
	if code != 200 {
		t.Fatalf("list notes failed: %d", code)
	}
	notes := listRes["data"].(map[string]any)["notes"].([]any)
	if len(notes) < 3 {
		t.Fatalf("expected seeded starter notes, got %d", len(notes))
	}

	// 2. Reject invalid external background URL (SSRF/XSS guard)
	if code, _ := doJSON(http.MethodPost, "/api/v1/workspaces/"+wsID+"/notes", map[string]any{
		"title": "bad", "content": "x", "bgImageUrl": "https://evil.example/x.png",
	}); code != 422 {
		t.Fatalf("expected 422 for external bgImageUrl, got %d", code)
	}

	// 3. Create custom illustrated sticker note
	code, created := doJSON(http.MethodPost, "/api/v1/workspaces/"+wsID+"/notes", map[string]any{
		"title":      "咖啡备忘",
		"content":    "记得买埃塞俄比亚日晒豆",
		"styleKind":  "illustrated",
		"shapeKind":  "cloud",
		"colorKey":   "sakura",
		"bgImageUrl": "/stickers/starry.jpg",
		"posX":       120,
		"posY":       160,
		"rotation":   3,
	})
	if code != 201 {
		t.Fatalf("create sticky note failed: %d %+v", code, created)
	}
	noteID := created["data"].(map[string]any)["note"].(map[string]any)["id"].(string)

	// 4. Patch position & content
	if code, _ := doJSON(http.MethodPatch, "/api/v1/workspaces/"+wsID+"/notes/"+noteID, map[string]any{
		"content": "记得买耶加雪菲 + 燕麦奶",
		"posX":    260,
		"posY":    210,
	}); code != 200 {
		t.Fatalf("patch sticky note failed: %d", code)
	}

	// 5. Tear -> appears in tornNotes -> restore -> permanent delete
	if code, _ := doJSON(http.MethodPost, "/api/v1/workspaces/"+wsID+"/notes/"+noteID+"/tear", map[string]any{}); code != 200 {
		t.Fatalf("tear sticky note failed: %d", code)
	}
	_, afterTear := doJSON(http.MethodGet, "/api/v1/workspaces/"+wsID+"/notes", nil)
	tornList := afterTear["data"].(map[string]any)["tornNotes"].([]any)
	if len(tornList) != 1 {
		t.Fatalf("expected 1 torn note in trash, got %d", len(tornList))
	}
	if code, _ := doJSON(http.MethodPost, "/api/v1/workspaces/"+wsID+"/notes/"+noteID+"/restore", map[string]any{}); code != 200 {
		t.Fatalf("restore sticky note failed: %d", code)
	}
	if code, _ := doJSON(http.MethodDelete, "/api/v1/workspaces/"+wsID+"/notes/"+noteID, nil); code != 200 {
		t.Fatalf("permanent delete sticky note failed: %d", code)
	}
}
