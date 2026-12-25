package shermecore

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"time"
)

// Smart Failover: при падении активного узла (или всех его CDN) —
// автопереключение на следующий живой узел той же подписки с минимальным пингом.
// Выбор узла — чистая функция (тестируется без сети); сам фейловер —
// фоновый монитор с бюджетом < 3с на переключение.

const (
	// failoverProbeInterval — период фоновой проверки живости активного узла.
	failoverProbeInterval = 10 * time.Second
	// failoverProbeTimeout — бюджет одной проверки живости.
	failoverProbeTimeout = 2 * time.Second
	// failoverConsecutiveFails — сколько проверок подряд считаем узел упавшим
	// (защита от одиночного сетевого всплеска).
	failoverConsecutiveFails = 2
)

// FailoverState — публичный статус фейловера для UI.
type FailoverState struct {
	Enabled      bool   `json:"enabled"`
	Monitoring   bool   `json:"monitoring"`
	LastFailover string `json:"lastFailover,omitempty"` // ID узла, на который переключились
	LastReason   string `json:"lastReason,omitempty"`
	LastSwitchAt string `json:"lastSwitchAt,omitempty"`
	FailedProbes int    `json:"failedProbes"`
	ActiveID     string `json:"activeId"`
}

// pickFailoverCandidate — чистая функция выбора следующего живого узла.
// Исключает текущий узел и уже проверенные кандидаты; среди живых выбирает
// узел с минимальным положительным пингом. Возвращает nil, если живых нет.
func pickFailoverCandidate(servers []*ServerNode, excludeIDs map[string]bool) *ServerNode {
	var best *ServerNode
	for _, s := range servers {
		if s == nil || excludeIDs[s.ID] {
			continue
		}
		if s.Ping <= 0 {
			continue // мёртвый или ещё не пинговался
		}
		if best == nil || s.Ping < best.Ping {
			best = s
		}
	}
	return best
}

// failoverExcludeSet — множество узлов, которые уже не подходят (упавший
// активный + кандидаты, отвергнутые проверкой живости в этой сессии).
func failoverExcludeSet(activeID string, rejected []string) map[string]bool {
	set := map[string]bool{"": true}
	if activeID != "" {
		set[activeID] = true
	}
	for _, id := range rejected {
		set[id] = true
	}
	return set
}

// startFailoverMonitor запускает фоновый монитор живости активного узла.
// Один монитор на процесс; повторный вызов — no-op.
func (m *MobileApp) startFailoverMonitor() {
	m.mu.Lock()
	if m.failoverRunning {
		m.mu.Unlock()
		return
	}
	m.failoverRunning = true
	m.mu.Unlock()

	go func() {
		for {
			time.Sleep(failoverProbeInterval)
			m.failoverTick()
		}
	}()
}

// failoverTick — одна итерация монитора: проверка активного узла и,
// при устойчивом падении, переключение на живого кандидата.
func (m *MobileApp) failoverTick() {
	m.mu.Lock()
	if !m.state.Settings.FailoverEnabled || !IsRunning() || m.activeID == "" {
		m.failFails = 0
		m.mu.Unlock()
		return
	}
	var active *ServerNode
	for _, s := range m.state.Servers {
		if s.ID == m.activeID {
			active = s
			break
		}
	}
	m.mu.Unlock()
	if active == nil {
		return
	}

	if failoverNodeAlive(active) {
		m.mu.Lock()
		m.failFails = 0
		m.mu.Unlock()
		return
	}

	m.mu.Lock()
	m.failFails++
	fails := m.failFails
	m.mu.Unlock()
	if fails < failoverConsecutiveFails {
		return
	}

	m.emitLog(fmt.Sprintf("[FAILOVER] Узел %s недоступен (%d проверок подряд) — ищем замену", active.Name, fails))
	m.performFailover(active.ID, "активный узел недоступен")
}

// failoverNodeAlive — проверка живости узла через TCP-пинг (быстрый, без поднятия туннеля).
func failoverNodeAlive(node *ServerNode) bool {
	host := node.Server
	if host == "" {
		return false
	}
	if ip := net.ParseIP(strings.TrimSpace(node.ResolvedIP)); ip != nil {
		host = node.ResolvedIP
	}
	conn, err := net.DialTimeout("tcp4", net.JoinHostPort(host, fmt.Sprintf("%d", node.Port)), failoverProbeTimeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// performFailover ищет живого кандидата (с проверкой TCP-живости и бюджетом
// < 3с) и переключает туннель на него. rejectIDs — кандидаты, отвергнутые
// проверкой живости; при рекурсивном поиске список пополняется.
func (m *MobileApp) performFailover(failedID string, reason string) {
	m.mu.Lock()
	servers := append([]*ServerNode{}, m.state.Servers...)
	rejected := append([]string{}, m.failoverRejected...)
	m.mu.Unlock()

	deadline := time.Now().Add(3 * time.Second)
	candidate := pickFailoverCandidate(servers, failoverExcludeSet(failedID, rejected))
	for candidate != nil && time.Now().Before(deadline) {
		if failoverNodeAlive(candidate) {
			m.switchToNode(candidate.ID, failedID, reason)
			return
		}
		rejected = append(rejected, candidate.ID)
		candidate = pickFailoverCandidate(servers, failoverExcludeSet(failedID, rejected))
	}

	m.emitLog("[FAILOVER] Живых узлов замены не найдено — остаёмся на текущем (переподключение)")
	// Все CDN/узлы мертвы: сбрасываем счётчик, чтобы монитор повторил попытку позже.
	m.mu.Lock()
	m.failFails = 0
	m.failoverRejected = nil
	m.mu.Unlock()
}

// switchToNode переключает туннель на нового узла и рассылают статус фейловера.
func (m *MobileApp) switchToNode(newID, failedID, reason string) {
	_, err := StartActiveNode(newID, m.nativeLibDir, m.platform)
	if err != nil {
		m.emitError(fmt.Sprintf("[FAILOVER] Не удалось переключиться на %s: %v", newID, err))
		m.mu.Lock()
		m.failoverRejected = append(m.failoverRejected, newID)
		m.failFails = 0
		m.mu.Unlock()
		m.performFailover(failedID, reason)
		return
	}

	now := time.Now().Format("02.01 15:04:05")
	m.mu.Lock()
	m.failFails = 0
	m.failoverRejected = nil
	m.failoverState = &FailoverState{
		Enabled:      m.state.Settings.FailoverEnabled,
		Monitoring:   true,
		LastFailover: newID,
		LastReason:   reason,
		LastSwitchAt: now,
	}
	st := m.getStatusLocked()
	m.mu.Unlock()

	m.emitLog(fmt.Sprintf("[FAILOVER] Переключение: %s -> %s (%s)", failedID, newID, reason))
	m.emitEvent("vpn:failover", m.failoverState)
	m.emitEvent("vpn:status", st)
}

// GetFailoverStatus — API для UI: текущий статус фейловера.
func GetFailoverStatus() string {
	globalApp.mu.Lock()
	defer globalApp.mu.Unlock()
	st := globalApp.failoverState
	if st == nil {
		st = &FailoverState{
			Enabled:    globalApp.state.Settings.FailoverEnabled,
			Monitoring: false,
			ActiveID:   globalApp.activeID,
		}
	} else {
		st.Enabled = globalApp.state.Settings.FailoverEnabled
		st.ActiveID = globalApp.activeID
	}
	b, err := json.Marshal(st)
	if err != nil {
		return "{}"
	}
	return string(b)
}
