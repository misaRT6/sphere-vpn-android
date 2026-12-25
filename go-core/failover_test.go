package shermecore

import (
	"testing"
)

// Тесты чистой логики failover: выбор следующего живого узла с минимальным пингом.

func TestPickFailoverCandidateChoosesMinPing(t *testing.T) {
	servers := []*ServerNode{
		{ID: "a", Ping: 200},
		{ID: "b", Ping: 50},
		{ID: "c", Ping: 120},
	}
	got := pickFailoverCandidate(servers, failoverExcludeSet("active", nil))
	if got == nil || got.ID != "b" {
		t.Fatalf("ожидался узел b (мин. пинг 50), получен %+v", got)
	}
}

func TestPickFailoverCandidateExcludesActiveAndRejected(t *testing.T) {
	servers := []*ServerNode{
		{ID: "active", Ping: 10},
		{ID: "rejected", Ping: 20},
		{ID: "next", Ping: 80},
	}
	got := pickFailoverCandidate(servers, failoverExcludeSet("active", []string{"rejected"}))
	if got == nil || got.ID != "next" {
		t.Fatalf("ожидался узел next, получен %+v", got)
	}
}

func TestPickFailoverCandidateSkipsDeadNodes(t *testing.T) {
	servers := []*ServerNode{
		{ID: "dead1", Ping: -1},
		{ID: "dead2", Ping: 0},
		{ID: "alive", Ping: 300},
	}
	got := pickFailoverCandidate(servers, failoverExcludeSet("", nil))
	if got == nil || got.ID != "alive" {
		t.Fatalf("ожидался единственный живой узел alive, получен %+v", got)
	}
}

func TestPickFailoverCandidateAllDead(t *testing.T) {
	servers := []*ServerNode{
		{ID: "dead1", Ping: -1},
		{ID: "dead2", Ping: 0},
	}
	if got := pickFailoverCandidate(servers, failoverExcludeSet("", nil)); got != nil {
		t.Fatalf("при отсутствии живых узлов ожидался nil, получен %+v", got)
	}
}

func TestPickFailoverCandidateNilEntries(t *testing.T) {
	servers := []*ServerNode{nil, {ID: "ok", Ping: 60}, nil}
	got := pickFailoverCandidate(servers, failoverExcludeSet("", nil))
	if got == nil || got.ID != "ok" {
		t.Fatalf("nil-записи должны пропускаться, ожидался ok, получен %+v", got)
	}
}

func TestFailoverExcludeSet(t *testing.T) {
	set := failoverExcludeSet("active", []string{"r1", "r2"})
	if !set["active"] || !set["r1"] || !set["r2"] || !set[""] {
		t.Fatalf("exclude-набор неполный: %v", set)
	}
	if set["other"] {
		t.Fatalf("чужой id не должен быть в наборе: %v", set)
	}
}

func TestFailoverNodeAliveRefusesEmpty(t *testing.T) {
	if failoverNodeAlive(&ServerNode{Server: ""}) {
		t.Fatalf("узел без адреса не может быть живым")
	}
}

func TestGetFailoverStatusJSON(t *testing.T) {
	globalApp.mu.Lock()
	globalApp.stateFile = ""
	globalApp.failoverState = nil
	globalApp.mu.Unlock()

	st := GetFailoverStatus()
	if st == "" || st == "null" {
		t.Fatalf("GetFailoverStatus должен возвращать валидный JSON, получен %q", st)
	}
}
