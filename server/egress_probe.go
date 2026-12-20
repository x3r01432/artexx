package server

// egress_probe.go - Global egress proxy connectivity probe.
//
// settings.global_proxy only performs format verification when saving and does not send a single byte, so even dead proxies can be saved successfully.
// The detection request is actually sent here: ① the directly connected egress IP, ② the egress IP via this proxy.
// ② Which address to send to is determined by egressTarget - that is the only judgment required in this document.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/Autumn-27/artex/internal/httpidentity"
	"github.com/Autumn-27/artex/traffic"
)

const settingEgressProbeURL = "egress_probe_url"

// defaultEgressProbes is tried in order, stopping when the first one succeeds; used when the custom address is empty.
var defaultEgressProbes = []string{
	"https://api.ipify.org?format=json", // Return {"ip":"1.2.3.4"}
	"https://ifconfig.me/ip",            // Return plain text 1.2.3.4
}

func (m *Manager) EgressProbeURL() string {
	if m == nil || m.pg == nil {
		return ""
	}
	raw, _, _ := m.pg.GetSetting(settingEgressProbeURL)
	return strings.TrimSpace(raw)
}

// egressProbes reads settings for every probe so saves take effect without a restart.
func (m *Manager) egressProbes() []string {
	if raw := m.EgressProbeURL(); raw != "" {
		return []string{raw}
	}
	return defaultEgressProbes
}

// validateProbeURL only passes absolute http(s) addresses that point to "non-native, non-link-local" addresses.
//
// This interface needs to be logged in, but still needs to be blocked: the agent may be induced by the target page to adjust it, and the "local machine" in the container is ARTEX
// self (management port, cloud metadata 169.254.169.254). **Private network addresses are deliberately released**——Customized detection service
// The main purpose is intranet echo. Blocking 192.168/10/172.16 is equivalent to abolishing this function.
func validateProbeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("probe_url is not a valid URL")
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return "", errors.New("probe_url only supports http/https")
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", errors.New("probe_url is missing hostname")
	}
	if err := probeCheckURL(u); err != nil {
		return "", err
	}
	return raw, nil
}

// probeCheckRedirect performs hop-by-hop verification to block the bypass method of "public network address 302 to 127.0.0.1".
func probeCheckRedirect(next *http.Request, via []*http.Request) error {
	if len(via) >= 3 {
		return errors.New("Too many redirects")
	}
	if len(via) > 0 && next.URL.Host != via[0].URL.Host {
		return fmt.Errorf("Reject cross-host redirection (%s → %s)", via[0].URL.Host, next.URL.Host)
	}
	return probeCheckURL(next.URL)
}

// probeCheckURL rejects only loopback, link-local, unspecified, and multicast
// destinations. RFC1918 addresses remain valid for intranet echo services.
func probeCheckURL(u *url.URL) error {
	host := strings.TrimSuffix(strings.TrimSpace(u.Hostname()), ".")
	if zone := strings.IndexByte(host, '%'); zone >= 0 {
		host = host[:zone]
	}
	ip := net.ParseIP(host)
	if ip == nil && repeaterLooksNumericHost(host) {
		var ok bool
		ip, ok = repeaterParseLegacyIPv4(host)
		if !ok {
			return fmt.Errorf("Reject unresolved numeric host address %q", host)
		}
	}
	if strings.EqualFold(host, "localhost") || (ip != nil && probeIsBlockedDialIP(ip)) {
		return errors.New("Deny access to local/link-local addresses")
	}
	return nil
}

func probeIsBlockedDialIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	return ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()
}

// probeBlockSensitiveDial is always enabled for direct probes. Unlike the
// repeater, probe_url has no local-target escape hatch.
func probeBlockSensitiveDial(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("Unable to resolve destination address %q", host)
	}
	if probeIsBlockedDialIP(ip) {
		return fmt.Errorf("Access denied to local/link-local address %s", ip)
	}
	return nil
}

// userinfoRe matches user:pass@ in the URL.
var userinfoRe = regexp.MustCompile(`://[^/@\s]+@`)

// maskSecrets removes the username and password from the URL. They will go to Configured/Path/probes[].error,
// These three places will be rendered by the interface or written into the log.
func maskSecrets(s string) string { return userinfoRe.ReplaceAllString(s, "://***@") }

// egressAttempt retains the failure reason of each address to distinguish between "cannot connect to the proxy" and "the proxy is connected but cannot get out of the network".
type egressAttempt struct {
	URL       string `json:"url"`
	OK        bool   `json:"ok"`
	IP        string `json:"ip,omitempty"`
	LatencyMS int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

// egressProbeResult is a detection summary of the link form.
type egressProbeResult struct {
	OK        bool            `json:"ok"`
	ExitIP    string          `json:"exit_ip,omitempty"` // Exit IP seen by the outside world
	Via       string          `json:"via,omitempty"`     // direct / http / https / socks5
	ViaLabel  string          `json:"via_label,omitempty"`
	LatencyMS int64           `json:"latency_ms"`
	Error     string          `json:"error,omitempty"`
	Probes    []egressAttempt `json:"probes"` // Details of each address for easy troubleshooting
	// proxyAlive records that probing through a proxy proved the proxy itself
	// completed handshake and responded (e.g. an HTTPS echo site returned
	// 429/503/HTML, or a SOCKS5 proxy returned a target-unreachable reply),
	// with zero proxy-transport errors. Used by automatic failure confirmation
	// when no custom egress_probe_url is configured; never alters manual UI OK.
	proxyAlive bool
}

// egressCheck is a line in the report, corresponding to a link state.
type egressCheck struct {
	Key        string            `json:"key"`   // direct | global
	Label      string            `json:"label"` // Chinese instructions, displayed directly on the front end
	Path       string            `json:"path"`  // Actual proxy address used (empty = direct connection)
	Skipped    bool              `json:"skipped,omitempty"`
	SkipReason string            `json:"skip_reason,omitempty"`
	SkipCode   string            `json:"skip_code,omitempty"`
	Result     egressProbeResult `json:"result"`
}

// egressReport is the return body of POST /api/settings/proxy/test.
type egressReport struct {
	OK             bool             `json:"ok"`          // Please refer to "② via global proxy"; if no proxy is configured, please refer to "① Direct connection"
	Capture        bool             `json:"capture"`     // Whether traffic capture is currently enabled
	Configured     string           `json:"configured"`  // global_proxy passed from the form
	AgentProxy     string           `json:"agent_proxy"` // Actual return value of ProxyAddr()
	Checks         []egressCheck    `json:"checks"`
	Warnings       []string         `json:"warnings,omitempty"`
	WarningDetails []productMessage `json:"warning_details,omitempty"`
}

// probeEgress does not touch the database or server, so it can be directly adjusted during testing and completely offline.
func probeEgress(ctx context.Context, proxyRaw, caPEMPath string, probes []string, timeout time.Duration) egressProbeResult {
	start := time.Now()

	// Reuse the verification of traffic packets to ensure that there is only one definition of "what is a legal agent" in the entire project.
	var proxyURL *url.URL
	if strings.TrimSpace(proxyRaw) != "" {
		u, err := traffic.ValidateProxyURL(proxyRaw)
		if err != nil {
			return egressProbeResult{
				OK:        false,
				Error:     maskSecrets(err.Error()),
				LatencyMS: time.Since(start).Milliseconds(),
				// An empty array is not nil: nil will be serialized into JSON null, and the front end will explode when processed as an array.
				Probes: []egressAttempt{},
			}
		}
		proxyURL = u
	}

	tr, caErr := buildProbeTransport(proxyURL, caPEMPath)

	client := &http.Client{
		Transport: tr,
		// 2 seconds wider than ctx, let ctx expire first, and the error will be "context deadline exceeded".
		Timeout:       timeout + 2*time.Second,
		CheckRedirect: probeCheckRedirect,
	}

	attempts := make([]egressAttempt, 0, len(probes))
	anyProxyDialErr := false
	anyProxyAnswered := false
	for _, target := range probes {
		if ctx.Err() != nil {
			break
		}
		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		t0 := time.Now()
		ip, proxyAnswered, err := probeOneWithStatus(reqCtx, client, target)
		cancel()

		a := egressAttempt{URL: maskSecrets(target), LatencyMS: time.Since(t0).Milliseconds()}
		if err != nil {
			a.Error = maskSecrets(err.Error())
			// Only add one sentence for certificate errors, otherwise irrelevant CA instructions will be displayed if the agent cannot be connected.
			// Must be written into probes[].error - it is the interface that is rendered, not result.error.
			if caErr != nil && strings.Contains(a.Error, "certificate") {
				a.Error = "The CA for traffic capture is not available (" + caErr.Error() + "): Certificate errors may come from this." + a.Error
			}
			if proxyURL != nil {
				if isGlobalProxyDialFailure(err, proxyRaw) {
					anyProxyDialErr = true
				} else if proxyAnswered || isSocksTargetReply(err, proxyRaw) {
					anyProxyAnswered = true
				}
			}
		} else {
			a.OK, a.IP = true, ip
		}
		attempts = append(attempts, a)

		if a.OK {
			// via refers to the proxy protocol, not the export network type.
			via, viaLabel := "direct", "direct connection"
			if proxyURL != nil {
				via, viaLabel = proxyURL.Scheme, schemeLabel(proxyURL.Scheme)
			}
			return egressProbeResult{
				OK:         true,
				ExitIP:     ip,
				Via:        via,
				ViaLabel:   viaLabel,
				LatencyMS:  time.Since(start).Milliseconds(),
				Probes:     attempts,
				proxyAlive: proxyURL != nil,
			}
		}
	}

	return egressProbeResult{
		OK:         false,
		Error:      "All detection addresses failed",
		LatencyMS:  time.Since(start).Milliseconds(),
		Probes:     attempts,
		proxyAlive: proxyURL != nil && ctx.Err() == nil && anyProxyAnswered && !anyProxyDialErr,
	}
}

// schemeLabel translates the protocol name into human language ("http" → "HTTP proxy").
func schemeLabel(scheme string) string {
	switch strings.ToLower(scheme) {
	case "http":
		return "HTTP proxy"
	case "https":
		return "HTTPS proxy"
	case "socks5", "socks5h":
		return "SOCKS5 proxy"
	default:
		return strings.ToUpper(scheme) + " proxy"
	}
}

// buildProbeTransport cannot use http.DefaultTransport: its Proxy will read HTTP_PROXY in the container,
// In this way, "testing direct connection" actually uses the agent. Here, leaving nil for Proxy is a true direct connection.
func buildProbeTransport(proxyURL *url.URL, caPEMPath string) (*http.Transport, error) {
	tr := &http.Transport{
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: 8 * time.Second,
	}
	if proxyURL != nil {
		tr.Proxy = http.ProxyURL(proxyURL)
	} else {
		// Check again during the dial-up phase during direct connection: block "Domain name becomes 127.0.0.1 after resolution" (DNS rebinding).
		// Do not install when using the proxy - the proxy address is dialed at that time, and the local proxy configured by the user at 127.0.0.1 is allowed.
		tr.DialContext = (&net.Dialer{Timeout: 10 * time.Second, Control: probeBlockSensitiveDial}).DialContext
	}
	// If the CA is unavailable, do not panic. Take the reason back and spell in the failure reason - otherwise you will only see x509 and not the real reason.
	if path := strings.TrimSpace(caPEMPath); path != "" {
		pemBytes, err := os.ReadFile(path)
		if err != nil {
			return tr, fmt.Errorf("Cannot read %s", path)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pemBytes) {
			return tr, fmt.Errorf("%s is not a valid PEM", path)
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: pool}
	}
	return tr, nil
}

// probeOne supports JSON ({"ip":"..."}) and plain text; if it is not recognized, it will report an error and never guess an IP.
func probeOne(ctx context.Context, client *http.Client, target string) (string, error) {
	ip, _, err := probeOneWithStatus(ctx, client, target)
	return ip, err
}

func probeOneWithStatus(ctx context.Context, client *http.Client, target string) (string, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", false, err
	}
	httpidentity.Apply(req)

	resp, err := client.Do(req)
	if err != nil {
		// Return as it is: dial refused / deadline exceeded / x509 each corresponds to different faults.
		return "", false, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if err != nil {
		return "", false, err
	}
	if resp.StatusCode == http.StatusProxyAuthRequired {
		return "", false, errors.New("HTTP 407 Proxy Authentication Required")
	}
	// For HTTPS targets, receiving any HTTP response proves proxy CONNECT +
	// origin TLS succeeded. For plain HTTP targets, non-5xx responses (e.g. 429
	// or an HTML error page) indicate the proxy itself answered, while 5xx may
	// be a proxy-generated 502/503/504 gateway failure.
	proxyAnswered := strings.EqualFold(req.URL.Scheme, "https") || resp.StatusCode < 500
	if resp.StatusCode != http.StatusOK {
		return "", proxyAnswered, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	var v struct {
		IP string `json:"ip"`
	}
	if json.Unmarshal(body, &v) == nil && v.IP != "" {
		if net.ParseIP(strings.TrimSpace(v.IP)) == nil {
			return "", proxyAnswered, errors.New("The ip field in the response is not a legal IP")
		}
		return strings.TrimSpace(v.IP), true, nil
	}

	// net.ParseIP blocks HTML (anti-crawling pages, proxy error pages) by the way.
	if s := strings.TrimSpace(string(body)); net.ParseIP(s) != nil {
		return s, true, nil
	}
	return "", proxyAnswered, fmt.Errorf("Unable to resolve IP from response (received %d bytes, possibly anti-crawl or proxy error page)", len(body))
}

// egressTarget determines ② where to send the request:
//
//	capture off → form value; capture on + saved → MITM; capture on + unsaved → form value (skips MITM)
//
// The third type cannot use MITM: the upstream of MITM is only updated by SetGlobalProxy, and the new value in the request body cannot be read.
// Walking it will only detect the old proxy. viaMITM Allows the caller to relax the timeout.
func egressTarget(cfg string, capture, pending bool, agentProxy, agentCA string) (addr, ca string, viaMITM bool) {
	if cfg == "" {
		return "", "", false
	}
	if capture && !pending && agentProxy != "" {
		return agentProxy, agentCA, true
	}
	return cfg, "", false
}

// Semantic alignment of testEgressProxy testWebSearch: The address is taken from the request body (can be tested even if it is not saved),
// Empty = test direct connection, always return 200 and use ok to express the result.
func (s *Server) testEgressProxy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GlobalProxy string  `json:"global_proxy"`
		ProbeURL    *string `json:"probe_url"` // Omitted = saved address; empty string = default; non-empty = temporary overwrite
		Resume      bool    `json:"resume"`    // manual settings probe may release paused_by_proxy tasks
	}
	// The request body has only one address, and an upper limit is provided to avoid being stuffed with a large payload.
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	// An empty body is equivalent to measuring direct connection.
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, 400, err.Error())
		return
	}

	probes := s.m.egressProbes()
	if req.ProbeURL != nil {
		probes = defaultEgressProbes
		if u := strings.TrimSpace(*req.ProbeURL); u != "" {
			checked, err := validateProbeURL(u)
			if err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			probes = []string{checked}
		}
	}

	// These three calls determine which path the agent will take.
	capture := s.m.TrafficEnabled() // Traffic capture switch
	agentProxy := s.m.ProxyAddr()   // agent the actual proxy address used
	agentCA := s.m.ProxyCACert()    // MITM's CA path when capture is on; empty when capture is off
	savedProxy := s.m.GlobalProxy() // saved global_proxy

	// The overall upper limit is 40 seconds: a single Timeout only takes one trip, not the total trip; the front-end fetch does not time out.
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	var proxyGuards map[string]proxyReconnectGuard
	if req.Resume {
		proxyGuards = s.snapshotProxyReconnectGuardsWithExhausted(false, true)
	}

	configuredProxy := strings.TrimSpace(req.GlobalProxy)
	if strings.Contains(configuredProxy, "***") || strings.Contains(configuredProxy, "******") {
		configuredProxy = s.m.GlobalProxy()
	}
	// When the form value ≠ the saved value, ② is still measured according to the form value, but the agent uses the saved value - a prompt is required.
	// Normalized comparison: trailing slashes are not counted as "unsaved".
	pending := normalizeProxy(configuredProxy) != normalizeProxy(savedProxy)
	rep := egressReport{
		Capture:    capture,
		Configured: maskSecrets(configuredProxy),
		AgentProxy: maskSecrets(agentProxy),
	}

	rep.Checks = append(rep.Checks, egressCheck{
		Key:    "direct",
		Label:  "① Direct IP (without proxy)",
		Result: s.runProxyProbe(ctx, "", "", probes, 10*time.Second),
	})

	if configuredProxy != "" {
		probeAddr, probeCA, viaMITM := egressTarget(configuredProxy, capture, pending, agentProxy, agentCA)
		timeout := 10 * time.Second
		if viaMITM {
			timeout = 15 * time.Second // One more hop TLS decryption + re-signing
		}
		rep.Checks = append(rep.Checks, egressCheck{
			Key:   "global",
			Label: "② Export IP through global proxy",
			// Path is the actual detection address (8788 when passing MITM), look at this when troubleshooting.
			Path:   maskSecrets(probeAddr),
			Result: s.runProxyProbe(ctx, probeAddr, probeCA, probes, timeout),
		})
	} else {
		skipReason := "The input box is empty and no proxy is configured."
		skipCode := "no_proxy"
		if savedProxy != "" {
			// Saying "Agent is not configured" would negate W1 ("Agent still uses xxx").
			skipReason = "The input box is empty; the saved proxy is still in effect"
			skipCode = "saved_proxy_active"
		}
		rep.Checks = append(rep.Checks, egressCheck{
			Key:        "global",
			Label:      "② Export IP through global proxy",
			Skipped:    true,
			SkipReason: skipReason,
			SkipCode:   skipCode,
			Result:     egressProbeResult{Probes: []egressAttempt{}},
		})
	}

	rep.OK = judgeEgress(rep)
	rep.Warnings = egressWarnings(rep, pending, savedProxy)
	rep.WarningDetails = egressWarningDetails(rep, pending, savedProxy)
	if req.Resume && rep.OK && !pending {
		// The navbar uses the same probe endpoint for display-only polling but
		// omits resume. Only an explicit settings-page test can release the
		// guarded paused_by_proxy tasks.
		s.proxyReconnectSuccessWithGuards(proxyGuards, nil)
	}
	writeJSON(w, 200, rep)
}

// normalizeProxy only normalizes the writing method and does not perform verification; empty strings and parsing failures are returned as they are.
func normalizeProxy(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

// judgeEgress is based on ②; ② is skipped before looking at ①. You cannot "succeed if any one line succeeds."
func judgeEgress(rep egressReport) bool {
	for _, c := range rep.Checks {
		if c.Key == "global" && !c.Skipped {
			return c.Result.OK
		}
	}
	for _, c := range rep.Checks {
		if c.Key == "direct" {
			return c.Result.OK
		}
	}
	return false
}

// egressWarnings generates "easy to ignore when looking at numbers" reminders.
func egressWarnings(rep egressReport, pending bool, savedProxy string) []string {
	var out []string
	for _, notice := range egressWarningDetails(rep, pending, savedProxy) {
		out = append(out, notice.Message)
	}
	return out
}

func egressWarningDetails(rep egressReport, pending bool, savedProxy string) []productMessage {
	var out []productMessage
	add := func(code string, params map[string]any, message string) {
		out = append(out, productMessage{Code: code, Params: params, Message: message})
	}
	safeSavedProxy := maskSecrets(savedProxy)

	// W1 agent uses the saved configuration. If you don't explain it clearly, it will be regarded as "tested = configured".
	if pending {
		switch {
		case rep.Configured == "":
			add("pending_direct", map[string]any{"proxy": safeSavedProxy}, "This address has not been saved and is still used by the Agent "+safeSavedProxy+". After saving, it will be changed to direct connection.")
		case savedProxy == "":
			add("pending_proxy", nil, "This address has not been saved and the Agent is still directly connected."+
				"The above result corresponds to the value in the input box and will take effect after saving.")
		default:
			add("pending_change", map[string]any{"proxy": safeSavedProxy}, "This address has not been saved and is still used by the Agent "+safeSavedProxy+
				". The above result corresponds to the value in the input box and will take effect after saving.")
		}
	}

	var directIP, proxyIP string
	proxyOK := false
	for _, c := range rep.Checks {
		switch c.Key {
		case "direct":
			directIP = c.Result.ExitIP
		case "global":
			if !c.Skipped {
				proxyIP = c.Result.ExitIP
				proxyOK = c.Result.OK
			}
		}
	}

	// W2 looks at the saved value; it only prompts when ② is passed - if it fails, "it does not mean that it is passed here" itself is not true.
	if !rep.Capture && proxyOK && strings.HasPrefix(strings.ToLower(savedProxy), "socks5") {
		add("socks_without_capture", nil, "Currently it is \"turn off capture + socks5\": this test uses the Go client (must comply with the proxy),"+
			"But the agent's tools are not necessarily - curl can run, but python urllib will directly report an error."+
			"So it does not mean that the tool can be used; to make it stable and effective, please enable traffic capture (dialed by MITM personally).")
	}

	// The two lines of W3 are the same → The proxy may not be in effect, or the peer is only forwarding transparently.
	if directIP != "" && proxyIP != "" && directIP == proxyIP {
		add("same_ip", map[string]any{"ip": directIP}, fmt.Sprintf("The direct connection is the same as the export IP of the proxy (%s): the proxy may not be in effect and is only transparently forwarded."+
			"It is also possible that the springboard machine and the local machine are behind the same NAT (the exits are originally the same)."+
			"To distinguish: fill in an intranet echo service in the \"Customized IP detection service\" and see if the source IP it sees has become a springboard.", directIP))
	}

	// W4 also looks at the saved value, otherwise it will be inconsistent with W1.
	if rep.Capture && savedProxy == "" {
		add("capture_direct", nil, "Traffic capture has been enabled, but the global proxy is empty: the capture is only responsible for recording, and the exit is still directly connected.")
	}

	// 127.0.0.1 in the W5 container refers to the container itself and cannot connect to the agent on the host.
	if isLoopbackProxy(rep.Configured) {
		add("loopback_proxy", nil, "The proxy address is the loopback address (127.0.0.1/localhost)."+
			"If ARTEX runs in a container, 127.0.0.1 here refers to the container itself and cannot connect to the agent on the host;"+
			"Please use the host's reachable IP instead (such as http://192.168.x.x:port).")
	}

	return out
}

func isLoopbackProxy(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
