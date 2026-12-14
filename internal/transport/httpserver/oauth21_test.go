package httpserver_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"taskgrid/internal/platform/config"
)

func TestOAuth21AndMCPFullFlow(t *testing.T) {
	ts, _ := setupTestServer(t, config.ModeStandalone)
	noRedir := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	// 1. RFC 9728 Protected Resource Metadata (both root & /mcp path)
	for _, p := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		resp, err := http.Get(ts.URL + p)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s status=%v err=%v", p, resp, err)
		}
		var prm map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&prm)
		resp.Body.Close()
		if prm["resource"] != ts.URL+"/mcp" {
			t.Fatalf("unexpected PRM resource: %v", prm["resource"])
		}
	}

	// 2. RFC 8414 Authorization Server Metadata + OIDC Discovery compat
	for _, p := range []string{"/.well-known/oauth-authorization-server", "/.well-known/openid-configuration"} {
		resp, err := http.Get(ts.URL + p)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s status=%v err=%v", p, resp, err)
		}
		var asm map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&asm)
		resp.Body.Close()
		if asm["token_endpoint"] != ts.URL+"/oauth/token" || asm["registration_endpoint"] != ts.URL+"/oauth/register" {
			t.Fatalf("unexpected ASM: %+v", asm)
		}
	}

	// 3. Unauthenticated /mcp returns 401 with RFC 9728 WWW-Authenticate (both POST and GET)
	for _, method := range []string{"POST", "GET"} {
		req, _ := http.NewRequest(method, ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		resp, err := noRedir.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Fatalf("%s /mcp unauth expected 401, got %d", method, resp.StatusCode)
		}
		wa := resp.Header.Get("WWW-Authenticate")
		if !strings.Contains(wa, `resource_metadata="`+ts.URL+`/.well-known/oauth-protected-resource"`) {
			t.Fatalf("missing WWW-Authenticate resource_metadata: %q", wa)
		}
	}

	// 4. DCR rejects dangerous redirect URI and registers valid loopback client
	badReg, _ := http.Post(ts.URL+"/oauth/register", "application/json", strings.NewReader(`{"client_name":"Bad","redirect_uris":["javascript:alert(1)"]}`))
	if badReg.StatusCode != 400 {
		t.Fatalf("expected 400 for javascript redirect_uri, got %d", badReg.StatusCode)
	}
	badReg.Body.Close()

	regResp, err := http.Post(ts.URL+"/oauth/register", "application/json", strings.NewReader(`{
		"client_name": "Tokeny Desktop Test",
		"redirect_uris": ["http://127.0.0.1:49152/callback"],
		"token_endpoint_auth_method": "none"
	}`))
	if err != nil || regResp.StatusCode != 201 {
		t.Fatalf("DCR failed: %v %v", regResp, err)
	}
	var dcr struct {
		ClientID string `json:"client_id"`
	}
	_ = json.NewDecoder(regResp.Body).Decode(&dcr)
	regResp.Body.Close()
	if !strings.HasPrefix(dcr.ClientID, "tkg_cid_") {
		t.Fatalf("unexpected client_id: %s", dcr.ClientID)
	}

	// 5. Authorize GET (PKCE S256) in standalone mode -> renders consent page with CSRF & workspace selector
	verifier := "abcdefghijklmnopqrstuvwxyz0123456789_ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	authQ := url.Values{
		"response_type":         {"code"},
		"client_id":             {dcr.ClientID},
		"redirect_uri":          {"http://127.0.0.1:49152/callback"},
		"scope":                 {"mcp:invoke task:read task:write"},
		"state":                 {"st_xyz_123"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	getAuth, err := noRedir.Get(ts.URL + "/oauth/authorize?" + authQ.Encode())
	if err != nil || getAuth.StatusCode != 200 {
		t.Fatalf("GET /oauth/authorize failed: %v %v", getAuth, err)
	}
	htmlBytes, _ := io.ReadAll(getAuth.Body)
	getAuth.Body.Close()
	htmlStr := string(htmlBytes)
	csrfM := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(htmlStr)
	wsM := regexp.MustCompile(`<option value="([^"]+)"`).FindStringSubmatch(htmlStr)
	if len(csrfM) < 2 || len(wsM) < 2 {
		t.Fatalf("consent page missing csrf or workspace option")
	}
	csrfCookies := getAuth.Cookies()

	// 5b. Cross-workspace IDOR attempt rejected with 403
	idorForm := url.Values{
		"csrf_token":            {csrfM[1]},
		"client_id":             {dcr.ClientID},
		"redirect_uri":          {"http://127.0.0.1:49152/callback"},
		"state":                 {"st_xyz_123"},
		"scope":                 {"mcp:invoke task:read task:write"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"workspace_id":          {"wsp_nonexistent_victim"},
		"decision":              {"approve"},
	}
	idorReq, _ := http.NewRequest("POST", ts.URL+"/oauth/authorize", strings.NewReader(idorForm.Encode()))
	idorReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range csrfCookies {
		idorReq.AddCookie(c)
	}
	idorResp, _ := noRedir.Do(idorReq)
	idorResp.Body.Close()
	if idorResp.StatusCode != 403 {
		t.Fatalf("expected 403 for cross-workspace IDOR, got %d", idorResp.StatusCode)
	}

	// Re-GET fresh CSRF token & approve legitimate workspace
	getAuth2, _ := noRedir.Get(ts.URL + "/oauth/authorize?" + authQ.Encode())
	htmlBytes2, _ := io.ReadAll(getAuth2.Body)
	getAuth2.Body.Close()
	csrf2 := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(string(htmlBytes2))[1]
	approveForm := url.Values{
		"csrf_token":            {csrf2},
		"client_id":             {dcr.ClientID},
		"redirect_uri":          {"http://127.0.0.1:49152/callback"},
		"state":                 {"st_xyz_123"},
		"scope":                 {"mcp:invoke task:read task:write"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"workspace_id":          {wsM[1]},
		"decision":              {"approve"},
	}
	postAuth, _ := http.NewRequest("POST", ts.URL+"/oauth/authorize", strings.NewReader(approveForm.Encode()))
	postAuth.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range getAuth2.Cookies() {
		postAuth.AddCookie(c)
	}
	appResp, err := noRedir.Do(postAuth)
	if err != nil || appResp.StatusCode != 302 {
		t.Fatalf("POST /oauth/authorize expected 302, got %v %v", appResp, err)
	}
	appResp.Body.Close()
	loc, _ := url.Parse(appResp.Header.Get("Location"))
	code := loc.Query().Get("code")
	if code == "" || loc.Query().Get("state") != "st_xyz_123" {
		t.Fatalf("invalid redirect location: %s", loc.String())
	}

	// 6. Wrong PKCE verifier rejected; valid PKCE verifier succeeds
	badTokResp, _ := http.PostForm(ts.URL+"/oauth/token", url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {dcr.ClientID},
		"redirect_uri":  {"http://127.0.0.1:49152/callback"},
		"code":          {code},
		"code_verifier": {"wrong_verifier_0123456789012345678901234567890123456789"},
	})
	if badTokResp.StatusCode != 400 {
		t.Fatalf("wrong PKCE expected 400, got %d", badTokResp.StatusCode)
	}
	badTokResp.Body.Close()

	tokResp, err := http.PostForm(ts.URL+"/oauth/token", url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {dcr.ClientID},
		"redirect_uri":  {"http://127.0.0.1:49152/callback"},
		"code":          {code},
		"code_verifier": {verifier},
	})
	if err != nil || tokResp.StatusCode != 200 {
		b, _ := io.ReadAll(tokResp.Body)
		t.Fatalf("token exchange failed: status=%d body=%s err=%v", tokResp.StatusCode, string(b), err)
	}
	var tok struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"`
	}
	_ = json.NewDecoder(tokResp.Body).Decode(&tok)
	tokResp.Body.Close()
	if !strings.HasPrefix(tok.AccessToken, "tkg_oa_") || !strings.HasPrefix(tok.RefreshToken, "tkg_or_") {
		t.Fatalf("unexpected token response: %+v", tok)
	}

	// 7. Call /mcp: initialize + notifications/initialized + ping + tools/list + tools/call
	callMCP := func(payload string) *http.Response {
		req, _ := http.NewRequest("POST", ts.URL+"/mcp", bytes.NewBufferString(payload))
		req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
		req.Header.Set("Content-Type", "application/json")
		r, err := noRedir.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	rInit := callMCP(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	rInit.Body.Close()
	if rInit.StatusCode != 200 {
		t.Fatalf("mcp initialize failed: %d", rInit.StatusCode)
	}
	rNotif := callMCP(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	rNotif.Body.Close()
	if rNotif.StatusCode != 202 {
		t.Fatalf("mcp notifications/initialized expected 202, got %d", rNotif.StatusCode)
	}
	rPing := callMCP(`{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	rPing.Body.Close()
	if rPing.StatusCode != 200 {
		t.Fatalf("mcp ping failed: %d", rPing.StatusCode)
	}
	// 7b. Create private tasks for today & tomorrow via OAuth MCP quick_create_task, then query with list_tasks (all/today/tomorrow) and update_task
	rCreateToday := callMCP(`{"jsonrpc":"2.0","id":31,"method":"tools/call","params":{"name":"quick_create_task","arguments":{"title":"今日私密待办_hhhh","planDay":"today","priority":"p1"}}}`)
	createTodayBody, _ := io.ReadAll(rCreateToday.Body)
	rCreateToday.Body.Close()
	if rCreateToday.StatusCode != 200 || !strings.Contains(string(createTodayBody), "今日私密待办_hhhh") || strings.Contains(string(createTodayBody), `"isError":true`) {
		t.Fatalf("mcp quick_create_task today failed: %d %s", rCreateToday.StatusCode, string(createTodayBody))
	}
	rCreateTom := callMCP(`{"jsonrpc":"2.0","id":32,"method":"tools/call","params":{"name":"quick_create_task","arguments":{"title":"明日会议_去海开会","planDay":"tomorrow","priority":"p1"}}}`)
	createTomBody, _ := io.ReadAll(rCreateTom.Body)
	rCreateTom.Body.Close()
	if rCreateTom.StatusCode != 200 || !strings.Contains(string(createTomBody), "明日会议_去海开会") {
		t.Fatalf("mcp quick_create_task tomorrow failed: %d %s", rCreateTom.StatusCode, string(createTomBody))
	}

	rList := callMCP(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_tasks","arguments":{}}}`)
	listBody, _ := io.ReadAll(rList.Body)
	rList.Body.Close()
	if rList.StatusCode != 200 || !strings.Contains(string(listBody), "今日私密待办_hhhh") || !strings.Contains(string(listBody), "明日会议_去海开会") {
		t.Fatalf("mcp list_tasks expected both private tasks, got %d %s", rList.StatusCode, string(listBody))
	}

	rListToday := callMCP(`{"jsonrpc":"2.0","id":33,"method":"tools/call","params":{"name":"list_tasks","arguments":{"day":"today"}}}`)
	listTodayBody, _ := io.ReadAll(rListToday.Body)
	rListToday.Body.Close()
	if rListToday.StatusCode != 200 || !strings.Contains(string(listTodayBody), "今日私密待办_hhhh") || strings.Contains(string(listTodayBody), "明日会议_去海开会") {
		t.Fatalf("mcp list_tasks day=today mismatch: %d %s", rListToday.StatusCode, string(listTodayBody))
	}

	rListTom := callMCP(`{"jsonrpc":"2.0","id":34,"method":"tools/call","params":{"name":"list_tasks","arguments":{"day":"tomorrow"}}}`)
	listTomBody, _ := io.ReadAll(rListTom.Body)
	rListTom.Body.Close()
	if rListTom.StatusCode != 200 || !strings.Contains(string(listTomBody), "明日会议_去海开会") || strings.Contains(string(listTomBody), "今日私密待办_hhhh") {
		t.Fatalf("mcp list_tasks day=tomorrow mismatch: %d %s", rListTom.StatusCode, string(listTomBody))
	}


	// 8. Refresh token rotation + replay family revocation
	rotResp, _ := http.PostForm(ts.URL+"/oauth/token", url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {dcr.ClientID},
		"refresh_token": {tok.RefreshToken},
	})
	if rotResp.StatusCode != 200 {
		t.Fatalf("refresh rotation expected 200, got %d", rotResp.StatusCode)
	}
	var tok2 struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.NewDecoder(rotResp.Body).Decode(&tok2)
	rotResp.Body.Close()

	// Replay old refresh token -> must fail AND revoke tok2 as well!
	repResp, _ := http.PostForm(ts.URL+"/oauth/token", url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {dcr.ClientID},
		"refresh_token": {tok.RefreshToken},
	})
	repResp.Body.Close()
	if repResp.StatusCode != 400 {
		t.Fatalf("replayed refresh expected 400, got %d", repResp.StatusCode)
	}
	// tok2 access token must now be rejected (family revoked)
	reqRev, _ := http.NewRequest("POST", ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":4,"method":"ping"}`))
	reqRev.Header.Set("Authorization", "Bearer "+tok2.AccessToken)
	rAfterReplay, _ := noRedir.Do(reqRev)
	rAfterReplay.Body.Close()
	if rAfterReplay.StatusCode != 401 {
		t.Fatalf("expected 401 after family replay revocation, got %d", rAfterReplay.StatusCode)
	}

}
