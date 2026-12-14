package safenet

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestValidateAndNormalizeURL_DualModeSSRF(t *testing.T) {
	cloudCfg := Config{
		CloudStrictHTTPS:    true,
		AllowedPorts:        []int{443, 8443},
		MaxResponseBodyByte: 2 << 20,
	}

	blockedInCloud := []string{
		"http://phasegrid.tokeny-ai.com/api/v1/auth/me",
		"https://169.254.169.254/latest/meta-data/",
		"https://100.100.100.200/latest/meta-data/",
		"https://[::ffff:169.254.169.254]/",
		"https://[::169.254.169.254]/",
		"https://[::ffff:0:169.254.169.254]/",
		"https://[::ffff:127.0.0.1]:8443/",
		"https://127.0.0.1:8443/",
		"https://10.0.0.8:443/",
		"https://0x7f000001/",
		"https://2130706433/",
		"https://user:pass@phasegrid.tokeny-ai.com/",
		"https://phasegrid.tokeny-ai.com:8092/",
	}
	for _, raw := range blockedInCloud {
		if _, err := ValidateAndNormalizeURL(raw, cloudCfg); err == nil {
			t.Fatalf("expected cloud safenet to block %q, but it was allowed", raw)
		}
	}

	if got, err := ValidateAndNormalizeURL("https://phasegrid.tokeny-ai.com/api/v1/auth/me", cloudCfg); err != nil || got == "" {
		t.Fatalf("expected valid public https URL to pass, got err=%v", err)
	}

	// Standalone mode with explicit 127.0.0.1:8092 allowlist for local PhaseGrid dev
	localCfg := Config{
		CloudStrictHTTPS: false,
		AllowedPorts:     []int{443, 8443},
		AllowedHostPorts: []string{"127.0.0.1:8092"},
	}
	if _, err := ValidateAndNormalizeURL("http://127.0.0.1:8092/api/v1/auth/me", localCfg); err != nil {
		t.Fatalf("expected explicit allowlisted local PhaseGrid 127.0.0.1:8092 to pass, got %v", err)
	}
	// Cloud metadata MUST still be blocked even in standalone mode!
	for _, meta := range []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://100.100.100.200/latest/meta-data/",
		"http://[::ffff:169.254.169.254]/",
		"http://127.0.0.1:6379/", // Unallowlisted port (e.g. local Redis) MUST be blocked!
	} {
		if _, err := ValidateAndNormalizeURL(meta, localCfg); err == nil {
			t.Fatalf("expected standalone safenet to block %q, but it was allowed", meta)
		}
	}

	// Real HTTP dial test against allowlisted loopback server (guards against 4-in-6 ::ffff:a.b.c.d false blocks).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	cli := NewClient(Config{CloudStrictHTTPS: false, AllowedHostPorts: []string{u.Host}})
	resp, err := cli.Get(srv.URL + "/ok")
	if err != nil {
		t.Fatalf("expected allowlisted loopback dial to succeed, got %v", err)
	}
	resp.Body.Close()
}
