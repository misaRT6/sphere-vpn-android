package shermecore

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sagernet/sing-box/experimental/libbox"
)

type RouteHop struct {
	Role        string  `json:"role"`
	IP          string  `json:"ip"`
	Country     string  `json:"country"`
	CountryCode string  `json:"countryCode"`
	City        string  `json:"city"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
}

type TrafficSample struct {
	Up      int64 `json:"up"`
	Down    int64 `json:"down"`
	TotalUp int64 `json:"totalUp"`
	TotalDn int64 `json:"totalDn"`
}

var (
	engineMu    sync.Mutex
	cmdServer   *libbox.CommandServer
	vsmSession  *vsmBridgeSession
	xraySession *xrayBridgeSession
	stopStatsCh chan struct{}
	isRunning   bool
	initDone    bool
)

// InitMobileApp инициализирует libbox, офлайн-базу MaxMind GeoLite2 и шину событий фронтенда.
func InitMobileApp(baseDir string, nativeLibDir string, events EventBridge) error {
	engineMu.Lock()
	if !initDone {
		workDir := filepath.Join(baseDir, "work")
		tmpDir := filepath.Join(baseDir, "tmp")
		_ = os.MkdirAll(workDir, 0755)
		_ = os.MkdirAll(tmpDir, 0755)
		if err := libbox.Setup(&libbox.SetupOptions{
			BasePath:          baseDir,
			WorkingPath:       workDir,
			TempPath:          tmpDir,
			FixAndroidStack:   true,
			LogMaxLines:       500,
			CrashReportSource: "ShermeAndroid",
			AppVersion:        "2.0.0",
			OomKillerEnabled:  false,
			OomKillerDisabled: true,
		}); err != nil {
			engineMu.Unlock()
			return err
		}
		initDone = true
	}
	engineMu.Unlock()

	globalApp.init(baseDir, nativeLibDir, events)
	return nil
}

// StartActiveNode запускает выбранный по ID узел через ShermeVpnService (sing-box libbox + VSM (Video Segment Masking) SDK + libxray.so XHTTP).
func StartActiveNode(nodeID string, nativeLibDir string, platform MobilePlatform) (string, error) {
	globalApp.mu.Lock()
	globalApp.platform = platform
	var target *ServerNode
	if nodeID == "" || nodeID == "auto_best" {
		best := 999999
		for _, s := range globalApp.state.Servers {
			if s.Ping > 0 && s.Ping < best {
				best = s.Ping
				target = s
			}
		}
		if target == nil && len(globalApp.state.Servers) > 0 {
			target = globalApp.state.Servers[0]
		}
	} else {
		for _, s := range globalApp.state.Servers {
			if s.ID == nodeID {
				target = s
				break
			}
		}
	}
	settings := globalApp.state.Settings
	baseDir := globalApp.baseDir
	globalApp.mu.Unlock()

	if target == nil {
		return "", fmt.Errorf("узел не найден — сначала добавьте сервер или подписку")
	}

	if target.ResolvedIP == "" {
		resolveHost := target.Server
		if needsVsmBackend(target) {
			if ip := net.ParseIP(strings.TrimSpace(target.VsmEdgeIP)); ip != nil {
				target.ResolvedIP = ip.String()
				resolveHost = ""
			} else {
				resolveHost = firstNonEmpty(vsmBaseHost(target), target.Server)
			}
		}
		if resolveHost != "" && net.ParseIP(resolveHost) == nil {
			if ip, err := resolveIPv4WithFallback(context.Background(), resolveHost); err == nil && ip != "" {
				target.ResolvedIP = ip
			}
		} else if resolveHost != "" {
			target.ResolvedIP = resolveHost
		}
	}

	_ = StopTunnel()

	engineMu.Lock()
	var bridgePort int
	if needsVsmBackend(target) {
		sess, err := startVsmBridgeSession(target, settings, platform)
		if err != nil {
			engineMu.Unlock()
			globalApp.emitError(err.Error())
			return "", err
		}
		vsmSession = sess
		bridgePort = sess.port
	} else if needsXrayBackend(target) {
		libDir := firstNonEmpty(nativeLibDir, globalApp.nativeLibDir)
		sess, err := startXrayBridgeSession(target, filepath.Join(baseDir, "work"), libDir, platform)
		if err != nil {
			engineMu.Unlock()
			globalApp.emitError(err.Error())
			return "", err
		}
		xraySession = sess
		bridgePort = sess.port
	}

	var secBytes [16]byte
	_, _ = rand.Read(secBytes[:])
	clashSecret := hex.EncodeToString(secBytes[:])

	singBoxLogPath := filepath.Join(baseDir, "work", "singbox.log")
	rotateSingBoxLog(singBoxLogPath)

	cfgBytes, err := buildAndroidSingBoxConfigFull(target, settings, bridgePort, clashSecret, singBoxLogPath)
	if err != nil {
		if vsmSession != nil {
			vsmSession.Close()
			vsmSession = nil
		}
		if xraySession != nil {
			xraySession.Close()
			xraySession = nil
		}
		engineMu.Unlock()
		return "", err
	}

	bridge := newLibboxBridge(platform)
	srv, err := libbox.NewCommandServer(bridge, bridge)
	if err != nil {
		if vsmSession != nil {
			vsmSession.Close()
			vsmSession = nil
		}
		if xraySession != nil {
			xraySession.Close()
			xraySession = nil
		}
		engineMu.Unlock()
		return "", err
	}

	if err := srv.StartOrReloadService(string(cfgBytes), &libbox.OverrideOptions{}); err != nil {
		srv.Close()
		if vsmSession != nil {
			vsmSession.Close()
			vsmSession = nil
		}
		if xraySession != nil {
			xraySession.Close()
			xraySession = nil
		}
		engineMu.Unlock()
		globalApp.emitError("Ошибка старта туннеля: " + err.Error())
		return "", err
	}

	cmdServer = srv
	isRunning = true
	statsStop := make(chan struct{})
	stopStatsCh = statsStop
	engineMu.Unlock()

	entryIP := firstNonEmpty(target.ResolvedIP, target.Server)
	globalApp.mu.Lock()
	globalApp.activeID = target.ID
	globalApp.cascadeHop = &RouteHop{
		Role:        "cascade",
		IP:          entryIP,
		Country:     target.Country,
		CountryCode: target.CountryCode,
		City:        target.City,
		Lat:         target.Lat,
		Lon:         target.Lon,
	}
	globalApp.exitHop = nil
	globalApp.isCascade = false
	globalApp.checkingExit = true
	status := globalApp.getStatusLocked()
	globalApp.mu.Unlock()

	globalApp.emitLog(fmt.Sprintf("[VPN] Подключено к %s (%s:%d)", target.Name, entryIP, target.Port))
	globalApp.emitEvent("vpn:status", status)

	go streamMobileTrafficLoop(statsStop, clashSecret)
	go tailSingBoxLogFile(statsStop, singBoxLogPath, platform)
	go globalApp.probeExitHop(target.ID, settings.MixedPort, target)

	b, _ := json.Marshal(status)
	return string(b), nil
}

const (
	singBoxLogMaxBytes = 2 << 20 // 2 МБ — порог ротации singbox.log
)

// rotateSingBoxLog вызывается при старте туннеля: лог крупнее 2 МБ сдвигается
// в singbox.log.1 (предыдущий архив удаляется), меньший — просто стирается.
func rotateSingBoxLog(logPath string) {
	fi, err := os.Stat(logPath)
	if err != nil {
		return
	}
	if fi.Size() > singBoxLogMaxBytes {
		_ = os.Remove(logPath + ".1")
		_ = os.Rename(logPath, logPath+".1")
		return
	}
	_ = os.Remove(logPath)
}

// archiveSingBoxLog сохраняет текущий лог в singbox.log.1 и обрезает живой файл.
// sing-box держит fd открытым с O_APPEND и не переоткрывает файл, поэтому
// переименование сломало бы лог — копируем и обрезаем. Диск ограничен ~4 МБ
// (живой файл + архив) при сколь угодно длинной сессии.
func archiveSingBoxLog(logPath string) {
	tmp := logPath + ".rot.tmp"
	src, err := os.Open(logPath)
	if err == nil {
		dst, dErr := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if dErr == nil {
			_, _ = io.Copy(dst, src)
			_ = dst.Close()
			_ = os.Rename(tmp, logPath+".1")
		}
		_ = src.Close()
	}
	_ = os.Truncate(logPath, 0)
}

func tailSingBoxLogFile(stopCh chan struct{}, logPath string, platform MobilePlatform) {
	const maxLogBytes = 2 * 1024 * 1024 // 2 МБ лимит, чтобы лог не рос бесконечно при многодневной сессии
	var offset int64
	ticker := time.NewTicker(450 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			f, err := os.Open(logPath)
			if err != nil {
				continue
			}
			if st, sErr := f.Stat(); sErr == nil && st.Size() < offset {
				offset = 0
			}
			if offset > 0 {
				_, _ = f.Seek(offset, 0)
			}
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if line == "" {
					continue
				}
				globalApp.emitLog("[SB] " + line)
				if platform != nil {
					platform.OnLog("[SB] " + line)
				}
			}
			if pos, err := f.Seek(0, 1); err == nil {
				offset = pos
			}
			_ = f.Close()
			if offset > maxLogBytes {
				archiveSingBoxLog(logPath)
				offset = 0
			}
		}
	}
}

func streamMobileTrafficLoop(stopCh chan struct{}, secret string) {
	var totalUp, totalDn int64
	client := &http.Client{Timeout: 0}
	for {
		select {
		case <-stopCh:
			return
		case <-time.After(600 * time.Millisecond):
		}
		req, err := http.NewRequest("GET", "http://127.0.0.1:19090/traffic", nil)
		if err != nil {
			continue
		}
		if secret != "" {
			req.Header.Set("Authorization", "Bearer "+secret)
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			select {
			case <-stopCh:
				_ = resp.Body.Close()
				return
			default:
			}
			var raw struct {
				Up   int64 `json:"up"`
				Down int64 `json:"down"`
			}
			if json.Unmarshal(scanner.Bytes(), &raw) == nil {
				totalUp += raw.Up
				totalDn += raw.Down
				globalApp.emitEvent("vpn:traffic", TrafficSample{
					Up:      raw.Up,
					Down:    raw.Down,
					TotalUp: totalUp,
					TotalDn: totalDn,
				})
			}
		}
		_ = resp.Body.Close()
	}
}

// StopTunnel останавливает sing-box, VSM и Xray XHTTP и рассылает обновлённый статус.
func StopTunnel() error {
	engineMu.Lock()
	if stopStatsCh != nil {
		close(stopStatsCh)
		stopStatsCh = nil
	}
	srv := cmdServer
	cmdServer = nil
	rpn := vsmSession
	vsmSession = nil
	xr := xraySession
	xraySession = nil
	isRunning = false
	engineMu.Unlock()

	if srv != nil {
		_ = srv.CloseService()
		srv.Close()
	}
	if rpn != nil {
		rpn.Close()
	}
	if xr != nil {
		xr.Close()
	}

	globalApp.mu.Lock()
	wasActive := globalApp.activeID != ""
	globalApp.activeID = ""
	globalApp.cascadeHop = nil
	globalApp.exitHop = nil
	globalApp.isCascade = false
	globalApp.checkingExit = false
	st := globalApp.getStatusLocked()
	globalApp.mu.Unlock()

	if wasActive {
		globalApp.emitLog("[VPN] Соединение отключено")
		globalApp.emitEvent("vpn:status", st)
	}
	return nil
}

func IsRunning() bool {
	engineMu.Lock()
	defer engineMu.Unlock()
	return isRunning
}

// ParseNodesJSON разбирает любые ключи и конфиги и возвращает JSON-массив ServerNode.
func ParseNodesJSON(rawText string, subID string) (string, error) {
	nodes := ParseRawLinks(rawText, subID)
	if len(nodes) == 0 {
		return "[]", fmt.Errorf("не найдено поддерживаемых узлов")
	}
	globalApp.applyInstantGeo(nodes)
	data, err := json.Marshal(nodes)
	if err != nil {
		return "[]", err
	}
	return string(data), nil
}

// PingNode измеряет TCP задержку до узла (мс) или возвращает -1.
func PingNode(host string, port int32) int32 {
	if host == "" || port <= 0 {
		return -1
	}
	target := host
	if net.ParseIP(target) == nil {
		if ip, err := resolveIPv4WithFallback(context.Background(), target); err == nil && ip != "" {
			target = ip
		}
	}
	start := time.Now()
	conn, err := net.DialTimeout("tcp4", net.JoinHostPort(target, strconv.Itoa(int(port))), 2200*time.Millisecond)
	if err != nil {
		return -1
	}
	_ = conn.Close()
	ms := int32(time.Since(start).Milliseconds())
	if ms < 1 {
		ms = 1
	}
	return ms
}
