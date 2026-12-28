package shermecore

// Тесты проводки VSM v5 (host/fp/ech/mtu/h3/chaff): парсинг vsm:// URI и
// client.json, канонический URI round-trip, проводка в rutwisvpn.ClientConfig.

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestParseVsmURIV5Params — все v5-параметры из vsm:// URI попадают в ServerNode.
func TestParseVsmURIV5Params(t *testing.T) {
	uri := "vsm://pskhex@edge.example.com:443?baseUrl=https://cdn.example.com&pub=serverpubhex" +
		"&host=front.example.com&fp=firefox135&ech=1&mtu=1400&h3=1&chaff=1#V5"
	nodes := ParseRawLinks(uri, "sub5")
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	n := nodes[0]
	if n.VsmHostHeader != "front.example.com" {
		t.Errorf("VsmHostHeader = %q, want front.example.com", n.VsmHostHeader)
	}
	if n.VsmBrowserProfile != "firefox135" {
		t.Errorf("VsmBrowserProfile = %q, want firefox135", n.VsmBrowserProfile)
	}
	if !n.VsmECHEnabled {
		t.Error("VsmECHEnabled = false, want true")
	}
	if n.VsmMTUHint != 1400 {
		t.Errorf("VsmMTUHint = %d, want 1400", n.VsmMTUHint)
	}
	if !n.VsmH3Decoy {
		t.Error("VsmH3Decoy = false, want true")
	}
	if !n.VsmBackgroundChaff {
		t.Error("VsmBackgroundChaff = false, want true")
	}
}

// TestParseVsmURIV5Defaults — без v5-параметров поля нейтральны (v4-совместимость).
func TestParseVsmURIV5Defaults(t *testing.T) {
	uri := "vsm://pskhex@edge.example.com:443?baseUrl=https://cdn.example.com&pub=serverpubhex#V4"
	nodes := ParseRawLinks(uri, "sub5")
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	n := nodes[0]
	if n.VsmHostHeader != "" || n.VsmBrowserProfile != "" || n.VsmECHEnabled ||
		n.VsmMTUHint != 0 || n.VsmH3Decoy || n.VsmBackgroundChaff {
		t.Errorf("v5 defaults not neutral: %+v", n)
	}
}

// TestNormalizeVsmBrowserProfile — канонизация имён профилей.
func TestNormalizeVsmBrowserProfile(t *testing.T) {
	cases := []struct{ in, want string }{
		{"chrome133", "chrome133"},
		{"Chrome", "chrome133"},
		{"firefox135", "firefox135"},
		{"Firefox", "firefox135"},
		{"safari18", "safari18"},
		{"Safari", "safari18"},
		{"random", "random"},
		{"  RANDOM  ", "random"},
		{"", ""},
		{"nonsense", ""},
		{"edge", ""},
	}
	for _, tc := range cases {
		if got := normalizeVsmBrowserProfile(tc.in); got != tc.want {
			t.Errorf("normalizeVsmBrowserProfile(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestParseVsmURIV5BadProfileIgnored — неизвестный fp не сохраняется.
func TestParseVsmURIV5BadProfileIgnored(t *testing.T) {
	uri := "vsm://pskhex@edge.example.com:443?baseUrl=https://cdn.example.com&pub=serverpubhex&fp=nonsense#X"
	nodes := ParseRawLinks(uri, "sub5")
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	if nodes[0].VsmBrowserProfile != "" {
		t.Errorf("VsmBrowserProfile = %q, want empty", nodes[0].VsmBrowserProfile)
	}
}

// TestParseVsmClientJSONV5 — v5-поля из client.json попадают в ServerNode.
func TestParseVsmClientJSONV5(t *testing.T) {
	raw := `{
		"serverPubHex": "aabb",
		"userPskHex": "ccdd",
		"hostHeader": "front.example.com",
		"browserProfile": "safari18",
		"echEnabled": true,
		"mtuHint": 1450,
		"h3Decoy": true,
		"backgroundChaff": true,
		"camouflage": {"baseUrl": "https://cdn.example.com"}
	}`
	nodes := ParseRawLinks(raw, "sub5")
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	n := nodes[0]
	if n.VsmHostHeader != "front.example.com" {
		t.Errorf("client.json: VsmHostHeader = %q", n.VsmHostHeader)
	}
	if n.VsmBrowserProfile != "safari18" {
		t.Errorf("client.json: VsmBrowserProfile = %q, want safari18", n.VsmBrowserProfile)
	}
	if !n.VsmECHEnabled || !n.VsmH3Decoy || !n.VsmBackgroundChaff {
		t.Errorf("client.json: v5 bools = ech:%v h3:%v chaff:%v, want all true",
			n.VsmECHEnabled, n.VsmH3Decoy, n.VsmBackgroundChaff)
	}
	if n.VsmMTUHint != 1450 {
		t.Errorf("client.json: VsmMTUHint = %d, want 1450", n.VsmMTUHint)
	}
}

// TestVsmV5CanonicalURIRoundTrip — v5-параметры выживают в каноническом URI.
func TestVsmV5CanonicalURIRoundTrip(t *testing.T) {
	uri := "vsm://pskhex@edge.example.com:443?baseUrl=https://cdn.example.com&pub=serverpubhex" +
		"&host=front.example.com&fp=random&ech=1&mtu=1300&h3=1&chaff=1#RT5"
	nodes := ParseRawLinks(uri, "sub5")
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	n := nodes[0]
	n.RawURI = "" // заставляем NodeToURI строить канонический URI
	canon := NodeToURI(n)
	for _, want := range []string{"host=front.example.com", "fp=random", "ech=1", "mtu=1300", "h3=1", "chaff=1"} {
		if !strings.Contains(canon, want) {
			t.Errorf("canonical URI missing %q: %s", want, canon)
		}
	}
	// Канонический URI снова парсится с теми же v5-полями.
	again := ParseRawLinks(canon, "sub5")
	if len(again) != 1 {
		t.Fatalf("reparse: expected 1 node, got %d", len(again))
	}
	r := again[0]
	if r.VsmHostHeader != "front.example.com" || r.VsmBrowserProfile != "random" ||
		!r.VsmECHEnabled || r.VsmMTUHint != 1300 || !r.VsmH3Decoy || !r.VsmBackgroundChaff {
		t.Errorf("reparse v5 fields mismatch: host=%q fp=%q ech=%v mtu=%d h3=%v chaff=%v",
			r.VsmHostHeader, r.VsmBrowserProfile, r.VsmECHEnabled, r.VsmMTUHint, r.VsmH3Decoy, r.VsmBackgroundChaff)
	}
}

// TestBuildVsmClientConfigV5 — v5-параметры доезжают до конфига ядра
// (rutwisvpn.ClientConfig + camouflage.Config), имена полей сверены с ядром.
func TestBuildVsmClientConfigV5(t *testing.T) {
	node := &ServerNode{
		Protocol:           "vsm",
		Server:             "cdn.example.com",
		Port:               443,
		PublicKey:          "serverpubhex",
		Password:           "pskhex",
		VsmBaseURL:         "https://cdn.example.com",
		VsmHostHeader:      "front.example.com",
		VsmBrowserProfile:  "firefox135",
		VsmECHEnabled:      true,
		VsmMTUHint:         1400,
		VsmH3Decoy:         true,
		VsmBackgroundChaff: true,
	}
	cfg, err := BuildVsmClientConfig(node, AppSettings{})
	if err != nil {
		t.Fatalf("BuildVsmClientConfig: %v", err)
	}
	if cfg.HostHeader != "front.example.com" {
		t.Errorf("cfg.HostHeader = %q", cfg.HostHeader)
	}
	if cfg.BrowserProfile != "firefox135" {
		t.Errorf("cfg.BrowserProfile = %q, want firefox135", cfg.BrowserProfile)
	}
	if cfg.MtuHint != 1400 {
		t.Errorf("cfg.MtuHint = %d, want 1400", cfg.MtuHint)
	}
	if !cfg.H3Decoy || !cfg.BackgroundChaff {
		t.Errorf("cfg.H3Decoy/BackgroundChaff = %v/%v, want true/true", cfg.H3Decoy, cfg.BackgroundChaff)
	}
	// ECH живёт в Camouflage (в ClientConfig поля ECHEnabled нет — сверено с ядром).
	if !cfg.Camouflage.ECHEnabled {
		t.Error("cfg.Camouflage.ECHEnabled = false, want true")
	}
	if cfg.Camouflage.BrowserProfile != "firefox135" || cfg.Camouflage.HostHeader != "front.example.com" {
		t.Errorf("Camouflage v5 fields mismatch: fp=%q host=%q", cfg.Camouflage.BrowserProfile, cfg.Camouflage.HostHeader)
	}
	// Сериализация содержит имена полей ядра vsm-vpn-core @ 4159baa.
	b, _ := json.Marshal(cfg)
	for _, want := range []string{`"hostHeader"`, `"browserProfile"`, `"mtuHint"`, `"h3Decoy"`, `"backgroundChaff"`, `"echEnabled"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("serialized config missing core field %s: %s", want, b)
		}
	}
}

// TestBuildVsmClientConfigV5Defaults — v4-узел даёт нейтральный v5-конфиг.
func TestBuildVsmClientConfigV5Defaults(t *testing.T) {
	node := &ServerNode{
		Protocol:   "vsm",
		Server:     "cdn.example.com",
		Port:       443,
		PublicKey:  "serverpubhex",
		Password:   "pskhex",
		VsmBaseURL: "https://cdn.example.com",
	}
	cfg, err := BuildVsmClientConfig(node, AppSettings{})
	if err != nil {
		t.Fatalf("BuildVsmClientConfig: %v", err)
	}
	if cfg.HostHeader != "" || cfg.BrowserProfile != "" || cfg.MtuHint != 0 ||
		cfg.H3Decoy || cfg.BackgroundChaff || cfg.Camouflage.ECHEnabled {
		t.Errorf("v5 defaults not neutral in client config: %+v", cfg)
	}
}
