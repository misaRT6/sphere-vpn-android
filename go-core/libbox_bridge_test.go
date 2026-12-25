package shermecore

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// mockPlatform — мок MobilePlatform со счётчиками вызовов: чистая Go-логика,
// без Android-зависимостей.
type mockPlatform struct {
	mu            sync.Mutex
	ownerByTuple  map[string]string
	uidByTuple    map[string]int32
	pkgsByUID     map[int32]string
	unifiedCalls  atomic.Int64
	legacyCalls   atomic.Int64
	pkgCalls      atomic.Int64
	legacyEnabled bool // false => legacy FindConnectionOwnerUid возвращает ошибку
}

func newMockPlatform() *mockPlatform {
	return &mockPlatform{
		ownerByTuple: map[string]string{},
		uidByTuple:   map[string]int32{},
		pkgsByUID:    map[int32]string{},
	}
}

func tupleKey(proto int32, sAddr string, sPort int32, dAddr string, dPort int32) string {
	return fmt.Sprintf("%d|%s|%d|%s|%d", proto, sAddr, sPort, dAddr, dPort)
}

func (m *mockPlatform) OpenTun(mtu int32, ipv4Addr, dnsServer, excludeCIDRs string) (int32, error) {
	return 0, fmt.Errorf("not implemented in mock")
}

func (m *mockPlatform) ProtectFd(fd int32) error { return nil }

func (m *mockPlatform) FindConnectionOwner(ipProtocol int32, sourceAddr string, sourcePort int32, destAddr string, destPort int32) string {
	m.unifiedCalls.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ownerByTuple[tupleKey(ipProtocol, sourceAddr, sourcePort, destAddr, destPort)]
}

func (m *mockPlatform) FindConnectionOwnerUid(ipProtocol int32, sourceAddress string, sourcePort int32, destinationAddress string, destinationPort int32) (int32, error) {
	m.legacyCalls.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.legacyEnabled {
		return -1, fmt.Errorf("legacy path disabled in mock")
	}
	return m.uidByTuple[tupleKey(ipProtocol, sourceAddress, sourcePort, destinationAddress, destinationPort)], nil
}

func (m *mockPlatform) PackageNamesByUid(uid int32) string {
	m.pkgCalls.Add(1)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pkgsByUID[uid]
}

func (m *mockPlatform) OnLog(line string) {}

func (m *mockPlatform) OnServiceStop() {}

// compile-time: мок обязан удовлетворять полному интерфейсу MobilePlatform.
var _ MobilePlatform = (*mockPlatform)(nil)

func TestParseOwnerString(t *testing.T) {
	cases := []struct {
		in       string
		wantUID  int32
		wantPkgs string
		wantOK   bool
	}{
		{"10045:com.android.chrome", 10045, "com.android.chrome", true},
		{"10045", 10045, "", true},                        // uid без имени пакета
		{"10045:", 10045, "", true},                       // uid с пустым именем
		{"10045:com.a:com.b", 10045, "com.a:com.b", true}, // shared uid
		{"", 0, "", false},
		{"garbage", 0, "", false},
		{"-5:pkg", 0, "", false},
	}
	for _, c := range cases {
		info, ok := parseOwnerString(c.in)
		if ok != c.wantOK {
			t.Errorf("parseOwnerString(%q): ok = %v, want %v", c.in, ok, c.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if info.UID != c.wantUID {
			t.Errorf("parseOwnerString(%q): uid = %d, want %d", c.in, info.UID, c.wantUID)
		}
		if got := strings.Join(info.Packages, ","); got != c.wantPkgs {
			t.Errorf("parseOwnerString(%q): pkgs = %q, want %q", c.in, got, c.wantPkgs)
		}
	}
}

func TestFindConnectionOwnerUnifiedPath(t *testing.T) {
	m := newMockPlatform()
	m.ownerByTuple[tupleKey(6, "10.0.0.2", 44444, "142.250.74.238", 443)] = "10045:com.android.chrome"
	b := newLibboxBridge(m)

	owner, err := b.FindConnectionOwner(6, "10.0.0.2", 44444, "142.250.74.238", 443)
	if err != nil {
		t.Fatalf("FindConnectionOwner: %v", err)
	}
	if owner.UserId != 10045 {
		t.Errorf("UserId = %d, want 10045", owner.UserId)
	}
	if owner.ProcessPath != "com.android.chrome" {
		t.Errorf("ProcessPath = %q, want com.android.chrome", owner.ProcessPath)
	}
	if m.unifiedCalls.Load() != 1 || m.legacyCalls.Load() != 0 {
		t.Errorf("unified = %d, legacy = %d; want unified only", m.unifiedCalls.Load(), m.legacyCalls.Load())
	}

	// Повторный вызов того же соединения должен браться из LRU-кэша.
	if _, err := b.FindConnectionOwner(6, "10.0.0.2", 44444, "142.250.74.238", 443); err != nil {
		t.Fatalf("second call: %v", err)
	}
	if m.unifiedCalls.Load() != 1 {
		t.Errorf("unified calls after cache hit = %d, want 1", m.unifiedCalls.Load())
	}
}

func TestFindConnectionOwnerLegacyFallback(t *testing.T) {
	m := newMockPlatform()
	m.legacyEnabled = true
	m.uidByTuple[tupleKey(6, "10.0.0.2", 55555, "1.1.1.1", 443)] = 10077
	m.pkgsByUID[10077] = "org.mozilla.firefox,com.other"
	b := newLibboxBridge(m)

	owner, err := b.FindConnectionOwner(6, "10.0.0.2", 55555, "1.1.1.1", 443)
	if err != nil {
		t.Fatalf("FindConnectionOwner: %v", err)
	}
	if owner.UserId != 10077 {
		t.Errorf("UserId = %d, want 10077", owner.UserId)
	}
	if owner.ProcessPath != "org.mozilla.firefox" {
		t.Errorf("ProcessPath = %q, want first package", owner.ProcessPath)
	}

	// Второй вызов — из кэша: платформа больше не опрашивается.
	if _, err := b.FindConnectionOwner(6, "10.0.0.2", 55555, "1.1.1.1", 443); err != nil {
		t.Fatalf("second call: %v", err)
	}
	if m.legacyCalls.Load() != 1 || m.pkgCalls.Load() != 1 {
		t.Errorf("legacy = %d, pkg = %d; want 1/1 (cache hit)", m.legacyCalls.Load(), m.pkgCalls.Load())
	}
}

func TestFindConnectionOwnerUnknownConnection(t *testing.T) {
	m := newMockPlatform()
	b := newLibboxBridge(m)
	owner, err := b.FindConnectionOwner(6, "10.0.0.2", 12345, "8.8.8.8", 53)
	if err != nil {
		t.Fatalf("FindConnectionOwner: %v", err)
	}
	if owner.UserId != 0 || owner.ProcessPath != "" {
		t.Errorf("expected empty owner, got uid=%d path=%q", owner.UserId, owner.ProcessPath)
	}
}

func TestLRUCacheEviction(t *testing.T) {
	c := newLRUCache(3)
	for i := 0; i < 3; i++ {
		c.Put(fmt.Sprintf("k%d", i), i)
	}
	// Обращаемся к k0 — он становится самым свежим.
	if _, ok := c.Get("k0"); !ok {
		t.Fatal("k0 missing")
	}
	// Добавляем k3 — вытесняется старейший (k1), а не k0.
	c.Put("k3", 3)
	if _, ok := c.Get("k0"); !ok {
		t.Error("k0 evicted, want retained (MRU)")
	}
	if _, ok := c.Get("k1"); ok {
		t.Error("k1 retained, want evicted (LRU)")
	}
	if _, ok := c.Get("k3"); !ok {
		t.Error("k3 missing after insert")
	}

	// Перезапись существующего ключа не вытесняет другие элементы.
	c.Put("k0", 100)
	v, _ := c.Get("k0")
	if n, ok := v.(int); !ok || n != 100 {
		t.Errorf("k0 = %v, want 100", v)
	}
	if _, ok := c.Get("k2"); !ok {
		t.Error("k2 evicted by value overwrite")
	}
}

func TestLRUCacheConcurrency(t *testing.T) {
	// Ёмкость больше числа уникальных ключей: никаких вытеснений, только
	// проверка потокобезопасности одновременных Put/Get.
	c := newLRUCache(64)
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(seed int) {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				key := fmt.Sprintf("k%d", (seed*500+i)%32)
				c.Put(key, i)
				if _, ok := c.Get(key); !ok {
					t.Errorf("key %s lost right after Put", key)
				}
			}
		}(w)
	}
	wg.Wait()
}

func TestOwnerKeyFormat(t *testing.T) {
	if got := ownerKey(6, "10.0.0.2", 443, "1.1.1.1", 8443); got != "6|10.0.0.2|443|1.1.1.1|8443" {
		t.Errorf("ownerKey = %q", got)
	}
}
