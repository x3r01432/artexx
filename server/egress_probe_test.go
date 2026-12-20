package server

// egress_probe_test.go - Offline test of egress probe.
// All services are started locally by httptest and do not access the real external network - otherwise CI will fail randomly due to network jitter.

import (
	"context"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeIPServer starts a fake IP echo service. Use a document-specific network segment to avoid confusion with the real address.
func fakeIPServer(ip string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ip":"` + ip + `"}`))
	}))
}

func TestProbeOneUserAgent(t *testing.T) {
	for _, ua := range []string{"", "Captured-UA/1.0"} {
		t.Run(ua, func(t *testing.T) {
			t.Setenv("ARTEX_HTTP_USER_AGENT", ua)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.UserAgent(); ua == "" && !strings.HasPrefix(got, "Mozilla/5.0 ") {
					t.Errorf("random UA missing: %q", got)
				} else if ua != "" && got != ua {
					t.Errorf("User-Agent = %q, want %q", got, ua)
				}
				fmt.Fprint(w, `{"ip":"203.0.113.7"}`)
			}))
			defer server.Close()
			ip, err := probeOne(context.Background(), server.Client(), server.URL)
			if err != nil || ip != "203.0.113.7" {
				t.Fatalf("ip = %q, err = %v", ip, err)
			}
		})
	}
}

// TestProbeEgress covers the input/response forms of probeEgress: success, illegal protocol, dead agent, bad response, and fallback.
// Each use case comes with its own server and assertion. When it fails, the name of t.Run directly indicates which one it is.
func TestProbeEgress(t *testing.T) {
	okSrv := fakeIPServer("203.0.113.7")
	defer okSrv.Close()
	htmlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body>access denied</body></html>"))
	}))
	defer htmlSrv.Close()
	deniedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusForbidden)
	}))
	defer deniedSrv.Close()
	fallbackSrv := fakeIPServer("203.0.113.42")
	defer fallbackSrv.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Host {
		case strings.TrimPrefix(okSrv.URL, "http://"):
			_, _ = w.Write([]byte(`{"ip":"203.0.113.7"}`))
		case strings.TrimPrefix(htmlSrv.URL, "http://"):
			_, _ = w.Write([]byte("<html><body>access denied</body></html>"))
		case strings.TrimPrefix(deniedSrv.URL, "http://"):
			http.Error(w, "nope", http.StatusForbidden)
		case strings.TrimPrefix(fallbackSrv.URL, "http://"):
			_, _ = w.Write([]byte(`{"ip":"203.0.113.42"}`))
		default:
			http.Error(w, "unknown target", http.StatusBadGateway)
		}
	}))
	defer proxy.Close()

	cases := []struct {
		name    string
		proxy   string
		probes  []string
		timeout time.Duration
		check   func(t *testing.T, res egressProbeResult)
	}{
		{
			name: "Obtain IP through agent", proxy: proxy.URL, probes: []string{okSrv.URL}, timeout: 5 * time.Second,
			check: func(t *testing.T, res egressProbeResult) {
				if !res.OK || res.ExitIP != "203.0.113.7" || res.Via != "http" {
					t.Fatalf("Get %+v, expect success and via=http, IP=203.0.113.7", res)
				}
			},
		},
		{
			// Use the time-consuming assertion to confirm that it is not actually connected to the network.
			name: "Illegal agreements are rejected locally", proxy: "ftp://127.0.0.1:21", probes: nil, timeout: time.Second,
			check: func(t *testing.T, res egressProbeResult) {
				if res.OK || res.Error == "" {
					t.Fatalf("Illegal protocols should fail with a reason, getting %+v", res)
				}
				if res.LatencyMS > 500 {
					t.Fatalf("Format verification should be completed locally and takes %dms which is too large", res.LatencyMS)
				}
				// A nil slice will be serialized into JSON null, and the front-end will crash when processed as an array.
				if res.Probes == nil {
					t.Fatal("probes should not be nil (null after serialization)")
				}
			},
		},
		{
			// The core return of this contribution: the format is legal but the port is not open, it must be recognized.
			name: "The reason why the dead agent is brought back", proxy: "socks5://127.0.0.1:1",
			probes: []string{"http://example.invalid"}, timeout: 2 * time.Second,
			check: func(t *testing.T, res egressProbeResult) {
				if res.OK {
					t.Fatal("Dead agents should not succeed")
				}
				if len(res.Probes) == 0 || res.Probes[0].Error == "" {
					t.Fatalf("Should try at least once and bring back the reason, get %+v", res.Probes)
				}
			},
		},
		{
			name: "HTML is not considered IP", proxy: proxy.URL, probes: []string{htmlSrv.URL}, timeout: 5 * time.Second,
			check: func(t *testing.T, res egressProbeResult) {
				if res.OK {
					t.Fatalf("The anti-crawl page/error page should not be regarded as IP, the actual exit_ip=%q", res.ExitIP)
				}
			},
		},
		{
			name: "If the first address fails, it will automatically change to the next one.", proxy: proxy.URL,
			probes: []string{deniedSrv.URL, fallbackSrv.URL}, timeout: 5 * time.Second,
			check: func(t *testing.T, res egressProbeResult) {
				if !res.OK || res.ExitIP != "203.0.113.42" {
					t.Fatalf("Should fall back to the second address and succeed, getting %+v", res)
				}
				if len(res.Probes) != 2 {
					t.Fatalf("Two attempts should be recorded, actual %d times", len(res.Probes))
				}
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.check(t, probeEgress(context.Background(), c.proxy, "", c.probes, c.timeout))
		})
	}
}

// TestProbeEgressThroughProxy verifies that the request has indeed passed through the proxy, and also confirms that via / via_label are filled in together.
//
// What is asserted is "the agent received the request", not "whether the result is correct": If you forget to set Transport.Proxy,
// The detection is still successful (the IP is obtained through direct connection), creating the illusion that "it looks like the agent is gone, but it is not."
// The fake proxy here does not forward, but directly returns an IP - when plaintext HTTP goes through the proxy, Go will send it the absolute URI.
func TestProbeEgressThroughProxy(t *testing.T) {
	var proxied int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&proxied, 1)
		_, _ = w.Write([]byte(`{"ip":"198.51.100.9"}`))
	}))
	defer proxy.Close()

	res := probeEgress(context.Background(), proxy.URL, "", []string{"http://example.invalid/ip"}, 5*time.Second)
	if !res.OK {
		t.Fatalf("Detection through the agent should be successful: %s / %+v", res.Error, res.Probes)
	}
	if atomic.LoadInt32(&proxied) == 0 {
		t.Fatal("The agent did not receive any request - indicating that Transport did not leave the agent")
	}
	if res.ExitIP != "198.51.100.9" {
		t.Fatalf("Exit IP = %q, expect proxy to return 198.51.100.9", res.ExitIP)
	}
	if res.Via != "http" || res.ViaLabel != "HTTP proxy" {
		t.Fatalf("via/via_label is incorrect: %q / %q", res.Via, res.ViaLabel)
	}
}

// TestProbeEgressTrustsCustomCA simulates the critical path "via MITM":
// It must fail if the CA is not passed (this step of proving trust is required), and it will succeed if it is passed.
func TestProbeEgressTrustsCustomCA(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ip":"192.0.2.5"}`))
	}))
	defer srv.Close()

	caPath := filepath.Join(t.TempDir(), "ca.pem")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(caPath, pemBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	if res := probeEgress(context.Background(), "", "", []string{srv.URL}, 5*time.Second); res.OK {
		t.Fatal("Should not succeed when self-signed CA is not trusted")
	}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT required", http.StatusMethodNotAllowed)
			return
		}
		upstream, err := net.Dial("tcp", r.Host)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		client, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			_ = upstream.Close()
			return
		}
		_, _ = fmt.Fprint(rw, "HTTP/1.1 200 Connection Established\r\n\r\n")
		_ = rw.Flush()
		go func() {
			_, _ = io.Copy(upstream, client)
			_ = upstream.Close()
		}()
		_, _ = io.Copy(client, upstream)
		_ = client.Close()
	}))
	defer proxy.Close()
	res := probeEgress(context.Background(), proxy.URL, caPath, []string{srv.URL}, 5*time.Second)
	if !res.OK || res.ExitIP != "192.0.2.5" {
		t.Fatalf("After trusting the CA, you should get the IP and get %+v / %+v", res.Error, res.Probes)
	}
}

// TestJudgeEgress verifies the judgment caliber of "overall pass": ② shall prevail if a proxy is configured, and ① will be used only if ② is skipped.
func TestJudgeEgress(t *testing.T) {
	ok := egressProbeResult{OK: true, ExitIP: "1.2.3.4"}
	bad := egressProbeResult{OK: false, Error: "x"}

	cases := []struct {
		name string
		rep  egressReport
		want bool
	}{
		{"No proxy: only ① direct connection", egressReport{Checks: []egressCheck{
			{Key: "direct", Result: ok}, {Key: "global", Skipped: true},
		}}, true},
		{"Equipped with an agent and connected", egressReport{Checks: []egressCheck{
			{Key: "direct", Result: ok}, {Key: "global", Result: ok},
		}}, true},
		// Key caliber: direct connection, proxy failure, the whole must not pass, otherwise the green light will be displayed.
		{"Direct connection but no proxy connection", egressReport{Checks: []egressCheck{
			{Key: "direct", Result: ok}, {Key: "global", Result: bad},
		}}, false},
		{"The agent is connected, but the direct connection is unavailable.", egressReport{Checks: []egressCheck{
			{Key: "direct", Result: bad}, {Key: "global", Result: ok},
		}}, true},
		{"Both lines fail", egressReport{Checks: []egressCheck{
			{Key: "direct", Result: bad}, {Key: "global", Result: bad},
		}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := judgeEgress(c.rep); got != c.want {
				t.Fatalf("got %v want %v", got, c.want)
			}
		})
	}
}

// TestEgressWarnings covers the triggering and "should not trigger" of five reminders.
// Each use case declares a substring of "must appear" and "must not appear", and both front and back sides are locked together.
func TestEgressWarnings(t *testing.T) {
	okChecks := []egressCheck{
		{Key: "direct", Result: egressProbeResult{OK: true, ExitIP: "9.9.9.9"}},
		{Key: "global", Result: egressProbeResult{OK: true, ExitIP: "8.8.8.8"}},
	}
	sameIP := []egressCheck{
		{Key: "direct", Result: egressProbeResult{OK: true, ExitIP: "9.9.9.9"}},
		{Key: "global", Result: egressProbeResult{OK: true, ExitIP: "9.9.9.9"}},
	}
	proxyDown := []egressCheck{
		{Key: "direct", Result: egressProbeResult{OK: true, ExitIP: "9.9.9.9"}},
		{Key: "global", Result: egressProbeResult{OK: false, Error: "connection refused"}},
	}

	cases := []struct {
		name    string
		rep     egressReport
		pending bool
		saved   string
		want    string // Required substring (empty = no check)
		wantNot string // substring that must not appear
	}{
		{"W2 off capture + socks5", egressReport{Capture: false, Configured: "socks5://1.2.3.4:1080", Checks: okChecks},
			false, "socks5://1.2.3.4:1080", "python urllib", ""},
		{"W2 does not give false positives: the saved method is http", egressReport{Capture: false, Configured: "socks5://1.2.3.4:1080", Checks: okChecks},
			true, "http://1.2.3.4:8080", "", "python urllib"},
		{"W2 does not miss the mark: only socks5 has been saved", egressReport{Capture: false, Configured: "http://1.2.3.4:8080", Checks: okChecks},
			true, "socks5://1.2.3.4:1080", "python urllib", ""},
		{"W2 ② Don’t mention it when there is no connection", egressReport{Capture: false, Configured: "socks5://1.2.3.4:1080", Checks: proxyDown},
			false, "socks5://1.2.3.4:1080", "", "python urllib"},
		{"W3 two lines of IP are the same", egressReport{Configured: "http://1.2.3.4:8080", Checks: sameIP},
			false, "", "Exit IP is the same", ""},
		{"W3 does not false positive: IP is different", egressReport{Configured: "http://1.2.3.4:8080", Checks: okChecks},
			false, "", "", "Exit IP is the same"},
		{"W4 Capture On + No Agent", egressReport{Capture: true, Configured: ""},
			false, "", "direct connection", ""},
		{"W4 does not give false positives: it has been saved and there is an agent", egressReport{Capture: true, Configured: ""},
			true, "http://1.2.3.4:8080", "", "Global agent is empty"},
		{"W1 form value not saved", egressReport{Capture: false, Configured: "socks5://1.2.3.4:1080"},
			true, "", "Not saved yet", ""},
		{"W5 loopback 127.0.0.1", egressReport{Configured: "http://127.0.0.1:7897"},
			false, "", "loopback address", ""},
		{"W5 loopback localhost", egressReport{Configured: "socks5://localhost:1080"},
			false, "", "loopback address", ""},
		{"W5 does not false positive: LAN address", egressReport{Configured: "http://192.168.1.5:8080"},
			false, "", "", "loopback address"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := egressWarnings(c.rep, c.pending, c.saved)
			if c.want != "" && !hasSubstr(w, c.want) {
				t.Fatalf("Expected to contain %q, actual %v", c.want, w)
			}
			if c.wantNot != "" && hasSubstr(w, c.wantNot) {
				t.Fatalf("Should not contain %q, actually %v", c.wantNot, w)
			}
		})
	}
}

// TestSchemeLabel ensures that there will be no incomprehensible fragments such as "via http" in the interface.
func TestSchemeLabel(t *testing.T) {
	cases := map[string]string{
		"http":    "HTTP proxy",
		"HTTPS":   "HTTPS proxy", // Case insensitive
		"socks5":  "SOCKS5 proxy",
		"socks5h": "SOCKS5 proxy",
		"socks4":  "SOCKS4 proxy", // Unknown protocol secret: at least readable
	}
	for in, want := range cases {
		if got := schemeLabel(in); got != want {
			t.Errorf("schemeLabel(%q)=%q, expect %q", in, got, want)
		}
	}
}

// TestEgressTarget locks the core decision: ② Where to send this line.
// The third type (capture on + unsaved) is the easiest to write incorrectly - taking it for granted that MITM will detect the old agent.
func TestEgressTarget(t *testing.T) {
	const (
		cfg  = "http://10.0.0.9:8080"
		mitm = "http://127.0.0.1:8788"
		ca   = "/app/data/traffic/_ca/mitmproxy-ca-cert.pem"
	)

	cases := []struct {
		name      string
		cfg       string
		capture   bool
		pending   bool
		agentPrxy string
		wantAddr  string
		wantCA    string
		wantViaM  bool
	}{
		{"Capture level: direct connection form value", cfg, false, false, mitm, cfg, "", false},
		{"Capture off + not saved: still directly connected to the form value", cfg, false, true, mitm, cfg, "", false},
		{"Capture On + Saved: Go MITM and bring CA", cfg, true, false, mitm, mitm, ca, true},
		{"Capture On + Unsaved: Skip MITM", cfg, true, true, mitm, cfg, "", false},
		{"Empty proxy: no request is sent", "", true, false, mitm, "", "", false},
		// Boundary: When the capture is on but the MITM address cannot be obtained, the form value is returned and an empty address cannot be returned.
		{"Capture is enabled but the MITM address cannot be obtained", cfg, true, false, "", cfg, "", false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			addr, gotCA, viaM := egressTarget(c.cfg, c.capture, c.pending, c.agentPrxy, ca)
			if addr != c.wantAddr || gotCA != c.wantCA || viaM != c.wantViaM {
				t.Fatalf("get (addr=%q ca=%q viaMITM=%v), expect (%q %q %v)",
					addr, gotCA, viaM, c.wantAddr, c.wantCA, c.wantViaM)
			}
		})
	}
}

// TestBuildProbeTransport overrides three invariants of Transport:
// Direct connection does not read environment variables, an error will be reported if the CA file does not exist, and an error will be reported if the CA content is illegal.
func TestBuildProbeTransport(t *testing.T) {
	// It cannot be tested by sending a request after t.Setenv: ProxyFromEnvironment is only initialized once in the process.
	// After the previous use case is run, the environment variables no longer take effect, and the test results are false green. Here it is directly asserted that Proxy is nil.
	t.Run("Direct connection does not read HTTP_PROXY", func(t *testing.T) {
		t.Setenv("HTTP_PROXY", "http://127.0.0.1:9")
		t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
		tr, err := buildProbeTransport(nil, "")
		if err != nil {
			t.Fatalf("An empty CA should not report an error: %v", err)
		}
		if tr.Proxy != nil {
			t.Fatal("Directly connected Transport should not set Proxy, otherwise it will read HTTP_PROXY")
		}
	})

	t.Run("CA file does not exist", func(t *testing.T) {
		if _, err := buildProbeTransport(nil, "/nonexistent/ca.pem"); err == nil {
			t.Fatal("Should return an error instead of silently downgrading to a Transport that reports x509")
		}
	})

	t.Run("CA content is not PEM", func(t *testing.T) {
		bad := filepath.Join(t.TempDir(), "bad.pem")
		if err := os.WriteFile(bad, []byte("not a pem"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := buildProbeTransport(nil, bad); err == nil {
			t.Fatal("should return an error")
		}
	})
}

// hasSubstr determines whether an item in the warning list contains the specified substring.
func hasSubstr(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// TestValidateProbeURL locks the permission boundaries of probe_url: private network permission, local machine and link local rejection.
func TestValidateProbeURL(t *testing.T) {
	t.Setenv(repeaterAllowLocalEnv, "1") // probe_url must not be affected by the repeater's escape hatch

	ok := []string{
		"http://192.168.132.130:19000/", // The main purpose of custom detection service
		"https://api.ipify.org?format=json",
		"http://10.0.0.5:8080/",
		"https://172.16.10.20/",
		"http://example.com/",
	}
	for _, raw := range ok {
		if _, err := validateProbeURL(raw); err != nil {
			t.Fatalf("%s should be released, but reported %v", raw, err)
		}
	}

	bad := map[string]string{
		"ftp://example.com/":             "Only supports http/https",
		"file:///etc/passwd":             "Only supports http/https",
		"/relative/path":                 "Only supports http/https",
		"http:///nohost":                 "Missing hostname",
		"http://127.0.0.1:8080/":         "Deny access to this machine",
		"http://localhost:8080/":         "Deny access to this machine",
		"http://169.254.169.254/latest/": "Deny access to this machine",
		"http://[::1]:8080/":             "Deny access to this machine",
	}
	for raw, want := range bad {
		_, err := validateProbeURL(raw)
		if err == nil {
			t.Fatalf("%s should be rejected", raw)
		}
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("The error report of %s should contain %q, but the actual %v", raw, want, err)
		}
	}
}

// TestProbeCheckRedirect confirms redirection hop-by-hop verification: broken across hosts, local machines and too many hops.
func TestProbeCheckRedirect(t *testing.T) {
	t.Setenv(repeaterAllowLocalEnv, "")

	via := []*http.Request{httptest.NewRequest(http.MethodGet, "https://api.ipify.org", nil)}
	if err := probeCheckRedirect(httptest.NewRequest(http.MethodGet, "https://api.ipify.org/ip", nil), via); err != nil {
		t.Fatalf("Same host redirection should be allowed, actual %v", err)
	}
	if err := probeCheckRedirect(httptest.NewRequest(http.MethodGet, "https://ifconfig.me/ip", nil), via); err == nil {
		t.Fatal("Redirects across public network hosts must be rejected")
	}
	if err := probeCheckRedirect(httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8787/api/settings", nil), via); err == nil {
		t.Fatal("Redirects to this machine must be denied")
	}
	if err := probeCheckRedirect(httptest.NewRequest(http.MethodGet, "https://api.ipify.org", nil),
		[]*http.Request{via[0], via[0], via[0]}); err == nil {
		t.Fatal("More than 3 hops must be rejected")
	}

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ip":"203.0.113.9"}`))
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	defer redirector.Close()
	_, err := (&http.Client{CheckRedirect: probeCheckRedirect}).Get(redirector.URL)
	if err == nil || !strings.Contains(err.Error(), "Deny cross-host redirects") {
		t.Fatalf("httptest cross-host should fail with 302, getting %v", err)
	}
}

// TestProbeEgressBlocksLoopback confirms that the dial-up phase really blocks the local address (excluding URL verification,
// The thing to guard against is "the domain name becomes 127.0.0.1 after resolution").
func TestProbeEgressBlocksLoopback(t *testing.T) {
	t.Setenv(repeaterAllowLocalEnv, "1")
	srv := fakeIPServer("203.0.113.7")
	defer srv.Close()

	res := probeEgress(context.Background(), "", "", []string{srv.URL}, 2*time.Second)
	if res.OK {
		t.Fatalf("Connection to 127.0.0.1 should fail, actual %+v", res)
	}
	if len(res.Probes) != 1 || !strings.Contains(res.Probes[0].Error, "Deny access to this machine") {
		t.Fatalf("The error should indicate that the local address was rejected, the actual address is %+v", res.Probes)
	}
	if strings.Contains(res.Probes[0].Error, repeaterAllowLocalEnv) {
		t.Fatalf("probe error should not prompt repeater local escape hatch, actual %+v", res.Probes[0])
	}
}

// TestMaskSecrets confirms that credentials are not leaked to the interface with the results.
func TestMaskSecrets(t *testing.T) {
	cases := map[string]string{
		"http://user:pass@192.168.1.5:8080": "http://***@192.168.1.5:8080",
		"http://192.168.1.5:8080":           "http://192.168.1.5:8080",
		`socks5://u:p@h:1080: dial tcp`:     "socks5://***@h:1080: dial tcp",
	}
	for in, want := range cases {
		if got := maskSecrets(in); got != want {
			t.Fatalf("maskSecrets(%q) = %q, expects %q", in, got, want)
		}
	}
}
