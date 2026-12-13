package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/new-api-tools/backend/internal/database"
)

func TestMonitorAnswer(t *testing.T) {
	for answer, want := range map[string]string{"21颗": "green", "21。": "green", "**21**": "green", "121": "yellow", "21.5": "yellow", "答案不是21": "yellow", "": "gray"} {
		if got := (MonitorConfig{Question: candyPrompt, Answer: "21"}).evaluate(answer); got != want {
			t.Errorf("%q: %s", answer, got)
		}
	}
}

func TestMonitorReasoningEffort(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MODEL_MONITOR_API_KEY", "")
	expected := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := <-expected
		var req struct {
			Model  string `json:"model"`
			Effort string `json:"reasoning_effort"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Effort != want || req.Model != "gpt-6-sol" {
			t.Errorf("got %+v, want gpt-6-sol with %q", req, want)
		}
		w.Write([]byte(`{"choices":[{"message":{"content":"21"}}]}`))
	}))
	defer server.Close()
	t.Setenv("MODEL_MONITOR_BASE_URL", server.URL+"/v1")
	m := NewModelMonitor(dir)
	c, err := m.Config()
	if err != nil || c.ReasoningEffort != "low" {
		t.Fatal("expected default low")
	}
	c.Name, c.Group, c.Model = "test", "default", "gpt-6-sol"
	c.Enabled, c.ProbeEnabled = true, true
	for i, level := range []string{"", "medium", "high", "xhigh", "max", "low"} {
		c.ReasoningEffort = level
		if err := m.Save(MonitorUpdate{MonitorConfig: c, APIKey: "test-only"}); err != nil {
			t.Fatal(err)
		}
		want := level
		if want == "" {
			want = "low"
		}
		expected <- want
		m = NewModelMonitor(dir)
		m.check(context.Background(), 90000+int64(i)*900)
		s, err := m.read()
		if err != nil || s.Config.ReasoningEffort != want || len(s.Results) != i+1 || s.Results[90000+int64(i)*900] != "green" {
			t.Fatalf("failed to persist or run effort %q", level)
		}
	}
	c.ReasoningEffort = "invalid"
	if m.Save(MonitorUpdate{MonitorConfig: c}) != ErrMonitorConfig {
		t.Fatal("unsupported effort accepted")
	}
}

func TestMonitorProbeOnce(t *testing.T) {
	dir := t.TempDir()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-only" {
			t.Error("unexpected request")
		}
		w.Write([]byte(`{"choices":[{"message":{"content":"**21**"}}]}`))
	}))
	defer server.Close()
	t.Setenv("MODEL_MONITOR_BASE_URL", server.URL+"/v1")
	t.Setenv("MODEL_MONITOR_API_KEY", "")
	m := NewModelMonitor(dir)
	c := MonitorConfig{BaseURL: monitorDefaultURL(), Question: candyPrompt, Answer: "21", Name: "public", Model: "private-model", Group: "private-group", Interval: 15, Enabled: true, ProbeEnabled: true}
	if err := m.Save(MonitorUpdate{MonitorConfig: c}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	m.check(ctx, 90000)
	if calls.Load() != 0 {
		t.Fatal("missing credentials")
	}
	t.Setenv("MODEL_MONITOR_API_KEY", "test-only")
	m.check(ctx, 90000)
	NewModelMonitor(dir).check(ctx, 90001)
	s, err := m.read()
	if err != nil || calls.Load() != 1 || s.Results[90000] != "green" {
		t.Fatalf("state=%v calls=%d err=%v", s, calls.Load(), err)
	}
	c.Enabled = false
	if err := m.Save(MonitorUpdate{MonitorConfig: c}); err != nil {
		t.Fatal(err)
	}
	v, err := m.Public(90002)
	if err != nil || v.Enabled || len(v.Slots) > 0 {
		t.Fatal("disabled view")
	}
}

func TestMonitorSlots(t *testing.T) {
	db, err := sqlx.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := ModelStatusService{db: &database.Manager{DB: db}}
	c := MonitorConfig{Group: "private-group", Model: "private-model", ProbeEnabled: true}
	if svc.monitorSlots(c, 90001, nil)[0].Status != "gray" {
		t.Fatal("query failure must be gray")
	}
	db.MustExec(`CREATE TABLE logs("group" TEXT, model_name TEXT,type INT, created_at INT)`)
	db.MustExec(`INSERT INTO logs VALUES ('private-group','private-model',5,89999),('other','private-model',5,90000),('private-group','other',5,90000),('private-group','private-model',5,90002)`)
	slots := svc.monitorSlots(c, 90001, map[int64]string{90000: "yellow"})
	if len(slots) != 24 || slots[22].Status != "red" || slots[23].Status != "green" || slots[23].Start != 90000 || slots[23].Probe != "yellow" {
		t.Fatalf("slots: %+v", slots)
	}
	raw, _ := json.Marshal(MonitorView{Enabled: true, Name: "public", Slots: slots})
	if strings.Contains(string(raw), "private") || strings.Contains(string(raw), "count") {
		t.Fatal("private fields")
	}
}

func TestMonitorPrivateConfig(t *testing.T) {
	t.Setenv("MODEL_MONITOR_BASE_URL", "http://first/v1, http://second/v1/")
	t.Setenv("MODEL_MONITOR_API_KEY", "short")
	dir := t.TempDir()
	m := NewModelMonitor(dir)
	c, err := m.Config()
	if err != nil || !c.KeyConfigured || c.KeyMask != "********" || !c.isCandy() || len(c.AllowedBaseURLs) != 2 || c.BaseURL != "http://first/v1" {
		t.Fatal("defaults")
	}
	v := MonitorUpdate{MonitorConfig: c}
	for _, url := range []string{"http://first/v1?", "http://first/v1/..", "http://first@second/v1", "http://third/v1"} {
		v.BaseURL = url
		if m.Save(v) != ErrMonitorAddress {
			t.Error("invalid address accepted")
		}
	}
	v.BaseURL = "http://second/v1"
	if m.Save(v) != ErrMonitorKey {
		t.Fatal("must not reuse key")
	}
	v.APIKey = "abc123456789xyz"
	if err = m.Save(v); err != nil {
		t.Fatal(err)
	}
	m = NewModelMonitor(dir)
	c, err = m.Config()
	raw, _ := json.Marshal(c)
	if err != nil || strings.Contains(string(raw), v.APIKey) || strings.Contains(string(raw), "api_key") || c.KeyMask != "abc****9xyz" {
		t.Fatal("mask")
	}
	s, err := m.read()
	if err != nil || s.key() != v.APIKey {
		t.Fatal("not persisted")
	}
	s.Results[90000] = "green"
	if err = m.write(s); err != nil {
		t.Fatal(err)
	}
	v.APIKey = ""
	v.Question = "测试"
	v.Answer = "苹果"
	if err = m.Save(v); err != nil {
		t.Fatal(err)
	}
	s, err = m.read()
	if err != nil || len(s.Results) != 0 || s.key() == "" || s.Config.evaluate("苹果") != "green" || s.Config.evaluate("苹果。") != "yellow" || s.Config.evaluate("不是苹果") != "yellow" {
		t.Fatal("custom answer")
	}
	v.ClearKey = true
	v.BaseURL = "http://first/v1"
	if err = m.Save(v); err != nil {
		t.Fatal(err)
	}
	c, err = NewModelMonitor(dir).Config()
	if err != nil || c.KeyConfigured || c.KeyMask != "" {
		t.Fatal("cleared key fell back to env")
	}
}

func TestMonitorRejectRedirect(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Redirect(w, r, "/redirected", 307)
	}))
	defer server.Close()
	if probeAnswer(context.Background(), server.URL, "fake", MonitorConfig{}) != "gray" || calls.Load() != 1 {
		t.Fatal("redirect followed")
	}
}
