package utils

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-telegram/bot/models"
)

// MaxUpdateBody 是允许的 update 请求体上限，与 QStash 免费档单条消息上限一致。
const MaxUpdateBody = 1 << 20

func Value[T any](first T, _ ...any) T {
	return first
}

func SenderName(msg *models.Message) string {
	var firstName, lastName, href string
	if msg.SenderChat != nil {
		firstName = msg.SenderChat.Title
		href = fmt.Sprintf("tg://resolve?domain=%s", msg.SenderChat.Username)
	} else {
		firstName = msg.From.FirstName
		lastName = msg.From.LastName
		href = fmt.Sprintf("tg://user?id=%d", msg.From.ID)
	}

	if lastName != "" {
		lastName = " " + lastName
	}

	return fmt.Sprintf(`<a href="%s">%s%s</a>`, href, firstName, lastName)
}

func Serverless() bool {
	return os.Getenv("VERCEL") == "1"
}

// BaseURL 返回部署对外可访问的基地址（不含末尾斜杠），未配置时返回空字符串。
//
// 优先使用显式配置的 webhook_url，其次是 Vercel 提供的稳定生产域名，
// 最后才回退到 VERCEL_URL —— 它每次部署都会变，用它注册 webhook 容易把线上 webhook 弄断。
func BaseURL() string {
	raw := strings.TrimSpace(Config("webhook_url"))
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("VERCEL_PROJECT_PRODUCTION_URL"))
	}
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv("VERCEL_URL"))
	}

	raw = strings.TrimSuffix(raw, "/")
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	return raw
}

// WorkMax 返回异步处理单个 update 的时间预算。
// 它必须小于函数的 maxDuration，留出收尾时间，避免处理到一半被平台杀掉。
func WorkMax() time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(Config("work_max_seconds"))); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	return 240 * time.Second
}

// QStashTimeout 返回 QStash 等待 worker 响应的超时（Upstash-Timeout）。
// 它需要不小于 worker 的 maxDuration，否则 QStash 会在 worker 还在跑时提前放弃并重试。
func QStashTimeout() string {
	if v := strings.TrimSpace(Config("qstash_timeout")); v != "" {
		return v
	}
	return "300s"
}

var (
	configOnce sync.Once
	configMap  map[string]json.RawMessage
	configErr  error
)

// loadConfigFile 读取并解析 .config，整个进程只做一次。
//
// 配置在运行期不会变（serverless 走环境变量；长轮询要改配置本来就得重启），
// 缓存下来可以避免每次 Config 调用都读一遍文件、刷一遍日志。
func loadConfigFile() (map[string]json.RawMessage, error) {
	configOnce.Do(func() {
		file, err := os.ReadFile(".config")
		if err != nil {
			log.Println("Can not read the .config file")
			configErr = err
			return
		}

		config := map[string]json.RawMessage{}
		if err := json.Unmarshal(file, &config); err != nil {
			log.Println("Can not parse the .config file")
			configErr = err
			return
		}
		configMap = config
	})
	return configMap, configErr
}

func Config(name string) (s string) {
	if Serverless() {
		return os.Getenv(strings.ToUpper(name))
	}

	config, err := loadConfigFile()
	if err != nil {
		return ""
	}

	value, ok := config[name]
	if !ok {
		return ""
	}

	if json.Unmarshal(value, &s) == nil {
		return
	}
	return string(value)
}

// NeedToIgnore 判断 text 是否是发给其他 bot 的命令（如 `/sub@other_bot`）。
//
// username 为本 bot 的用户名，带不带 @ 都可以。
func NeedToIgnore(username, text string) bool {
	matches := regexp.MustCompile(`^\s*/\w+@(\w+(?:Bot|_bot))\b`).FindStringSubmatch(text)
	if len(matches) == 0 {
		return false
	}

	if matches[1] != strings.TrimPrefix(username, "@") {
		return true
	}
	return false
}

var reLinks = regexp.MustCompile(`https?://(?:[^/\s]+(?:\.|\b))*(/[^\s!$'()*,:;\[\]]*)?`)

func ExtractUrls(s string) []*url.URL {
	matches := reLinks.FindAllString(s, -1)
	urls := make([]*url.URL, 0, len(matches))
	occur := make(map[string]struct{}) // TODO: go-collection UniqueBy()

	for _, match := range matches {
		u, err := url.Parse(match)
		if err != nil {
			continue
		}

		escaped := u.EscapedPath()
		for strings.Contains(escaped, "//") {
			escaped = strings.Replace(escaped, "//", "/", -1)
		}

		if path, err := url.PathUnescape(escaped); err == nil {
			u.RawPath = escaped
			u.Path = path
		}

		s = u.String()
		if _, ok := occur[s]; !ok {
			occur[s] = struct{}{}
			urls = append(urls, u)
		}
	}
	return urls
}

func NewClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConns = 200
	t.MaxConnsPerHost = 10
	t.MaxIdleConnsPerHost = 10
	t.IdleConnTimeout = 5 * time.Minute

	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: t,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

var Client = NewClient()

var reRefreshMeta = regexp.MustCompile(`(?im)<meta\s.*?http-equiv\s*=\s*['"\s]*?refresh['"\s]*?.*?>`)
var reRefreshURL = regexp.MustCompile(`(?i);\s*URL=(.+?)['"\s]`)

func SeekLocation(u *url.URL) *url.URL {
	// Set up the request
	req, err := http.NewRequest("GET", u.String(), nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/105.0.0.0 Safari/537.36 Edg/105.0.1321.0")

	// Send the request
	resp, err := Client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	// Check if the response is a redirect
	if l := resp.Header.Get("Location"); l != "" {
		parsed, err := url.Parse(l)
		if err == nil && parsed.String() != u.String() {
			return parsed
		}
		return nil
	}

	// Check if the response is a meta refresh
	m := reRefreshMeta.FindSubmatch(Value(io.ReadAll(resp.Body)))
	if len(m) < 1 {
		return nil
	} else if m = reRefreshURL.FindSubmatch(m[0]); len(m) < 2 {
		return nil
	} else if parsed, err := url.Parse(string(m[1])); err != nil {
		return nil
	} else if parsed.String() != u.String() {
		return parsed
	}
	return nil
}

func DownloadFile(ctx context.Context, u string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}

	resp, err := Client.Do(req)
	if err != nil {
		return nil, err
	}

	return resp.Body, nil
}

// TruncateUTF8 截取 s 中最多 max 个 rune（按 UTF-8 字符计），不做 ellipsis 处理。
func TruncateUTF8(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max])
}
