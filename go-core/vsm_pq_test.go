package shermecore

import (
	"crypto/mlkem"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// validTestPQKey генерирует валидный ML-KEM-768 публичный ключ в base64url —
// тот же формат, что у &pq= в vsm:// URI.
func validTestPQKey(t *testing.T) string {
	t.Helper()
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		t.Fatalf("GenerateKey768: %v", err)
	}
	ek := dk.EncapsulationKey()
	return base64.RawURLEncoding.EncodeToString(ek.Bytes())
}

func TestParseVsmURIPQShaperPreset(t *testing.T) {
	pq := validTestPQKey(t)
	uri := "vsm://pskhex@cdn.example.com:443?baseUrl=https://cdn.example.com&pub=serverpubhex&pq=" + pq + "&shaper=stealth&preset=/etc/vsm/preset.json#TestNode"

	nodes := ParseRawLinks(uri, "sub1")
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	n := nodes[0]
	if n.Protocol != "vsm" {
		t.Fatalf("protocol = %q, want vsm", n.Protocol)
	}
	if n.VsmPQPublicKey != pq {
		t.Errorf("VsmPQPublicKey mismatch: got len %d, want len %d", len(n.VsmPQPublicKey), len(pq))
	}
	if n.VsmShaperProfile != "stealth" {
		t.Errorf("VsmShaperProfile = %q, want stealth", n.VsmShaperProfile)
	}
	if n.VsmCamouflagePresetFile != "/etc/vsm/preset.json" {
		t.Errorf("VsmCamouflagePresetFile = %q", n.VsmCamouflagePresetFile)
	}
}

func TestParseVsmURIShaperAliases(t *testing.T) {
	cases := []struct {
		param, want string
	}{
		{"shaper=off", "off"},
		{"shaperProfile=STEALTH", "stealth"},
		{"shaper_profile=balanced", "balanced"},
		{"shaper=unknown-profile", "balanced"}, // неизвестный -> фоллбэк balanced
		{"", ""},                               // не задан -> пусто
	}
	for _, c := range cases {
		uri := "vsm://pskhex@cdn.example.com:443?pub=serverpubhex&baseUrl=https://cdn.example.com"
		if c.param != "" {
			uri += "&" + c.param
		}
		nodes := ParseRawLinks(uri, "sub1")
		if len(nodes) != 1 {
			t.Fatalf("%q: expected 1 node, got %d", c.param, len(nodes))
		}
		if got := nodes[0].VsmShaperProfile; got != c.want {
			t.Errorf("%q: VsmShaperProfile = %q, want %q", c.param, got, c.want)
		}
	}
}

func TestParseVsmURIBrokenPQKeyFallsBackToClassic(t *testing.T) {
	// Битый base64 в &pq= — ключ отбрасывается, узел остаётся рабочим
	// (классический X25519 handshake).
	for _, bad := range []string{"!!!not-base64!!!", "tooshort", "aGVsbG8="} {
		uri := "vsm://pskhex@cdn.example.com:443?pub=serverpubhex&baseUrl=https://cdn.example.com&pq=" + bad + "&shaper=off"
		nodes := ParseRawLinks(uri, "sub1")
		if len(nodes) != 1 {
			t.Fatalf("pq=%q: expected 1 node, got %d", bad, len(nodes))
		}
		if got := nodes[0].VsmPQPublicKey; got != "" {
			t.Errorf("pq=%q: VsmPQPublicKey = %q, want empty", bad, got)
		}
	}
}

func TestParseVsmURIMissingPreset(t *testing.T) {
	uri := "vsm://pskhex@cdn.example.com:443?pub=serverpubhex&baseUrl=https://cdn.example.com"
	nodes := ParseRawLinks(uri, "sub1")
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	if got := nodes[0].VsmCamouflagePresetFile; got != "" {
		t.Errorf("VsmCamouflagePresetFile = %q, want empty", got)
	}
}

func TestParseVsmClientJSONPQShaperPreset(t *testing.T) {
	pq := validTestPQKey(t)
	raw := `{
		"name": "JSON Node",
		"serverPubHex": "aabb",
		"userPskHex": "ccdd",
		"pqPublicKey": "` + pq + `",
		"shaperProfile": "off",
		"poolSize": 4,
		"rotationMinutes": 20,
		"camouflage": {
			"baseUrl": "https://cdn.example.com",
			"edgeIp": "203.0.113.10",
			"presetFile": "/etc/vsm/alt-preset.json"
		}
	}`
	nodes := ParseRawLinks(raw, "sub2")
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	n := nodes[0]
	if n.VsmPQPublicKey != pq {
		t.Error("client.json: VsmPQPublicKey mismatch")
	}
	if n.VsmShaperProfile != "off" {
		t.Errorf("client.json: VsmShaperProfile = %q, want off", n.VsmShaperProfile)
	}
	if n.VsmCamouflagePresetFile != "/etc/vsm/alt-preset.json" {
		t.Errorf("client.json: VsmCamouflagePresetFile = %q", n.VsmCamouflagePresetFile)
	}
}

func TestParseVsmClientJSONUnknownShaperAndNoPreset(t *testing.T) {
	raw := `{"serverPubHex":"aabb","userPskHex":"ccdd","shaperProfile":"turbo","camouflage":{"baseUrl":"https://cdn.example.com"}}`
	nodes := ParseRawLinks(raw, "sub2")
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	n := nodes[0]
	if n.VsmShaperProfile != "balanced" {
		t.Errorf("client.json: unknown shaper = %q, want balanced", n.VsmShaperProfile)
	}
	if n.VsmCamouflagePresetFile != "" {
		t.Errorf("client.json: missing preset = %q, want empty", n.VsmCamouflagePresetFile)
	}
	if n.VsmPQPublicKey != "" {
		t.Errorf("client.json: missing pq = %q, want empty", n.VsmPQPublicKey)
	}
}

func TestVsmCanonicalURIRoundTrip(t *testing.T) {
	pq := validTestPQKey(t)
	uri := "vsm://pskhex@cdn.example.com:443?baseUrl=https://cdn.example.com&pub=serverpubhex&pq=" + pq + "&shaper=stealth&preset=/etc/vsm/preset.json#RT"
	nodes := ParseRawLinks(uri, "sub3")
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	n := nodes[0]
	n.RawURI = "" // заставляем NodeToURI строить канонический URI
	canon := NodeToURI(n)
	if !strings.Contains(canon, "pq="+pq) {
		t.Errorf("canonical URI missing pq: %s", canon)
	}
	if !strings.Contains(canon, "shaper=stealth") {
		t.Errorf("canonical URI missing shaper: %s", canon)
	}
	if !strings.Contains(canon, "preset=") {
		t.Errorf("canonical URI missing preset: %s", canon)
	}
	// Канонический URI снова парсится с теми же полями.
	again := ParseRawLinks(canon, "sub3")
	if len(again) != 1 {
		t.Fatalf("reparse: expected 1 node, got %d", len(again))
	}
	if again[0].VsmShaperProfile != "stealth" || again[0].VsmPQPublicKey != pq ||
		again[0].VsmCamouflagePresetFile != "/etc/vsm/preset.json" {
		t.Errorf("reparse fields mismatch: %+v", again[0])
	}
}

func TestBuildVsmClientConfigPropagatesPQAndShaper(t *testing.T) {
	pq := validTestPQKey(t)
	node := &ServerNode{
		Protocol:                "vsm",
		Server:                  "cdn.example.com",
		Port:                    443,
		PublicKey:               "serverpubhex",
		Password:                "pskhex",
		VsmBaseURL:              "https://cdn.example.com",
		VsmPQPublicKey:          pq,
		VsmShaperProfile:        "stealth",
		VsmCamouflagePresetFile: "/etc/vsm/preset.json",
	}
	cfg, err := BuildVsmClientConfig(node, AppSettings{})
	if err != nil {
		t.Fatalf("BuildVsmClientConfig: %v", err)
	}
	if cfg.PQPublicKey != pq {
		t.Error("cfg.PQPublicKey not propagated")
	}
	if cfg.ShaperProfile != "stealth" {
		t.Errorf("cfg.ShaperProfile = %q, want stealth", cfg.ShaperProfile)
	}
	b, _ := json.Marshal(cfg)
	if !strings.Contains(string(b), `"pqPublicKey"`) || !strings.Contains(string(b), `"shaperProfile":"stealth"`) {
		t.Errorf("serialized config missing vsm-core field names: %s", b)
	}
}
