package shermecore

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// CDN-бенчмарк: параллельные HEAD-запросы к базовым URL камуфляжа VSM-узла
// с таймаутом 4с. Результат — ранжированный список CDN по RTT.

const (
	cdnBenchTimeout = 4 * time.Second
	cdnBenchMethod  = http.MethodHead
)

// CDNBenchResult — результат проверки одного CDN-эндпоинта.
type CDNBenchResult struct {
	URL    string `json:"url"`
	RTTMs  int64  `json:"rttMs"` // -1 = недоступен (таймаут/ошибка)
	OK     bool   `json:"ok"`
	Status int    `json:"status"`
}

// BenchmarkVsmCDNs замеряет RTT всех CDN узла (базовый URL + резервные из
// vsmFallbackCdns) параллельными HEAD-запросами. ok=false на 5xx и на
// недоступности; сортировка — живые по возрастанию RTT, мёртвые в конце.
func BenchmarkVsmCDNs(nodeID string) (string, error) {
	globalApp.mu.Lock()
	var target *ServerNode
	for _, s := range globalApp.state.Servers {
		if s.ID == nodeID {
			target = s
			break
		}
	}
	globalApp.mu.Unlock()

	if target == nil {
		return "", fmt.Errorf("узел не найден: %s", nodeID)
	}
	if !needsVsmBackend(target) {
		return "", fmt.Errorf("узел %s не является VSM — CDN-тест неприменим", target.Name)
	}

	results := benchmarkCDNURLs(collectVsmCDNURLs(target))
	b, err := json.Marshal(results)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// collectVsmCDNURLs собирает уникальные CDN-URL узла: базовый камуфляж + fallback-CDN.
func collectVsmCDNURLs(node *ServerNode) []string {
	seen := map[string]bool{}
	var out []string
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" || !strings.HasPrefix(u, "http") || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	add(node.VsmBaseURL)
	for _, u := range strings.Split(node.VsmFallbackCDNs, ",") {
		add(u)
	}
	return out
}

// benchmarkCDNURLs — чистая параллельная проверка списка URL (используется и в тестах).
func benchmarkCDNURLs(urls []string) []CDNBenchResult {
	results := make([]CDNBenchResult, len(urls))
	var wg sync.WaitGroup
	client := &http.Client{
		Timeout: cdnBenchTimeout,
		Transport: &http.Transport{
			DisableKeepAlives: true,
		},
	}
	for i, u := range urls {
		wg.Add(1)
		go func(idx int, url string) {
			defer wg.Done()
			results[idx] = probeCDN(client, url)
		}(i, u)
	}
	wg.Wait()
	sortCDNResults(results)
	return results
}

// probeCDN выполняет один HEAD-запрос и классифицирует ответ.
func probeCDN(client *http.Client, url string) CDNBenchResult {
	ctx, cancel := context.WithTimeout(context.Background(), cdnBenchTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, cdnBenchMethod, url, nil)
	if err != nil {
		return CDNBenchResult{URL: url, RTTMs: -1, OK: false}
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return CDNBenchResult{URL: url, RTTMs: -1, OK: false}
	}
	rtt := time.Since(start).Milliseconds()
	_ = resp.Body.Close()
	// 5xx — CDN технически отвечает, но не живой: ok=false.
	ok := resp.StatusCode < 500
	return CDNBenchResult{URL: url, RTTMs: rtt, OK: ok, Status: resp.StatusCode}
}

// sortCDNResults: живые первыми по возрастанию RTT, затем мёртвые (5xx, потом недоступные).
func sortCDNResults(rs []CDNBenchResult) {
	sort.SliceStable(rs, func(i, j int) bool {
		a, b := rs[i], rs[j]
		switch {
		case a.OK != b.OK:
			return a.OK
		case a.OK && a.RTTMs != b.RTTMs:
			return a.RTTMs < b.RTTMs
		case !a.OK && a.Status != b.Status:
			// 5xx-ответы (Status != 0) лучше полной недоступности (0)
			return a.Status != 0 && b.Status == 0
		default:
			return false
		}
	})
}

// ApplyFastestCDN переставляет резервные CDN узла так, чтобы самый быстрый
// из бенчмарка стал базовым (VsmBaseURL), остальные — fallback по порядку.
// Возвращает обновлённый список серверов.
func ApplyFastestCDN(nodeID string) (string, error) {
	globalApp.mu.Lock()
	var target *ServerNode
	for _, s := range globalApp.state.Servers {
		if s.ID == nodeID {
			target = s
			break
		}
	}
	globalApp.mu.Unlock()

	if target == nil {
		return "", fmt.Errorf("узел не найден: %s", nodeID)
	}
	if !needsVsmBackend(target) {
		return "", fmt.Errorf("узел %s не является VSM — CDN-тест неприменим", target.Name)
	}

	results := benchmarkCDNURLs(collectVsmCDNURLs(target))
	var live []string
	for _, r := range results {
		if r.OK {
			live = append(live, r.URL)
		}
	}
	if len(live) == 0 {
		return "", fmt.Errorf("ни один CDN узла %s не отвечает", target.Name)
	}

	globalApp.mu.Lock()
	// Узел мог быть удалён/заменён, пока шёл бенчмарк — ищем заново под блокировкой.
	var locked *ServerNode
	for _, s := range globalApp.state.Servers {
		if s.ID == nodeID {
			locked = s
			break
		}
	}
	if locked == nil {
		globalApp.mu.Unlock()
		return "", fmt.Errorf("узел не найден: %s", nodeID)
	}
	locked.VsmBaseURL = live[0]
	locked.VsmFallbackCDNs = strings.Join(live[1:], ",")
	globalApp.saveStateLocked()
	servers := append([]*ServerNode{}, globalApp.state.Servers...)
	globalApp.mu.Unlock()

	globalApp.emitLog(fmt.Sprintf("[CDN] Быстрый CDN для %s: %s (%d мс)", locked.Name, live[0], results[0].RTTMs))
	globalApp.emitEvent("vpn:nodes_updated", servers)
	b, err := json.Marshal(servers)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
