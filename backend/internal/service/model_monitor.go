package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/new-api-tools/backend/internal/cache"
)

const candyPrompt = `在一个黑色的袋子里放有三种口味的糖果，每种糖果有两种不同的形状（圆形和五角星形，不同的形状靠手感可以分辨）。现已知不同口味的糖和不同形状的数量统计如下表。参赛者需要在活动前决定摸出的糖果数目，那么，最少取出多少个糖果才能保证手中同时拥有不同形状的苹果味和桃子味的糖？（同时手中有圆形苹果味匹配五角星桃子味糖果，或者有圆形桃子味匹配五角星苹果味糖果都满足要求）
苹果味 桃子味 西瓜味
圆形 7 9 8
五角星形 7 6 4
可以凭手感选择取出的形状，不能分辨口味。只输出最终的阿拉伯数字。`

// probeDigits 用于从模型回答中提取数字：只要求"给出了一个数字"，不比对答案内容
var probeDigits = regexp.MustCompile(`\d+`)

type MonitorConfig struct {
	BaseURL         string   `json:"base_url"`
	AllowedBaseURLs []string `json:"allowed_base_urls,omitempty"`
	Question        string   `json:"question"`
	Answer          string   `json:"answer"`
	KeyMask         string   `json:"key_mask"`
	Name            string   `json:"name"`
	Group           string   `json:"group"`
	Model           string   `json:"model"`
	ReasoningEffort string   `json:"reasoning_effort"`
	Enabled         bool     `json:"enabled"`
	ProbeEnabled    bool     `json:"probe_enabled"`
	Interval        int      `json:"interval_minutes"`
	KeyConfigured   bool     `json:"key_configured"`
}

func (c *MonitorConfig) Validate() bool {
	c.Name, c.Group, c.Model = strings.TrimSpace(c.Name), strings.TrimSpace(c.Group), strings.TrimSpace(c.Model)
	c.KeyConfigured, c.KeyMask, c.AllowedBaseURLs = false, "", nil
	c.Question, c.Answer = strings.TrimSpace(c.Question), strings.TrimSpace(c.Answer)
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	switch c.ReasoningEffort {
	case "":
		c.ReasoningEffort = "low"
	case "low", "medium", "high", "xhigh", "max":
	default:
		return false
	}
	if c.Question == "" || c.Answer == "" || utf8.RuneCountInString(c.Question) > 8192 || utf8.RuneCountInString(c.Answer) > 512 {
		return false
	}
	return c.Interval >= 1 && c.Interval <= 1440 && len(c.Name) <= 256 && len(c.Group) <= 256 && len(c.Model) <= 256 &&
		(!c.Enabled || (c.Name != "" && c.Group != "" && c.Model != ""))
}

// 只接收写入，响应使用不含密钥的 MonitorConfig。
type MonitorUpdate struct {
	MonitorConfig
	APIKey   string `json:"api_key"`
	ClearKey bool   `json:"clear_key"`
}

var ErrMonitorConfig = errors.New("请检查渠道、模型、思考等级、分组、题目、答案和间隔（1–1440 分钟）")
var ErrMonitorAddress = errors.New("请选择服务端允许的请求地址")
var ErrMonitorKey = errors.New("请检查密钥，切换地址时请重新输入或明确清空密钥")

type monitorState struct {
	// nil 沿用环境变量，空字符串表示已清空。
	APIKey      *string `json:"api_key,omitempty"`
	Config      MonitorConfig
	LastAttempt int64
	Results     map[int64]string
}

type monitorSlot struct {
	Start  int64  `json:"start_time"`
	Status string `json:"status"`
	Probe  string `json:"probe"`
}

type MonitorView struct {
	IsCandyQuestion bool          `json:"is_candy_question"`
	Enabled         bool          `json:"enabled"`
	Name            string        `json:"name"`
	Updated         int64         `json:"updated_at"`
	ProbeEnabled    bool          `json:"probe_enabled"`
	Interval        int           `json:"interval_minutes"`
	Slots           []monitorSlot `json:"slots"`
}

type ModelMonitor struct {
	mu   sync.Mutex
	path string
	view MonitorView
}

func NewModelMonitor(dir string) *ModelMonitor {
	return &ModelMonitor{path: filepath.Join(dir, "model_monitor", "state.json")}
}

func (m *ModelMonitor) read() (monitorState, error) {
	s := monitorState{Config: MonitorConfig{Interval: 15, ReasoningEffort: "low", BaseURL: monitorDefaultURL(), Question: candyPrompt, Answer: "21"}, Results: map[int64]string{}}
	b, err := os.ReadFile(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if json.Unmarshal(b, &s) != nil || !s.Config.Validate() || s.Results == nil {
		return s, errors.New("模型监控配置无效")
	}
	return s, nil
}

func (m *ModelMonitor) write(s monitorState) error {
	dir := filepath.Dir(m.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(s)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	m.view = MonitorView{}
	return os.Rename(f.Name(), m.path)
}

func monitorURLs() []string {
	raw := strings.TrimSpace(os.Getenv("MODEL_MONITOR_BASE_URL"))
	if raw == "" {
		raw = "http://new-api:3000/v1"
	}
	urls := []string{}
	for _, v := range strings.Split(raw, ",") {
		base := strings.TrimRight(strings.TrimSpace(v), "/")
		u, err := url.Parse(base)
		if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(base, "?#") || (u.Scheme != "https" && u.Scheme != "http") {
			return []string{}
		}
		urls = append(urls, base)
	}
	return urls
}

func monitorDefaultURL() string {
	if urls := monitorURLs(); len(urls) > 0 {
		return urls[0]
	}
	return ""
}

func (s monitorState) key() string {
	if !slices.Contains(monitorURLs(), s.Config.BaseURL) {
		return ""
	}
	if s.APIKey != nil {
		return *s.APIKey
	}
	if s.Config.BaseURL == monitorDefaultURL() {
		return strings.TrimSpace(os.Getenv("MODEL_MONITOR_API_KEY"))
	}
	return ""
}

func (m *ModelMonitor) Config() (MonitorConfig, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.read()
	key := s.key()
	s.Config.AllowedBaseURLs = monitorURLs()
	s.Config.KeyConfigured = key != ""
	if key != "" {
		s.Config.KeyMask = "********"
		k := []rune(key)
		if len(k) >= 12 {
			s.Config.KeyMask = string(k[:3]) + "****" + string(k[len(k)-4:])
		}
	}
	return s.Config, err
}

func (m *ModelMonitor) Save(v MonitorUpdate) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := v.MonitorConfig
	if !c.Validate() {
		return ErrMonitorConfig
	}
	s, err := m.read()
	if err != nil {
		return err
	}
	if !slices.Contains(monitorURLs(), c.BaseURL) {
		return ErrMonitorAddress
	}
	changed := s.Config.BaseURL != c.BaseURL
	key := strings.TrimSpace(v.APIKey)
	if len(key) > 4096 || (key != "" && v.ClearKey) {
		return ErrMonitorKey
	}
	if changed && !v.ClearKey {
		old := s.key()
		if s.APIKey != nil {
			old = *s.APIKey
		}
		if old != "" && (key == "" || key == old) {
			return ErrMonitorKey
		}
	}
	if key != "" && c.BaseURL != monitorDefaultURL() && key == strings.TrimSpace(os.Getenv("MODEL_MONITOR_API_KEY")) {
		return ErrMonitorKey
	}
	for _, r := range key {
		if r < 33 || r > 126 || r == '*' {
			return ErrMonitorKey
		}
	}
	if key != "" || v.ClearKey || changed {
		s.APIKey = &key
	}
	if changed || s.Config.Group != c.Group || s.Config.Model != c.Model || s.Config.Question != c.Question || s.Config.Answer != c.Answer {
		s.Results = map[int64]string{}
		s.LastAttempt = 0
	}
	s.Config = c
	return m.write(s)
}

func (c MonitorConfig) isCandy() bool { return c.Question == candyPrompt && c.Answer == "21" }

const monitorPeriod int64 = 900

func (m *ModelMonitor) Public(now int64) (MonitorView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.view.Updated > 0 && now-m.view.Updated < 30 && m.view.Updated/monitorPeriod == now/monitorPeriod {
		return m.view, nil
	}
	s, err := m.read()
	if err != nil {
		return MonitorView{}, err
	}
	v := MonitorView{Updated: now, Slots: []monitorSlot{}}
	c := s.Config
	if c.Enabled {
		v.Enabled, v.Name, v.ProbeEnabled, v.Interval = true, c.Name, c.ProbeEnabled, c.Interval
		v.IsCandyQuestion = c.isCandy()
		v.Slots = NewModelStatusService().monitorSlots(c, now, s.Results)
	}
	m.view = v
	return v, nil
}

func (s *ModelStatusService) monitorSlots(c MonitorConfig, now int64, results map[int64]string) []monitorSlot {
	start := (now/monitorPeriod - 23) * monitorPeriod
	query := s.db.RebindQuery(fmt.Sprintf(`SELECT FLOOR(created_at / 900) AS bucket, COUNT(*) AS total,
 SUM(CASE WHEN type=2 THEN 1 ELSE 0 END) AS success
 FROM logs WHERE %s=? AND model_name=? AND created_at>=? AND created_at<=?
 AND type IN (2,5) GROUP BY FLOOR(created_at / 900)`, s.getGroupCol()))
	rows, err := s.db.QueryWithTimeout(4*time.Second, query, c.Group, c.Model, start, now)
	slots := make([]monitorSlot, 24)
	for i := range slots {
		at := start + int64(i)*monitorPeriod
		status, probe := "green", "gray"
		if err != nil {
			status = "gray"
		}
		if c.ProbeEnabled && results[at] != "" {
			probe = results[at]
		}
		slots[i] = monitorSlot{at, status, probe}
	}
	for _, row := range rows {
		i := toInt64(row["bucket"]) - start/monitorPeriod
		n := toInt64(row["total"])
		if i >= 0 && i < 24 && n > 0 {
			slots[i].Status = getStatusColor(float64(toInt64(row["success"]))*100/float64(n), n)
		}
	}
	return slots
}

func (m *ModelMonitor) Run(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			m.check(ctx, time.Now().Unix())
		}
	}
}

// 先落盘占用本轮，再发请求；重启或请求超时均不重试扣费。
func (m *ModelMonitor) reserve(ctx context.Context, now int64) (monitorState, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.read()
	c := s.Config
	if err != nil || s.key() == "" || !c.Enabled || !c.ProbeEnabled || now-s.LastAttempt < int64(c.Interval)*60 {
		return monitorState{}, false
	}
	if r := cache.Get().RedisClient(); r != nil {
		id := fmt.Sprintf("model_monitor:lock:%x", sha256.Sum256([]byte(c.Group+"\x00"+c.Model)))
		ok, err := r.SetNX(ctx, id, now, time.Duration(c.Interval)*time.Minute).Result()
		if err != nil || !ok {
			return monitorState{}, false
		}
	}
	s.LastAttempt = now
	for at := range s.Results {
		if at < now-24*monitorPeriod {
			delete(s.Results, at)
		}
	}
	s.Results[now/monitorPeriod*monitorPeriod] = "gray"
	return s, m.write(s) == nil
}

func (m *ModelMonitor) check(ctx context.Context, now int64) {
	reserved, ok := m.reserve(ctx, now)
	if !ok {
		return
	}
	c := reserved.Config
	key := reserved.key()
	if key == "" {
		return
	}
	result := probeAnswer(ctx, c.BaseURL+"/chat/completions", key, c)
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.read()
	if err == nil && s.LastAttempt == now && s.Config.Group == c.Group && s.Config.Model == c.Model && s.Config.Question == c.Question && s.Config.Answer == c.Answer && s.Config.BaseURL == c.BaseURL {
		s.Results[now/monitorPeriod*monitorPeriod] = result
		_ = m.write(s)
	}
}

func probeAnswer(ctx context.Context, endpoint, key string, c MonitorConfig) string {
	// 末尾追加一次性标记：题目前缀保持稳定（仍可命中上游 KV 前缀缓存，冷启动快），
	// 但请求体不再逐字节相同，避免被上游"完全命中"而返回同一份上下文。
	content := fmt.Sprintf("%s\n\n<!-- probe %d -->", c.Question, time.Now().UnixNano())
	payload, _ := json.Marshal(map[string]any{
		"model":            c.Model,
		"reasoning_effort": c.ReasoningEffort,
		"messages":         []map[string]string{{"role": "user", "content": content}},
		"stream":           false,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "gray"
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 150 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "gray"
	}
	defer resp.Body.Close()
	var data struct {
		Choices []struct{ Message struct{ Content string } }
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data) != nil || len(data.Choices) == 0 {
		return "gray"
	}
	return c.evaluate(data.Choices[0].Message.Content)
}

func (c MonitorConfig) evaluate(answer string) string {
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return "gray"
	}
	// 只判断"是否给出了数字"，不比对具体答案值，也不做题目对等校验：
	// 模型答 "21" / "21个" / "答案是 21" / 带解析文字，一律视为正常。
	// 完全给不出数字（空答、纯文字拒绝、乱码）才判异常。
	if probeDigits.MatchString(answer) {
		return "green"
	}
	return "yellow"
}
