package shermecore

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Тесты CDN-бенчмарка: мок HTTP-серверы, ранжирование по RTT,
// ok=false на 5xx и на недоступность, параллельность.

func TestBenchmarkCDNURLsRanking(t *testing.T) {
	// Быстрый сервер отвечает сразу, медленный — с задержкой.
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer fast.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(120 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer slow.Close()

	res := benchmarkCDNURLs([]string{slow.URL, fast.URL})
	if len(res) != 2 {
		t.Fatalf("ожидалось 2 результата, получено %d", len(res))
	}
	if res[0].URL != fast.URL {
		t.Fatalf("ранжирование сломано: первый должен быть быстрый %s, получен %s", fast.URL, res[0].URL)
	}
	if !res[0].OK || !res[1].OK {
		t.Fatalf("оба сервера живые, ok должен быть true: %+v", res)
	}
	if res[0].RTTMs > res[1].RTTMs {
		t.Fatalf("RTT быстрого (%dms) должен быть меньше медленного (%dms)", res[0].RTTMs, res[1].RTTMs)
	}
}

func TestBenchmarkCDN5xxNotOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	res := benchmarkCDNURLs([]string{srv.URL})
	if len(res) != 1 {
		t.Fatalf("ожидался 1 результат, получено %d", len(res))
	}
	if res[0].OK {
		t.Fatalf("5xx должен давать ok=false: %+v", res[0])
	}
	if res[0].Status != http.StatusBadGateway {
		t.Fatalf("ожидался статус 502, получен %d", res[0].Status)
	}
	// Мёртвый (5xx) сервер должен ранжироваться после живого.
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer live.Close()
	res = benchmarkCDNURLs([]string{srv.URL, live.URL})
	if res[0].URL != live.URL {
		t.Fatalf("живой сервер должен быть первым: %+v", res)
	}
}

func TestBenchmarkCDNUnreachable(t *testing.T) {
	// Закрытый порт — соединение отклоняется мгновенно (не ждём 4с).
	res := benchmarkCDNURLs([]string{"http://127.0.0.1:1/"})
	if len(res) != 1 {
		t.Fatalf("ожидался 1 результат, получено %d", len(res))
	}
	if res[0].OK {
		t.Fatalf("недоступный CDN должен давать ok=false: %+v", res[0])
	}
	if res[0].RTTMs != -1 {
		t.Fatalf("недоступный CDN должен давать rttMs=-1, получен %d", res[0].RTTMs)
	}
	if res[0].Status != 0 {
		t.Fatalf("недоступный CDN должен давать status=0, получен %d", res[0].Status)
	}
}

func TestBenchmarkCDNTimeoutBudget(t *testing.T) {
	// Сервер висит дольше таймаута: общий бюджет проверки не должен
	// превышать cdnBenchTimeout с разумным допуском.
	hanging := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(30 * time.Second):
		}
	}))
	defer hanging.Close()

	start := time.Now()
	res := benchmarkCDNURLs([]string{hanging.URL})
	elapsed := time.Since(start)

	if res[0].OK {
		t.Fatalf("зависший сервер должен давать ok=false: %+v", res[0])
	}
	if elapsed > cdnBenchTimeout+1500*time.Millisecond {
		t.Fatalf("бюджет превышен: %v > %v", elapsed, cdnBenchTimeout+1500*time.Millisecond)
	}
}

func TestCollectVsmCDNURLs(t *testing.T) {
	node := &ServerNode{
		VsmBaseURL:      "https://cdn1.example.com/",
		VsmFallbackCDNs: " https://cdn2.example.com , https://cdn1.example.com , , garbage ",
	}
	urls := collectVsmCDNURLs(node)
	// Базовый URL с завершающим "/" и без него — разные строки, дедупликация
	// по точному совпадению; "garbage" (не http) отбрасывается.
	if len(urls) != 3 {
		t.Fatalf("ожидалось 3 URL (2 уникальных + базовый с /), получено %d: %v", len(urls), urls)
	}
	if urls[0] != "https://cdn1.example.com/" {
		t.Fatalf("базовый URL должен быть первым: %v", urls)
	}
}

func TestApplyFastestCDNReorders(t *testing.T) {
	// Медленный базовый CDN + быстрый fallback: после ApplyFastestCDN
	// быстрый становится базовым.
	slowCalled := make(chan struct{}, 1)
	fastCalled := make(chan struct{}, 1)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case slowCalled <- struct{}{}:
		default:
		}
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer slow.Close()
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case fastCalled <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer fast.Close()

	globalApp.mu.Lock()
	globalApp.stateFile = "" // не писать state.json в тестовом окружении
	node := &ServerNode{
		ID:              "cdn-test-node",
		Name:            "CDN Test",
		Protocol:        "vsm",
		Server:          "edge.example.com",
		Port:            443,
		VsmBaseURL:      slow.URL,
		VsmFallbackCDNs: fast.URL,
	}
	globalApp.state.Servers = []*ServerNode{node}
	globalApp.mu.Unlock()

	if _, err := ApplyFastestCDN("cdn-test-node"); err != nil {
		t.Fatalf("ApplyFastestCDN вернул ошибку: %v", err)
	}

	globalApp.mu.Lock()
	got := node.VsmBaseURL
	fallbacks := node.VsmFallbackCDNs
	globalApp.state.Servers = nil
	globalApp.mu.Unlock()

	if got != fast.URL {
		t.Fatalf("быстрый CDN должен стать базовым: %s, ожидался %s", got, fast.URL)
	}
	if fallbacks != slow.URL {
		t.Fatalf("медленный CDN должен стать fallback: %s, ожидался %s", fallbacks, slow.URL)
	}
}

func TestApplyFastestCDNNoLiveServers(t *testing.T) {
	globalApp.mu.Lock()
	globalApp.stateFile = ""
	node := &ServerNode{
		ID:         "cdn-dead-node",
		Protocol:   "vsm",
		Server:     "edge.example.com",
		Port:       443,
		VsmBaseURL: "http://127.0.0.1:1/",
	}
	globalApp.state.Servers = []*ServerNode{node}
	globalApp.mu.Unlock()

	_, err := ApplyFastestCDN("cdn-dead-node")
	if err == nil {
		t.Fatalf("ожидалась ошибка при отсутствии живых CDN")
	}

	globalApp.mu.Lock()
	globalApp.state.Servers = nil
	globalApp.mu.Unlock()
}

func TestBenchmarkVsmCDNsNonVsmNode(t *testing.T) {
	globalApp.mu.Lock()
	globalApp.stateFile = ""
	node := &ServerNode{ID: "plain-vless", Protocol: "vless", Server: "1.2.3.4", Port: 443}
	globalApp.state.Servers = []*ServerNode{node}
	globalApp.mu.Unlock()

	if _, err := BenchmarkVsmCDNs("plain-vless"); err == nil {
		t.Fatalf("для не-VSM узла ожидалась ошибка")
	}

	globalApp.mu.Lock()
	globalApp.state.Servers = nil
	globalApp.mu.Unlock()
}
