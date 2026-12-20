package shermecore

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/oschwald/geoip2-golang"
)

type GeoInfo struct {
	Country     string  `json:"country"`
	CountryCode string  `json:"countryCode"`
	City        string  `json:"city"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
}

func (m *MobileApp) initGeoDB() {
	candidates := []string{
		filepath.Join(m.baseDir, "bin", "GeoLite2-City.mmdb"),
		filepath.Join(m.baseDir, "GeoLite2-City.mmdb"),
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 100000 {
			if db, err := geoip2.Open(p); err == nil {
				m.mu.Lock()
				if m.geoDB != nil {
					_ = m.geoDB.Close()
				}
				m.geoDB = db
				m.mu.Unlock()
				m.emitLog(fmt.Sprintf("[MMDB] Подключена офлайн-база MaxMind GeoLite2 (%d МБ)", info.Size()/(1024*1024)))
				return
			}
		}
	}
}

func (m *MobileApp) lookupIPInMMDB(ipStr string) (GeoInfo, bool) {
	m.mu.Lock()
	db := m.geoDB
	m.mu.Unlock()
	if db == nil {
		return GeoInfo{}, false
	}
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return GeoInfo{}, false
	}
	rec, err := db.City(ip)
	if err != nil || rec == nil {
		return GeoInfo{}, false
	}
	if rec.Location.Latitude == 0 && rec.Location.Longitude == 0 {
		return GeoInfo{}, false
	}
	country := firstNonEmpty(rec.Country.Names["ru"], rec.Country.Names["en"], rec.Country.IsoCode)
	city := firstNonEmpty(rec.City.Names["ru"], rec.City.Names["en"], country)
	iso := firstNonEmpty(rec.Country.IsoCode, "UN")
	return GeoInfo{
		Country:     country,
		CountryCode: iso,
		City:        city,
		Lat:         rec.Location.Latitude,
		Lon:         rec.Location.Longitude,
	}, true
}

func (m *MobileApp) resolveHopGeo(client *http.Client, targetIP string, role string, hint string, pingMs int) (*RouteHop, error) {
	var hop *RouteHop

	apiURL := "http://ip-api.com/json/" + targetIP + "?fields=status,country,countryCode,city,lat,lon,query"
	if req, err := http.NewRequest("GET", apiURL, nil); err == nil {
		req.Header.Set("User-Agent", "Sherme/2.0")
		if resp, err := client.Do(req); err == nil {
			var d struct {
				Status      string  `json:"status"`
				Country     string  `json:"country"`
				CountryCode string  `json:"countryCode"`
				City        string  `json:"city"`
				Lat         float64 `json:"lat"`
				Lon         float64 `json:"lon"`
				Query       string  `json:"query"`
			}
			if json.NewDecoder(resp.Body).Decode(&d) == nil && d.Status == "success" {
				hop = &RouteHop{Role: role, IP: d.Query, Country: d.Country, CountryCode: d.CountryCode, City: d.City, Lat: d.Lat, Lon: d.Lon}
			}
			_ = resp.Body.Close()
		}
	}

	if hop == nil {
		if req2, err := http.NewRequest("GET", "https://ipwho.is/"+targetIP, nil); err == nil {
			req2.Header.Set("User-Agent", "Sherme/2.0")
			if resp2, err := client.Do(req2); err == nil {
				var d2 struct {
					Success     bool    `json:"success"`
					IP          string  `json:"ip"`
					Country     string  `json:"country"`
					CountryCode string  `json:"country_code"`
					City        string  `json:"city"`
					Latitude    float64 `json:"latitude"`
					Longitude   float64 `json:"longitude"`
				}
				if json.NewDecoder(resp2.Body).Decode(&d2) == nil && d2.Success {
					hop = &RouteHop{Role: role, IP: d2.IP, Country: d2.Country, CountryCode: d2.CountryCode, City: d2.City, Lat: d2.Latitude, Lon: d2.Longitude}
				}
				_ = resp2.Body.Close()
			}
		}
	}

	if hop == nil {
		ipInfoURL := "https://ipinfo.io/json"
		if targetIP != "" {
			ipInfoURL = "https://ipinfo.io/" + targetIP + "/json"
		}
		if req3, err := http.NewRequest("GET", ipInfoURL, nil); err == nil {
			req3.Header.Set("User-Agent", "Sherme/2.0")
			if resp3, err := client.Do(req3); err == nil {
				var d3 struct {
					IP      string `json:"ip"`
					City    string `json:"city"`
					Country string `json:"country"`
					Loc     string `json:"loc"`
				}
				if json.NewDecoder(resp3.Body).Decode(&d3) == nil && d3.IP != "" {
					var lat, lon float64
					if parts := strings.Split(d3.Loc, ","); len(parts) == 2 {
						lat, _ = strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
						lon, _ = strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
					}
					hop = &RouteHop{Role: role, IP: d3.IP, Country: d3.Country, CountryCode: d3.Country, City: d3.City, Lat: lat, Lon: lon}
				}
				_ = resp3.Body.Close()
			}
		}
	}

	if hop != nil && role == "source" {
		if parsed := net.ParseIP(strings.TrimSpace(hop.IP)); parsed == nil || parsed.To4() == nil {
			hop = nil
		}
	}
	if hop == nil && targetIP == "" {
		for _, ipURL := range []string{"https://api4.ipify.org", "https://ipv4.icanhazip.com", "https://api.ipify.org"} {
			if req4, err := http.NewRequest("GET", ipURL, nil); err == nil {
				req4.Header.Set("User-Agent", "Sherme/2.0")
				if resp4, err := client.Do(req4); err == nil {
					b, _ := io.ReadAll(io.LimitReader(resp4.Body, 128))
					_ = resp4.Body.Close()
					ipStr := strings.TrimSpace(string(b))
					if parsed := net.ParseIP(ipStr); parsed != nil && (role != "source" || parsed.To4() != nil) {
						hop = &RouteHop{Role: role, IP: ipStr, Country: "Unknown", CountryCode: "UN", City: "ISP"}
						break
					}
				}
			}
		}
	}
	if hop == nil && targetIP == "" {
		if req5, err := http.NewRequest("GET", "https://1.1.1.1/cdn-cgi/trace", nil); err == nil {
			req5.Header.Set("User-Agent", "Sherme/2.0")
			if resp5, err := client.Do(req5); err == nil {
				b, _ := io.ReadAll(io.LimitReader(resp5.Body, 2048))
				_ = resp5.Body.Close()
				var ipStr, locStr string
				for _, ln := range strings.Split(string(b), "\n") {
					ln = strings.TrimSpace(ln)
					if strings.HasPrefix(ln, "ip=") {
						ipStr = strings.TrimPrefix(ln, "ip=")
					} else if strings.HasPrefix(ln, "loc=") {
						locStr = strings.TrimPrefix(ln, "loc=")
					}
				}
				if parsed := net.ParseIP(ipStr); parsed != nil && (role != "source" || parsed.To4() != nil) {
					hop = &RouteHop{Role: role, IP: ipStr, Country: firstNonEmpty(locStr, "Unknown"), CountryCode: firstNonEmpty(locStr, "UN"), City: "ISP"}
				}
			}
		}
	}

	if hop == nil {
		return nil, fmt.Errorf("geo lookup failed")
	}

	if mmdbInfo, ok := m.lookupIPInMMDB(hop.IP); ok {
		hop.Country = mmdbInfo.Country
		hop.CountryCode = mmdbInfo.CountryCode
		if mmdbInfo.City != "" {
			hop.City = mmdbInfo.City
		}
		hop.Lat = mmdbInfo.Lat
		hop.Lon = mmdbInfo.Lon
	}
	if role != "exit" {
		applySmartGeoHeuristics(hop, hint, pingMs)
	}
	return hop, nil
}

func applySmartGeoHeuristics(hop *RouteHop, hint string, pingMs int) {
	lower := strings.ToLower(hop.City + " " + hop.Country + " " + hint)
	rules := []struct {
		keys []string
		info GeoInfo
	}{
		{[]string{"rostov", "ростов", "rov"}, GeoInfo{"Россия", "RU", "Ростов-на-Дону", 47.2357, 39.7015}},
		{[]string{"spb", "petersburg", "питер", "петербург", "спб", "led"}, GeoInfo{"Россия", "RU", "Санкт-Петербург", 59.9343, 30.3351}},
		{[]string{"ekb", "yekaterinburg", "екатеринбург", "екб", "svx"}, GeoInfo{"Россия", "RU", "Екатеринбург", 56.8389, 60.6057}},
		{[]string{"nsk", "novosibirsk", "новосибирск", "ovb"}, GeoInfo{"Россия", "RU", "Новосибирск", 55.0084, 82.9357}},
		{[]string{"kzn", "kazan", "казань"}, GeoInfo{"Россия", "RU", "Казань", 55.7961, 49.1064}},
		{[]string{"msk", "moscow", "москв", "svo", "dme", "vko", "mow", "vk", "selectel", "beget"}, GeoInfo{"Россия", "RU", "Москва", 55.7558, 37.6173}},
		{[]string{"fra", "frankfurt", "франкфурт", "германия", "germany", "🇩🇪"}, GeoInfo{"Германия", "DE", "Франкфурт", 50.1109, 8.6821}},
		{[]string{"ams", "amsterdam", "амстердам", "нидерланды", "netherlands", "🇳🇱"}, GeoInfo{"Нидерланды", "NL", "Амстердам", 52.3676, 4.9041}},
		{[]string{"hel", "helsinki", "хельсинки", "финляндия", "finland", "🇫🇮"}, GeoInfo{"Финляндия", "FI", "Хельсинки", 60.1699, 24.9384}},
		{[]string{"tll", "tallinn", "таллин", "эстония", "estonia", "🇪🇪"}, GeoInfo{"Эстония", "EE", "Таллин", 59.4370, 24.7536}},
		{[]string{"zrh", "zurich", "цюрих", "швейцария", "switzerland", "🇨🇭"}, GeoInfo{"Швейцария", "CH", "Цюрих", 47.3769, 8.5417}},
		{[]string{"ist", "istanbul", "стамбул", "турция", "turkey", "🇹🇷"}, GeoInfo{"Турция", "TR", "Стамбул", 41.0082, 28.9784}},
		{[]string{"almaty", "алматы", "казахстан", "kz", "🇰🇿"}, GeoInfo{"Казахстан", "KZ", "Алматы", 43.2220, 76.8512}},
		{[]string{"waw", "warsaw", "варшава", "польша", "poland", "🇵🇱"}, GeoInfo{"Польша", "PL", "Варшава", 52.2297, 21.0122}},
		{[]string{"sto", "stockholm", "стокгольм", "швеция", "sweden", "🇸🇪"}, GeoInfo{"Швеция", "SE", "Стокгольм", 59.3293, 18.0686}},
		{[]string{"lon", "lhr", "london", "лондон", "великобритания", "united kingdom", "🇬🇧"}, GeoInfo{"Великобритания", "GB", "Лондон", 51.5074, -0.1278}},
		{[]string{"par", "cdg", "paris", "париж", "франция", "france", "🇫🇷"}, GeoInfo{"Франция", "FR", "Париж", 48.8566, 2.3522}},
		{[]string{"nyc", "jfk", "new york", "нью-йорк", "сша", "usa", "🇺🇸"}, GeoInfo{"США", "US", "Нью-Йорк", 40.7128, -74.0060}},
		{[]string{"canada", "канада", "🇨🇦"}, GeoInfo{"Канада", "CA", "Торонто", 43.6532, -79.3832}},
		{[]string{"tyo", "tokyo", "токио", "япония", "🇯🇵"}, GeoInfo{"Япония", "JP", "Токио", 35.6762, 139.6503}},
		{[]string{"sin", "singapore", "сингапур", "🇸🇬"}, GeoInfo{"Сингапур", "SG", "Сингапур", 1.3521, 103.8198}},
	}
	for _, r := range rules {
		for _, k := range r.keys {
			if strings.Contains(lower, k) {
				hop.Country = r.info.Country
				hop.CountryCode = r.info.CountryCode
				hop.City = r.info.City
				hop.Lat = r.info.Lat
				hop.Lon = r.info.Lon
				return
			}
		}
	}
	if pingMs > 0 && pingMs < 20 && (hop.CountryCode == "US" || hop.CountryCode == "GB" || hop.CountryCode == "NL" || hop.CountryCode == "UN") {
		hop.Country = "Россия"
		hop.CountryCode = "RU"
		hop.City = "RU Edge (Anycast)"
		hop.Lat = 55.7558
		hop.Lon = 37.6173
	}
}
