// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

package providers

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/yreidev/workbuddy2api-panel/internal/providers/cosy"
)

// 千问办公两个独立上游（国内与国际）不共享账号、机器编号与额度池。
type qwenworkEdition struct {
	Target         string
	Intl           bool
	Provider       string
	Origin         string
	ClientID       string
	RedirectURI    string
	CosyVersion    string
	UserAgent      string
	ClientVersion  string
	ClientRelease  string
	ClientBuild    string
	DeviceFallback time.Duration
	Wallets        bool
	CosyOrg        bool
	MaaS           bool
}

var (
	qwenworkCN = qwenworkEdition{
		Target: "qwenwork:cn", Provider: "qwenwork", Origin: "https://gateway.qwenwork.cn",
		ClientID: "e883ade2-e6e3-4d6d-adf7-f92ceff5fdcb", RedirectURI: "qwenwork-cn://",
		CosyVersion: "1.1.52", UserAgent: "qoderwork/1.1.0",
		DeviceFallback: 30 * 24 * time.Hour,
		Wallets:        true, CosyOrg: true,
	}
	qwenworkIntl = qwenworkEdition{
		Target: "qwenwork:global", Intl: true, Provider: "qwenwork-intl", Origin: "https://gateway.qwenwork.ai",
		ClientID: "cc65e5fc-05bd-4f5d-a4e8-0df19aa3d75a", RedirectURI: "qwenwork://",
		CosyVersion: "1.1.75", UserAgent: "qoderwork/2.1.0",
		ClientVersion: "2.1.0", ClientRelease: "2.1.0-26120204", ClientBuild: "26120204",
		DeviceFallback: time.Hour,
		MaaS:           true,
	}
)

func qwenworkEditionFor(target string) qwenworkEdition {
	if strings.HasSuffix(target, ":global") || strings.HasSuffix(target, ":intl") {
		return qwenworkIntl
	}
	return qwenworkCN
}

// 千问办公固定端点与常量（与官方客户端 qoderwork/1.1.0 对齐）。
const (
	qwenworkDeviceLogin   = "/device/selectAccounts"
	qwenworkDevicePoll    = "/api/v1/deviceToken/poll"
	qwenworkDeviceRefresh = "/api/v1/deviceToken/refresh"
	qwenworkUserInfoPath  = "/api/v1/adapter/user/account-context?include=user,plan,quota,page,data_sharing"
	qwenworkUsagePath     = "/api/v1/adapter/user/account-context?include=user,plan,quota"
	qwenworkWalletsPath   = "/api/v1/adapter/user/wallets"
	qwenworkModelsPath    = "/algo/api/v2/model/list?Encode=1"
	qwenworkChatPath      = "/algo/api/v2/service/pro/sse/agent_chat_generation?FetchKeys=llm_model_result&AgentId=agent_common&Encode=1"
	// 国际 2.x 企业账号额度与配额周期（官方 account.getQuotaUsage / biz.getEnterpriseQuotaReset）。
	qwenworkEnterpriseQuotaPath      = "/api/v2/quota/usage"
	qwenworkEnterpriseQuotaResetPath = "/api/v1/adapter/biz/settings/enterprise/quota"
	qwenworkEnterpriseSettingsPath   = "/api/v1/adapter/biz/settings/enterprise?include=data-sharing-mode"

	qwenworkUserAgent      = cosy.QwenWorkUserAgent
	qwenworkMaxToken       = 64 * 1024
	qwenworkDeviceLifetime = 30 * 24 * time.Hour
	qwenworkRemoteContext  = 1024 * 1000
	qwenworkMaxOutput      = 32768
	qwenworkRefreshTarget  = "c"
	qwenworkModelListLimit = 2048
	qwenworkPolicyTTL      = 10 * time.Minute

	// 国际站点（qwenwork.ai）的 Web-parity 接口：按轮账单与每日免费积分领取。
	// 钱包明细走网关的 account.getUserWallets（/api/v1/adapter/user/wallets），不请求站点 /user/v2/*。
	qwenworkSiteOrigin       = "https://qwenwork.ai"
	qwenworkSiteBillingPath  = "/user/billings/sessions"
	qwenworkDailyClaimPath   = "/api/v1/adapter/user/daily-credit-notice/claim"
	qwenworkBillingRetryWait = 300 * time.Millisecond
)

// QwenWork 千问办公国内版适配器：固定网关、设备 PKCE 登录、COSY 签名对话与钱包额度。
type QwenWork struct {
	HTTP *http.Client
	Base string
	// Site 覆盖国际站点（qwenwork.ai）根地址，仅测试或自定义线路使用；空用默认站点。
	Site string
	// ProxyExit 返回账号当前线路的出口 IP（代理或默认线路；缓存缺失时经同一线路即时探测）。
	ProxyExit func(ctx context.Context, proxyID string) string

	maasMu sync.Mutex
	maas   map[string]*qwenworkMaasSession

	// turnCreditMu 保护 turnCredits：按回合编号记录已计入的按轮累计积分，供同轮多次调用取增量。
	turnCreditMu sync.Mutex
	turnCredits  map[string]qwenworkTurnCreditEntry

	policyMu sync.Mutex
	policies map[string]qwenworkPolicyCache
}

// site 返回国际站点根地址（钱包明细、按轮账单等 Web-parity 接口所在站点）。
func (q *QwenWork) site() string {
	if q.Site != "" {
		return q.Site
	}
	return qwenworkSiteOrigin
}

// qwenworkSitePlatform 站点接口 User-Agent 里的平台名（官方客户端写法 Windows/macOS/Linux）。
func qwenworkSitePlatform() string {
	switch goruntime.GOOS {
	case "windows":
		return "Windows"
	case "darwin":
		return "macOS"
	default:
		return "Linux"
	}
}

// qwenworkSiteHeaders 国际站点 Web-parity 接口的客户端头：桌面 X-QwenWork-* + Bearer + 站点要求的来源头。
func qwenworkSiteHeaders(token string) http.Header {
	h := qwenworkDesktopHeaders(token)
	h.Set("User-Agent", "QwenWork/"+qwenworkIntl.ClientVersion+" ("+qwenworkSitePlatform()+"; "+qwenworkDesktopArch()+")")
	h.Set("x-client-source", "desktop")
	h.Set("x-mule-language", "en-US")
	return h
}

// qwenworkPolicyCache 缓存国际账号的数据共享模式与组织标签，避免每个 COSY 请求都读 account-context。
type qwenworkPolicyCache struct {
	Mode  string
	Tags  []string
	Until time.Time
}

func (q *QwenWork) base(target string) string {
	if q.Base != "" {
		return q.Base
	}
	return qwenworkEditionFor(target).Origin
}

// normalizeQwenWorkCredential 兼容官方插件导出的打包刷新凭据（rt|user|machine）与原始令牌。
func normalizeQwenWorkCredential(ed qwenworkEdition, c Credential) Credential {
	if c.RefreshToken != "" && strings.Contains(c.RefreshToken, "|") {
		parts := strings.Split(c.RefreshToken, "|")
		if len(parts) == 3 {
			if c.UID == "" {
				c.UID = parts[1]
			}
			if c.MachineID == "" {
				c.MachineID = parts[2]
			}
		}
		c.RefreshToken = parts[0]
	}
	if i := strings.IndexByte(c.AccessToken, '|'); i >= 0 {
		c.AccessToken = c.AccessToken[:i]
	}
	if c.ExpiresAt > 1e12 {
		// 官方插件导出毫秒时间戳；本仓库凭证统一使用 Unix 秒。
		c.ExpiresAt /= 1000
	}
	if c.IsBiz && c.UID != "" && !strings.Contains(c.UID, "-biz-") {
		c.UID = qwenworkAccountUID(ed, qwenworkRawUser(c.UID), c.Organization, c.Team, c.Realm)
	}
	if c.DataPolicy != "shared" && c.DataPolicy != "private" {
		c.DataPolicy = ""
	}
	return c
}

// qwenworkMachineOS 对齐官方客户端 COSY 的机器系统声明（架构_系统）。
func qwenworkMachineOS() string {
	arch := goruntime.GOARCH
	switch arch {
	case "amd64":
		arch = "x86_64"
	case "arm64":
		arch = "aarch64"
	}
	platform := goruntime.GOOS
	switch platform {
	case "windows", "darwin", "linux":
	default:
		platform = "linux"
	}
	return arch + "_" + platform
}

// qwenworkRawUser 取凭据里的上游用户编号；企业身份在账号 UID 上带 -biz-<池摘要> 后缀。
func qwenworkRawUser(uid string) string {
	if i := strings.Index(uid, "-biz-"); i > 0 {
		return uid[:i]
	}
	return uid
}

func qwenworkOAuthRefresh(refresh string) string {
	if i := strings.IndexByte(refresh, '|'); i >= 0 {
		return refresh[:i]
	}
	return refresh
}

func qwenworkPoolHash(organization, team string) string {
	sum := sha256.Sum256([]byte(compactJSON([]any{organization, team})))
	return hex.EncodeToString(sum[:])
}

// qwenworkAccountUID 生成写入 Credential.UID 的账号身份：个人为上游用户编号，企业附加额度池摘要。
func qwenworkAccountUID(ed qwenworkEdition, raw, organization, team, realm string) string {
	if raw == "" {
		return ""
	}
	if ed.Intl {
		return raw + "-biz-" + qwenworkPoolHash3(organization, team, realm)[:24]
	}
	return raw + "-biz-" + qwenworkPoolHash(organization, team)[:24]
}

func qwenworkPoolHash3(organization, team, realm string) string {
	sum := sha256.Sum256([]byte(compactJSON([]any{organization, team, realm})))
	return hex.EncodeToString(sum[:])
}

// qwenworkBinding 与官方插件的会话隔离绑定一致：国内个人只绑定用户与设备，企业再绑定额度池身份；
// 国际固定按 provider/用户/设备/企业身份/组织/团队/地域七项绑定。
func qwenworkBinding(ed qwenworkEdition, c Credential) string {
	raw := qwenworkRawUser(c.UID)
	var isBiz any
	if c.IsBiz {
		isBiz = true
	}
	if ed.Intl {
		sum := sha256.Sum256([]byte(compactJSON([]any{"qwenwork-intl", raw, c.MachineID, isBiz, c.Organization, c.Team, c.Realm})))
		return hex.EncodeToString(sum[:])
	}
	if !c.IsBiz && c.Organization == "" && c.Team == "" {
		sum := sha256.Sum256([]byte(compactJSON([]any{"qwenwork", raw, c.MachineID})))
		return hex.EncodeToString(sum[:])
	}
	sum := sha256.Sum256([]byte(compactJSON([]any{"qwenwork", raw, c.MachineID, isBiz, c.Organization, c.Team})))
	return hex.EncodeToString(sum[:])
}

func qwenworkSessionIdentity(ed qwenworkEdition, c Credential) cosy.QwenWorkIdentity {
	id := cosy.QwenWorkIdentity{
		UID:                qwenworkRawUser(c.UID),
		Name:               c.Name,
		Email:              c.Email,
		SecurityOauthToken: c.AccessToken,
		OrganizationID:     c.Organization,
		IsBiz:              c.IsBiz,
		DataPolicyAgreed:   c.DataPolicy != "private",
	}
	if ed.Intl {
		// 国际 COSY 载荷始终使用个人形状，不带 organization_id；2.x 另带组织标签与数据共享同意状态。
		id.Intl = true
		id.IsBiz = false
		id.OrganizationID = ""
	}
	return id
}

// qwenworkLocalIPv4 对齐官方 getLocalIpv4：取首个非回环、非链路本地的 IPv4 地址；测试可替换。
var qwenworkLocalIPv4 = func() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP == nil {
			continue
		}
		ip4 := ipNet.IP.To4()
		if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
			continue
		}
		return ip4.String()
	}
	return ""
}

// qwenworkStateIPFor 选择 state.ip：绑了代理取代理出口 IP（缓存缺失时当场经代理探测；探测失败则留空，
// 不误报本机局域网 IP），默认线路取默认出口 IP，仍未探测到时回退本机非回环 IPv4。
func qwenworkStateIPFor(ctx context.Context, proxyID string, exit func(context.Context, string) string) string {
	if exit != nil {
		if ip := exit(ctx, proxyID); ip != "" {
			return ip
		}
	}
	if proxyID != "" {
		return ""
	}
	return qwenworkLocalIPv4()
}

// qwenworkStateIP 按当前请求的账号线路取 state.ip：账号绑代理时用代理的出口 IP，默认线路用默认出口 IP。
func (q *QwenWork) qwenworkStateIP(ctx context.Context) string {
	proxyID, _ := ctx.Value(providerRouteKey{}).(string)
	return qwenworkStateIPFor(ctx, proxyID, q.ProxyExit)
}

// qwenworkStateQuery 国际 2.x OpenAPI 的 state 查询参数：base64url(JSON{v,umid_token,x_mini_wua,ip,user_agent})。
// 官方客户端只给 account.getContext、auth.refreshDeviceToken 等登录态操作附带；umid_token/x_mini_wua 来自
// 安全 SDK（官方 intl 客户端仅 Windows/macOS 提供，Linux 下缺省省略），ip 为账号线路的实际出口 IP。
func qwenworkStateQuery(ed qwenworkEdition, ip string) string {
	if !ed.Intl {
		return ""
	}
	raw, err := json.Marshal(struct {
		V         int    `json:"v"`
		UmidToken string `json:"umid_token,omitempty"`
		XMiniWua  string `json:"x_mini_wua,omitempty"`
		IP        string `json:"ip,omitempty"`
		UserAgent string `json:"user_agent,omitempty"`
	}{V: 1, IP: ip, UserAgent: ed.UserAgent})
	if err != nil {
		return ""
	}
	return "state=" + base64.RawURLEncoding.EncodeToString(raw)
}

// qwenworkWithState 给国际 OpenAPI 路径追加 state 查询参数；国内保持原路径。
func qwenworkWithState(ed qwenworkEdition, path, ip string) string {
	query := qwenworkStateQuery(ed, ip)
	if query == "" {
		return path
	}
	if strings.Contains(path, "?") {
		return path + "&" + query
	}
	return path + "?" + query
}

// qwenworkMachineHostname 对齐官方客户端：优先使用已保存的规范化主机名，否则取本机 hostname 并规范化。
func qwenworkMachineHostname(c Credential) string {
	if host := strings.TrimSpace(c.MachineHostname); host != "" {
		return qoderHostname(host)
	}
	host, err := os.Hostname()
	if err != nil {
		return ""
	}
	return qoderHostname(host)
}

// qwenworkStringList 取字符串数组字段：只保留可打印短字符串，最多 32 项。
func qwenworkStringList(v any) []string {
	var items []any
	switch list := v.(type) {
	case []any:
		items = list
	case []string:
		items = make([]any, len(list))
		for i, s := range list {
			items[i] = s
		}
	default:
		return nil
	}
	var out []string
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			continue
		}
		s = strings.TrimSpace(s)
		if s == "" || len(s) > 128 || !qwenworkPrintable(s) {
			continue
		}
		out = append(out, s)
		if len(out) == 32 {
			break
		}
	}
	return out
}

// qwenworkParseAccountPolicy 从 account-context 读取组织标签与个人数据共享模式（data_sharing.mode）。
func qwenworkParseAccountPolicy(data, view map[string]any) (string, []string) {
	tags := qwenworkStringList(view["organization_tags"])
	if len(tags) == 0 {
		tags = qwenworkStringList(view["organizationTags"])
	}
	if len(tags) == 0 {
		tags = qwenworkStringList(data["organization_tags"])
	}
	if len(tags) == 0 {
		tags = qwenworkStringList(data["organizationTags"])
	}
	mode := qwenworkText(object(data["data_sharing"]), "mode")
	if mode == "" {
		mode = qwenworkText(object(data["dataSharing"]), "mode")
	}
	if mode != "shared" && mode != "private" {
		mode = ""
	}
	return mode, tags
}

// qwenworkEnterpriseDataSharing 企业账号的数据共享模式来自企业设置模块 data-sharing-mode。
func (q *QwenWork) qwenworkEnterpriseDataSharing(ctx context.Context, ed qwenworkEdition, c Credential) string {
	resp, err := request(ctx, q.HTTP, "GET", q.base(ed.Target)+qwenworkEnterpriseSettingsPath, nil, qwenworkAuthHeaders(ed, c.AccessToken))
	if err != nil {
		return ""
	}
	root, err := decodeResponse(resp)
	if err != nil || qwenworkEnvelopeError(ed, root) != nil {
		return ""
	}
	data := qwenworkUnwrapData(root)
	for _, key := range []string{"data-sharing-mode", "data_sharing_mode", "dataSharingMode"} {
		if mode := qwenworkText(object(data[key]), "mode"); mode == "shared" || mode == "private" {
			return mode
		}
	}
	return ""
}

// qwenworkFetchDataPolicy 按官方 fetchDataPolicy 读取当前账号的数据共享模式与组织标签；失败返回空。
func (q *QwenWork) qwenworkFetchDataPolicy(ctx context.Context, ed qwenworkEdition, c Credential) (string, []string) {
	resp, err := request(ctx, q.HTTP, "GET", q.base(ed.Target)+qwenworkWithState(ed, qwenworkUserInfoPath, q.qwenworkStateIP(ctx)), nil, qwenworkAuthHeaders(ed, c.AccessToken))
	if err != nil {
		return "", nil
	}
	root, err := decodeResponse(resp)
	if err != nil || qwenworkEnvelopeError(ed, root) != nil {
		return "", nil
	}
	data := qwenworkUnwrapData(root)
	view := object(data["user"])
	if view == nil {
		view = data
	}
	mode, tags := qwenworkParseAccountPolicy(data, view)
	isBiz := c.IsBiz
	if v, ok := view["is_biz"].(bool); ok {
		isBiz = v
	} else if kind, ok := view["org_type"].(string); ok && strings.EqualFold(kind, "enterprise") {
		isBiz = true
	}
	if isBiz {
		mode = q.qwenworkEnterpriseDataSharing(ctx, ed, c)
	}
	return mode, tags
}

// qwenworkPolicy 返回国际账号的数据共享模式与组织标签：按账号绑定短时缓存 account-context 的
// data_sharing.mode 与 organization_tags（企业账号读企业设置 data-sharing-mode）；查询失败时沿用
// 凭据里保存的策略，仍未知则按默认同意处理（与既有行为一致）。
func (q *QwenWork) qwenworkPolicy(ctx context.Context, ed qwenworkEdition, c Credential) (string, []string) {
	if !ed.Intl {
		return "", nil
	}
	key := qwenworkBinding(ed, c)
	q.policyMu.Lock()
	cached, ok := q.policies[key]
	q.policyMu.Unlock()
	if ok && time.Now().Before(cached.Until) {
		mode := cached.Mode
		if mode == "" {
			mode = c.DataPolicy
		}
		return mode, cached.Tags
	}
	mode, tags := q.qwenworkFetchDataPolicy(ctx, ed, c)
	if mode == "" {
		mode = c.DataPolicy
	}
	until := time.Now().Add(qwenworkPolicyTTL)
	if mode == "" && len(tags) == 0 {
		until = time.Now().Add(time.Minute)
	}
	q.policyMu.Lock()
	if q.policies == nil {
		q.policies = map[string]qwenworkPolicyCache{}
	}
	q.policies[key] = qwenworkPolicyCache{Mode: mode, Tags: tags, Until: until}
	q.policyMu.Unlock()
	return mode, tags
}

// qwenworkSession 构造一次 COSY 签名会话：国际账号补数据共享同意状态、组织标签、机器码与规范化主机名。
func (q *QwenWork) qwenworkSession(ctx context.Context, ed qwenworkEdition, c Credential) *cosy.QwenWorkSession {
	identity := qwenworkSessionIdentity(ed, c)
	if ed.Intl {
		mode, tags := q.qwenworkPolicy(ctx, ed, c)
		if mode != "" {
			identity.DataPolicyAgreed = mode != "private"
		}
		if len(tags) > 0 {
			identity.OrganizationTags = tags
		}
	}
	sess := cosy.NewQwenWorkSession(identity, c.MachineID, qwenworkMachineOS(), ed.CosyVersion)
	if ed.Intl {
		sess.MachineToken = c.MachineToken
		sess.MachineType = c.MachineType
		sess.MachineCode = c.MachineCode
		sess.MachineHostname = qwenworkMachineHostname(c)
	}
	return sess
}

// qwenworkRequestError 把通用 HTTP 映射后的错误按千问办公语义归一（排队、登录失效、余额、权限、限流）。
// 非 2xx 响应保留的 JSON 体优先按平台分类，避免 429/403 包着余额/额度业务码时被状态码误导。
func qwenworkRequestError(ed qwenworkEdition, err error) error {
	var e *Error
	if !errors.As(err, &e) {
		return err
	}
	if e.ModelForbidden {
		return e
	}
	if e.Body != nil {
		mapped := qwenworkFailure(ed, e.Status, e.Body)
		if mapped.RetryAfter <= 0 && e.Header != nil {
			mapped.RetryAfter = parseRetryAfterHeader(e.Header.Get("retry-after"))
		}
		return mapped
	}
	ra := time.Duration(0)
	if e.Header != nil {
		ra = parseRetryAfterHeader(e.Header.Get("retry-after"))
	}
	switch e.Code {
	case "10605", "qwenwork_model_busy":
		return &Error{Status: 503, Code: "qwenwork_model_busy", Retry: true, RetryAfter: ra, Message: "千问办公 模型正在排队，请稍后重试"}
	case "105", "qwenwork_auth_expired":
		return &Error{Status: 401, Code: "qwenwork_auth_expired", Message: "千问办公 登录态已失效，请续期或重新授权"}
	case "qwenwork_balance_insufficient":
		return &Error{Status: 402, Code: "qwenwork_balance_insufficient", Retry: true, QuotaExhausted: true, QuotaScope: "account", RetryAfter: ra, Message: "千问办公 积分余额不足"}
	case "qwenwork_quota_limited":
		return &Error{Status: 429, Code: "qwenwork_quota_limited", Retry: true, QuotaExhausted: true, QuotaScope: "model", RetryAfter: ra, Message: "千问办公 当前账号额度不足或套餐不支持该模型"}
	case "qwenwork_rate_limited":
		return &Error{Status: 429, Code: "qwenwork_rate_limited", Retry: true, RetryAfter: ra, Message: "千问办公 请求过于频繁，请稍后重试"}
	case "qwenwork_forbidden":
		return &Error{Status: 403, Code: "qwenwork_forbidden", Retry: true, Message: "千问办公 拒绝访问，请确认当前账号的地区与模型权限"}
	case "qwenwork_request_rejected":
		return &Error{Status: 400, Code: "qwenwork_request_rejected", Message: "千问办公拒绝了当前请求参数，请核对模型和输入"}
	case "content_filter":
		return &Error{Status: 400, Code: "content_filter", Message: "千问办公拒绝了当前内容或请求参数"}
	}
	switch {
	case e.Status == http.StatusUnauthorized:
		return &Error{Status: 401, Code: "qwenwork_auth_expired", Message: "千问办公 登录态已失效，请续期或重新授权"}
	case e.Status == http.StatusPaymentRequired:
		return &Error{Status: 402, Code: "qwenwork_balance_insufficient", Retry: true, QuotaExhausted: true, QuotaScope: "account", RetryAfter: ra, Message: "千问办公 积分余额不足"}
	case e.Status == http.StatusForbidden:
		return &Error{Status: 403, Code: "qwenwork_forbidden", Retry: true, RetryAfter: ra, Message: "千问办公 拒绝访问，请确认当前账号的地区与模型权限"}
	case e.Status == http.StatusTooManyRequests:
		return &Error{Status: 429, Code: "qwenwork_rate_limited", Retry: true, RetryAfter: ra, Message: "千问办公 请求过于频繁，请稍后重试"}
	case e.Status == http.StatusBadRequest || e.Status == http.StatusRequestEntityTooLarge || e.Status == http.StatusUnprocessableEntity:
		return &Error{Status: 400, Code: "qwenwork_request_rejected", Message: "千问办公拒绝了当前请求参数，请核对模型和输入"}
	case e.Status >= 500:
		return &Error{Status: e.Status, Code: "qwenwork_upstream_error", Retry: true, Message: "千问办公 上游请求未完成或返回了无效结果"}
	}
	return e
}

// qwenworkPollTransientRetries 官方 2.1.0 客户端对设备轮询 502/503/504 的同轮询重试上限。
const qwenworkPollTransientRetries = 3

// qwenworkPollWait 设备轮询的退避等待；测试可替换为立即返回。
var qwenworkPollWait = func(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// qwenworkPollTransient 识别设备轮询的瞬态 HTTP 错误：502/503/504 且上游未声明 failed 或失败原因。
func qwenworkPollTransient(err error) (*Error, bool) {
	var upstreamErr *Error
	if !errors.As(err, &upstreamErr) {
		return nil, false
	}
	switch upstreamErr.Status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
	default:
		return nil, false
	}
	if strings.EqualFold(strings.TrimSpace(upstreamErr.Header.Get("x-device-flow-state")), "failed") ||
		strings.TrimSpace(upstreamErr.Header.Get("x-device-flow-failure-reason")) != "" {
		return nil, false
	}
	return upstreamErr, true
}

// qwenworkPollRetryDelay 对齐官方 pollRetryDelay：1s、2s、4s 指数退避，retry-after（秒或 HTTP 日期）更长时以它为准。
func qwenworkPollRetryDelay(header string, attempt int, now time.Time) time.Duration {
	delay := time.Second << attempt
	if value := strings.TrimSpace(header); value != "" {
		if secs, err := strconv.Atoi(value); err == nil {
			if d := time.Duration(secs) * time.Second; secs > 0 && d > delay {
				delay = d
			}
		} else if at, err := http.ParseTime(value); err == nil {
			if d := at.Sub(now); d > delay {
				delay = d
			}
		}
	}
	return delay
}

// qwenworkDevicePoll 设备令牌轮询：官方客户端在同一轮询内对 502-504 瞬态错误最多重试三次，每次换新请求编号。
func qwenworkDevicePollRequest(ctx context.Context, client *http.Client, endpoint string, headers http.Header) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		headers.Set("X-Request-Id", uuid.NewString())
		resp, err := request(ctx, client, "GET", endpoint, nil, headers)
		if err == nil {
			return resp, nil
		}
		upstreamErr, transient := qwenworkPollTransient(err)
		if !transient || attempt >= qwenworkPollTransientRetries {
			return nil, err
		}
		if waitErr := qwenworkPollWait(ctx, qwenworkPollRetryDelay(upstreamErr.Header.Get("retry-after"), attempt, time.Now())); waitErr != nil {
			return nil, waitErr
		}
	}
}

// qwenworkPollScope 返回携带设备令牌的响应层：官方 2.1.0 从响应根读取，旧版/国内 data 包络兜底；
// 第二个返回值是备选层，用于逐字段回退。
func qwenworkPollScope(root map[string]any) (map[string]any, map[string]any) {
	data := object(root["data"])
	if data == nil {
		return root, nil
	}
	if qwenworkSecret(root, "token", "device_token", "deviceToken") != "" {
		return root, data
	}
	if qwenworkSecret(data, "token", "device_token", "deviceToken") != "" {
		return data, root
	}
	return root, data
}

// qwenworkDeviceFlowPending 国内设备授权进行中时上游会回 400 + INVALID_DEVICE_FLOW，按等待处理。
func qwenworkDeviceFlowPending(body map[string]any) bool {
	if body == nil {
		return false
	}
	if text(body["errorCode"]) == "INVALID_DEVICE_FLOW" {
		return true
	}
	if data := object(body["data"]); data != nil && text(data["errorCode"]) == "INVALID_DEVICE_FLOW" {
		return true
	}
	return false
}

// qwenworkGatewayHeaders 官方 OpenAPI 请求头：Accept + UA + X-Request-Id + 客户端标识（国际）。
func qwenworkGatewayHeaders(ed qwenworkEdition, token string) http.Header {
	h := http.Header{}
	h.Set("Accept", "application/json")
	h.Set("User-Agent", ed.UserAgent)
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	h.Set("X-Request-Id", uuid.NewString())
	if ed.Intl {
		h.Set("X-QwenWork-Version", ed.ClientVersion)
		h.Set("X-QwenWork-Release-Version", ed.ClientRelease)
		h.Set("X-QwenWork-Build", ed.ClientBuild)
		h.Set("X-QwenWork-Platform", qwenworkDesktopPlatform())
		h.Set("X-QwenWork-Arch", qwenworkDesktopArch())
		h.Set("X-QwenWork-Channel", "stable")
		h.Set("X-QwenWork-App-Mode", "standard")
	}
	return h
}

func qwenworkAuthHeaders(ed qwenworkEdition, token string) http.Header {
	return qwenworkGatewayHeaders(ed, token)
}

// qwenworkAccountError 账号/额度接口的错误映射：国际参考客户端把 401 与 403 都视为登录失效。
func qwenworkAccountError(ed qwenworkEdition, err error) error {
	var e *Error
	if ed.Intl && errors.As(err, &e) && e.Status == http.StatusForbidden {
		return &Error{Status: 401, Code: "qwenwork_auth_expired", Message: "千问办公 登录态已失效，请续期或重新授权"}
	}
	return qwenworkRequestError(ed, err)
}

func (q *QwenWork) Refresh(ctx context.Context, target string, c Credential) (Credential, error) {
	ed := qwenworkEditionFor(target)
	refresh := qwenworkOAuthRefresh(c.RefreshToken)
	if refresh == "" {
		return c, errors.New("千问办公缺少刷新令牌，请重新授权")
	}
	if c.IsBiz && !ed.Intl {
		return c, &Error{Status: 409, Code: "identity_changed", Message: "千问办公企业身份不能按个人设备凭据续期，请重新授权"}
	}
	headers := qwenworkGatewayHeaders(ed, "")
	headers.Set("Content-Type", "application/json")
	if !ed.Intl {
		headers.Set("Login-Version", "v2")
	}
	var payload map[string]any
	if c.IsBiz {
		// 国际企业账号：target=biz + team_id。
		if c.Team == "" {
			return c, &Error{Status: 409, Code: "identity_changed", Message: "千问办公企业账号缺少团队编号，请重新授权"}
		}
		payload = map[string]any{"refresh_token": refresh, "target": "biz", "team_id": c.Team, "client_id": ed.ClientID, "redirect_uri": ed.RedirectURI}
	} else {
		payload = map[string]any{"refresh_token": refresh, "target": qwenworkRefreshTarget, "client_id": ed.ClientID, "redirect_uri": ed.RedirectURI}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return c, err
	}
	resp, err := request(ctx, q.HTTP, "POST", q.base(target)+qwenworkWithState(ed, qwenworkDeviceRefresh, q.qwenworkStateIP(ctx)), raw, headers)
	if err != nil {
		var upstreamErr *Error
		if errors.As(err, &upstreamErr) && (upstreamErr.Status == http.StatusUnauthorized || upstreamErr.Status == http.StatusForbidden) {
			return c, &Error{Status: 401, Code: "qwenwork_auth_expired", Message: "千问办公刷新凭据已失效，请重新授权；设备令牌过期太久可能无法续期"}
		}
		return c, qwenworkRequestError(ed, err)
	}
	root, err := decodeResponse(resp)
	if err != nil {
		return c, err
	}
	if err := qwenworkEnvelopeError(ed, root); err != nil {
		return c, err
	}
	data := qwenworkUnwrapData(root)
	// 设备响应 id 是会话号，不拿来替代 user_id。
	if user := qwenworkText(data, "user_id", "uid", "userId"); user != "" && user != qwenworkRawUser(c.UID) {
		return c, &Error{Status: 409, Code: "identity_changed", Message: "千问办公刷新后的账号身份与导入前不一致"}
	}
	access := qwenworkSecret(data, "device_token", "deviceToken", "token", "access_token")
	newRefresh := qwenworkSecret(data, "refresh_token", "refreshToken")
	if access == "" || newRefresh == "" || strings.Contains(access, "|") || strings.Contains(newRefresh, "|") ||
		strings.HasPrefix(access, "jt-") || strings.HasPrefix(newRefresh, "jrt-") {
		return c, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公续期未返回有效设备凭据"}
	}
	if access == c.AccessToken && newRefresh == qwenworkOAuthRefresh(c.RefreshToken) {
		return c, &Error{Status: 409, Code: "identity_changed", Message: "千问办公续期仍返回旧凭据"}
	}
	oldRefresh := c.RefreshToken
	c.AccessToken = access
	c.RefreshToken = newRefresh
	if exp := qwenworkTokenExpiryFor(ed, data, access); exp > 0 {
		c.ExpiresAt = exp
	} else {
		// 国际参考客户端在缺少到期证据时按 1 小时兜底；国内沿用 30 天。
		c.ExpiresAt = time.Now().Add(ed.DeviceFallback).Unix()
	}
	if c.ExpiresAt > 0 && c.ExpiresAt <= time.Now().Unix() {
		c.RefreshToken = oldRefresh
		return c, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公续期后凭据仍已过期，请重新授权"}
	}
	return c, nil
}

// user 读取 account-context 的 data.user，确认账号身份并补齐昵称、邮箱与额度池字段。
func (q *QwenWork) user(ctx context.Context, target string, c Credential) (Credential, error) {
	ed := qwenworkEditionFor(target)
	resp, err := request(ctx, q.HTTP, "GET", q.base(target)+qwenworkWithState(ed, qwenworkUserInfoPath, q.qwenworkStateIP(ctx)), nil, qwenworkAuthHeaders(ed, c.AccessToken))
	if err != nil {
		return c, qwenworkAccountError(ed, err)
	}
	root, err := decodeResponse(resp)
	if err != nil {
		return c, err
	}
	if err := qwenworkEnvelopeError(ed, root); err != nil {
		return c, err
	}
	data := qwenworkUnwrapData(root)
	view := object(data["user"])
	if view == nil {
		view = data
	}
	raw := qwenworkText(view, "id", "userId", "user_id", "uid")
	if raw == "" {
		return c, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公资料缺少用户身份，未添加空账号"}
	}
	if !qwenworkIdentityValid(raw) {
		return c, &Error{Status: 400, Code: "qwenwork_request_rejected", Message: "千问办公用户或设备标识格式无效"}
	}
	if c.UID != "" && qwenworkRawUser(c.UID) != raw {
		return c, &Error{Status: 409, Code: "identity_changed", Message: "千问办公资料与凭据身份不一致"}
	}
	var isBiz *bool
	for _, key := range []string{"is_biz", "isBiz"} {
		if v, ok := view[key]; ok && v != nil {
			if b, ok := v.(bool); ok {
				isBiz = &b
			}
		}
	}
	if isBiz == nil {
		if kind, ok := view["org_type"].(string); ok {
			b := strings.EqualFold(kind, "enterprise")
			isBiz = &b
		}
	}
	var organization string
	if ed.Intl {
		organization = qwenworkText(view, "organizationId", "organization_id", "orgId", "org_id")
	} else {
		organization = qwenworkText(view, "orgId", "organization_id", "organizationId")
		if organization == "" {
			organization = qwenworkText(object(view["organization"]), "org_id", "orgId", "id")
		}
	}
	team := qwenworkText(view, "teamId", "team_id")
	if team == "" && !ed.Intl {
		team = qwenworkText(object(view["organization"]), "team_id", "teamId")
	}
	if ed.Intl {
		// 国际参考实现：仅当两边都明确给出企业身份且不一致时冲突；不要求团队编号。
		if c.IsBiz && isBiz != nil && !*isBiz {
			return c, &Error{Status: 409, Code: "identity_changed", Message: "千问办公企业身份与原凭据不一致"}
		}
	} else {
		if c.IsBiz && (isBiz == nil || !*isBiz || team == "") {
			return c, &Error{Status: 409, Code: "identity_changed", Message: "千问办公企业额度池身份未获上游确认"}
		}
		if isBiz != nil && !*isBiz && c.IsBiz {
			return c, &Error{Status: 409, Code: "identity_changed", Message: "千问办公企业额度池身份与原账号不一致"}
		}
	}
	if c.Organization != "" && organization != "" && c.Organization != organization {
		return c, &Error{Status: 409, Code: "identity_changed", Message: "千问办公资料与原账号额度池身份不一致"}
	}
	if c.Team != "" && team != "" && c.Team != team {
		return c, &Error{Status: 409, Code: "identity_changed", Message: "千问办公资料与原账号额度池身份不一致"}
	}
	if isBiz != nil {
		c.IsBiz = *isBiz
	}
	if organization != "" {
		c.Organization = organization
	}
	if team != "" {
		c.Team = team
	}
	if c.IsBiz {
		c.UID = qwenworkAccountUID(ed, raw, c.Organization, c.Team, c.Realm)
	} else {
		c.UID = raw
	}
	if name := qwenworkText(view, "name", "username", "user_name"); name != "" {
		c.Name = truncateRunes(name, 100)
	}
	if email := qwenworkText(view, "email"); email != "" {
		c.Email = truncateRunes(email, 320)
	}
	if ed.Intl {
		mode, tags := qwenworkParseAccountPolicy(data, view)
		if mode != "" {
			c.DataPolicy = mode
		}
		if c.IsBiz && c.DataPolicy == "" {
			if mode := q.qwenworkEnterpriseDataSharing(ctx, ed, c); mode != "" {
				c.DataPolicy = mode
			}
		}
		if c.DataPolicy != "" || len(tags) > 0 {
			key := qwenworkBinding(ed, c)
			q.policyMu.Lock()
			if q.policies == nil {
				q.policies = map[string]qwenworkPolicyCache{}
			}
			q.policies[key] = qwenworkPolicyCache{Mode: c.DataPolicy, Tags: tags, Until: time.Now().Add(qwenworkPolicyTTL)}
			q.policyMu.Unlock()
		}
	}
	return c, nil
}

// Models 读取 qwork 目录；国际账号再合并桌面 chat-modes 的 MaaS 模型（当前仅支持 openai/chat-completions 格式）。
func (q *QwenWork) Models(ctx context.Context, target string, c Credential) ([]Model, error) {
	ed := qwenworkEditionFor(target)
	if qwenworkRawUser(c.UID) == "" {
		return nil, errors.New("千问办公账号缺少用户身份，请重新授权")
	}
	qworkModels, qworkErr := q.qwenworkQworkModels(ctx, ed, c)
	if !ed.MaaS {
		return qworkModels, qworkErr
	}
	if qworkErr != nil {
		var upstreamErr *Error
		if errors.As(qworkErr, &upstreamErr) && (upstreamErr.Status == 401 || upstreamErr.Status == 403) {
			return nil, qworkErr
		}
	}
	modes, modesErr := q.qwenworkFetchChatModes(ctx, c)
	if modesErr != nil {
		if len(qworkModels) > 0 {
			return qworkModels, nil
		}
		if qworkErr != nil {
			return nil, qworkErr
		}
		return nil, modesErr
	}
	maasModels, parseErr := qwenworkParseChatModes(modes)
	if parseErr != nil {
		if len(qworkModels) > 0 {
			return qworkModels, nil
		}
		if qworkErr != nil {
			return nil, qworkErr
		}
		return nil, parseErr
	}
	if qworkErr != nil {
		return maasModels, nil
	}
	return qwenworkMergeModels(qworkModels, maasModels), nil
}

func (q *QwenWork) qwenworkQworkModels(ctx context.Context, ed qwenworkEdition, c Credential) ([]Model, error) {
	sess := q.qwenworkSession(ctx, ed, c)
	headers := cosy.QwenWorkHeaders(sess, qwenworkModelsPath, "")
	resp, err := request(ctx, q.HTTP, "GET", q.base(ed.Target)+qwenworkModelsPath, nil, headers)
	if err != nil {
		return nil, qwenworkRequestError(ed, err)
	}
	root, err := decodeResponse(resp)
	if err != nil {
		return nil, err
	}
	if err := qwenworkEnvelopeError(ed, root); err != nil {
		return nil, err
	}
	return qwenworkParseCatalog(root)
}

// Chat 走 COSY 签名的 agent_chat_generation SSE；国际 MaaS 模型改走桌面会话签发后的 /v1/chat/completions。
func (q *QwenWork) Chat(ctx context.Context, target string, c Credential, model Model, raw []byte, session string, emit func(map[string]any) error) error {
	ed := qwenworkEditionFor(target)
	config := object(model.Native)
	if config == nil {
		return &Error{Status: 400, Code: "model_not_found", Message: "千问办公模型缺少目录信息"}
	}
	if known, _ := config["permissionKnown"].(bool); known {
		if enabled, _ := config["accountEnabled"].(bool); !enabled {
			return &Error{Status: 403, Code: "account_model_unavailable", ModelForbidden: true, Message: "当前账号无权使用该模型", InternalReason: "qwenwork_account_model_unavailable"}
		}
	}
	if ed.MaaS && text(config["channel"]) == "maas" {
		return q.qwenworkMaasChat(ctx, c, model, raw, session, emit)
	}
	body, err := qwenworkDecodeBody(raw)
	if err != nil {
		return err
	}
	payload, thinking, err := qwenworkBuildPayload(ed, body, model, c, session, turnKeyFromContext(ctx))
	if err != nil {
		return err
	}
	encoded := cosy.Encode([]byte(compactJSON(payload)))
	if len(encoded) > 96<<20 {
		return &Error{Status: 413, Code: "plugin_request_too_large", Message: "千问办公输入超过受控传输容量，请缩小内容；未截断消息"}
	}
	sess := q.qwenworkSession(ctx, ed, c)
	headers := cosy.QwenWorkHeaders(sess, qwenworkChatPath, encoded)
	headers.Set("Content-Type", "application/json")
	headers.Set("Accept", "text/event-stream")
	headers.Set("Cache-Control", "no-cache")
	headers.Set("Accept-Encoding", "identity")
	modelKey := text(config["key"])
	source := text(config["source"])
	if source == "" {
		source = "system"
	}
	headers.Set("X-Model-Key", modelKey)
	if ed.CosyOrg {
		headers.Set("X-Internal-Model-Key", modelKey)
	}
	headers.Set("X-Model-Source", source)
	resp, err := request(ctx, q.HTTP, "POST", q.base(target)+qwenworkChatPath, []byte(encoded), headers)
	if err != nil {
		return qwenworkRequestError(ed, err)
	}
	return qwenworkConsume(ed, ctx, resp, model.ID, thinking, emit)
}

// Quota 读取 account-context 的 quota/plan；国内个人账号再取 wallets 的每日/每月/长期积分余额。
func (q *QwenWork) Quota(ctx context.Context, target string, c Credential) (QuotaSnapshot, error) {
	ed := qwenworkEditionFor(target)
	if ed.Intl && c.IsBiz {
		return q.qwenworkEnterpriseQuota(ctx, target, ed, c)
	}
	var out QuotaSnapshot
	out.Unit = "credits"
	usagePath := qwenworkUsagePath
	if ed.Intl {
		// 国际参考客户端对额度查询沿用与用户资料相同的 include 列表。
		usagePath = qwenworkUserInfoPath
	}
	resp, err := request(ctx, q.HTTP, "GET", q.base(target)+qwenworkWithState(ed, usagePath, q.qwenworkStateIP(ctx)), nil, qwenworkAuthHeaders(ed, c.AccessToken))
	if err != nil {
		return out, fmt.Errorf("千问办公账号额度: %w", qwenworkAccountError(ed, err))
	}
	root, err := decodeResponse(resp)
	if err != nil {
		return out, err
	}
	if err := qwenworkEnvelopeError(ed, root); err != nil {
		return out, err
	}
	data := qwenworkUnwrapData(root)
	if _, hasUser := data["user"]; !hasUser {
		if _, hasPlan := data["plan"]; !hasPlan {
			if _, hasQuota := data["quota"]; !hasQuota {
				return out, errors.New("千问办公余额响应缺少有效账号上下文，未报告为零余额")
			}
		}
	}
	if view := object(data["user"]); view != nil {
		raw := qwenworkText(view, "id", "userId", "user_id", "uid")
		if raw != "" && raw != qwenworkRawUser(c.UID) {
			return out, &Error{Status: 409, Code: "identity_changed", Message: "千问办公额度响应的账号身份与原账号不一致"}
		}
		if v, ok := view["is_biz"].(bool); ok && v != c.IsBiz {
			return out, &Error{Status: 409, Code: "identity_changed", Message: "千问办公额度响应的额度池身份与原账号不一致"}
		}
	}
	quotaObj := object(data["quota"])
	var total, remaining, used float64
	var hasTotal, hasRemaining, hasUsed bool
	if ed.Intl {
		quota := quotaObj
		if quota == nil {
			return out, errors.New("千问办公国际没有返回有效额度资料，未报告为零余额")
		}
		primary := quota
		nested := false
		if v := object(quota["user_quota"]); v != nil {
			primary, nested = v, true
		} else if v := object(quota["userQuota"]); v != nil {
			primary, nested = v, true
		}
		lookup := func(key string) (float64, bool) {
			if v, ok := qwenworkFloat(quota[key]); ok && v >= 0 {
				return v, true
			}
			if nested {
				if v, ok := qwenworkFloat(primary[key]); ok && v >= 0 {
					return v, true
				}
			}
			return 0, false
		}
		total, hasTotal = lookup("total")
		remaining, hasRemaining = lookup("remaining")
		used, hasUsed = lookup("used")
		if !hasUsed && hasTotal && hasRemaining && total >= remaining {
			used, hasUsed = total-remaining, true
		}
		if !hasRemaining && hasTotal && hasUsed && total >= used {
			remaining, hasRemaining = total-used, true
		}
	} else {
		quota := quotaObj
		total, hasTotal = qwenworkFloat(quota["total"])
		remaining, hasRemaining = qwenworkFloat(quota["remaining"])
		used, hasUsed = qwenworkFloat(quota["used"])
		if !hasUsed && hasTotal && hasRemaining {
			used, hasUsed = total-remaining, true
		}
	}
	if hasTotal {
		out.Total = &total
	}
	if hasRemaining {
		out.Balance = &remaining
	}
	if hasUsed {
		out.Used = &used
	}
	exceededSet := false
	for _, key := range []string{"exceeded", "is_quota_exceeded", "isQuotaExceeded"} {
		if exceeded, ok := quotaObj[key].(bool); ok {
			out.Exceeded = &exceeded
			exceededSet = true
			break
		}
	}
	if !exceededSet && hasRemaining {
		// 官方客户端在缺字段时按剩余 <= 0 判定超额。
		exceeded := remaining <= 0
		out.Exceeded = &exceeded
	}
	if plan := object(data["plan"]); plan != nil {
		if ed.Intl {
			refreshMs := qwenworkTimestamp(plan["next_refresh_date"])
			if refreshMs == 0 {
				refreshMs = qwenworkTimestamp(plan["nextRefreshDate"])
			}
			if refreshMs > 0 {
				out.RefreshAt = time.UnixMilli(refreshMs).UTC()
			}
			dueMs := qwenworkTimestamp(plan["next_due_date"])
			if dueMs == 0 {
				dueMs = qwenworkTimestamp(plan["nextDueDate"])
			}
			if dueMs > 0 {
				out.ExpiresAt = time.UnixMilli(dueMs).UTC()
			}
		} else {
			// 国内订阅：expireAt = next_refresh_date ?? next_due_date。
			ms := qwenworkTimestamp(plan["next_refresh_date"])
			if ms == 0 {
				ms = qwenworkTimestamp(plan["next_due_date"])
			}
			if ms > 0 {
				out.ExpiresAt = time.UnixMilli(ms).UTC()
			}
		}
	}
	if ed.Intl && out.ExpiresAt.IsZero() {
		// 国际额度对象自带 expires_at 时作为到期时间。
		if ms := qwenworkTimestamp(quotaObj["expires_at"]); ms > 0 {
			out.ExpiresAt = time.UnixMilli(ms).UTC()
		}
	}
	if ed.Wallets && !c.IsBiz {
		// 钱包失败不影响主额度：只跳过分池明细，不虚构余额。
		if walletsResp, werr := request(ctx, q.HTTP, "GET", q.base(target)+qwenworkWalletsPath, nil, qwenworkAuthHeaders(ed, c.AccessToken)); werr == nil {
			if walletsRoot, derr := decodeResponse(walletsResp); derr == nil && qwenworkEnvelopeError(ed, walletsRoot) == nil {
				wallets := qwenworkUnwrapData(walletsRoot)
				for _, bucket := range []struct{ key, label string }{
					{"daily_credits", "每日积分"},
					{"monthly_credits", "每月积分"},
					{"longterm_credits", "长期积分"},
				} {
					entry := object(wallets[bucket.key])
					if entry == nil {
						continue
					}
					balance, ok := qwenworkFloat(entry["total_balance"])
					if !ok {
						balance, ok = qwenworkFloat(entry["totalBalance"])
					}
					if !ok {
						continue
					}
					b := balance
					out.Packages = append(out.Packages, QuotaPackage{Name: bucket.label, Unit: "credits", Total: &b})
				}
			}
		}
	}
	if ed.Intl && !c.IsBiz {
		// 国际个人账号：按官方 account.getUserWallets 读网关钱包批次与分池余额，失败不影响主额度。
		// 不再请求 qwenwork.ai 站点的 Web 接口（/user/v2/*），避免触发上游风控锁号。
		if packages, ok := q.qwenworkIntlWallets(ctx, target, ed, c); ok && len(packages) > 0 {
			out.Packages = packages
		}
	}
	return out, nil
}

// qwenworkEnterpriseQuota 国际企业账号额度：官方 2.1.0 客户端改读 /api/v2/quota/usage（account.getQuotaUsage），
// 配额周期取企业配额设置接口的 next_used_reset_at；字段缺失或类型不符按客户端规则报错，不虚构为零余额。
func (q *QwenWork) qwenworkEnterpriseQuota(ctx context.Context, target string, ed qwenworkEdition, c Credential) (QuotaSnapshot, error) {
	var out QuotaSnapshot
	out.Unit = "credits"
	resp, err := request(ctx, q.HTTP, "GET", q.base(target)+qwenworkEnterpriseQuotaPath, nil, qwenworkAuthHeaders(ed, c.AccessToken))
	if err != nil {
		return out, fmt.Errorf("千问办公账号额度: %w", qwenworkAccountError(ed, err))
	}
	root, err := decodeResponse(resp)
	if err != nil {
		return out, err
	}
	if err := qwenworkEnvelopeError(ed, root); err != nil {
		return out, err
	}
	data := qwenworkUnwrapData(root)
	userID := qwenworkText(data, "user_id", "userId")
	if userID == "" {
		return out, &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公企业额度响应缺少用户身份"}
	}
	if userID != qwenworkRawUser(c.UID) {
		return out, &Error{Status: 409, Code: "identity_changed", Message: "千问办公额度响应的账号身份与原账号不一致"}
	}
	quota, ok := qwenworkUserQuotaObject(data)
	if !ok {
		return out, errors.New("千问办公企业额度响应缺少有效用户额度，未报告为零余额")
	}
	total, _ := qwenworkFloat(quota["total"])
	used, _ := qwenworkFloat(quota["used"])
	remaining, ok := qwenworkFloat(quota["remaining"])
	if !ok {
		remaining = math.Max(total-used, 0)
	}
	out.Total = &total
	out.Used = &used
	out.Balance = &remaining
	exceeded := remaining <= 0
	for _, key := range []string{"exceeded", "is_quota_exceeded", "isQuotaExceeded"} {
		if v, ok := data[key].(bool); ok {
			exceeded = v
			break
		}
	}
	out.Exceeded = &exceeded
	expires := qwenworkTimestamp(data["expires_at"])
	if expires == 0 {
		expires = qwenworkTimestamp(data["expiresAt"])
	}
	if expires > 0 {
		out.ExpiresAt = time.UnixMilli(expires).UTC()
	}
	for _, bucket := range []struct {
		name string
		keys []string
	}{
		{"每日积分", []string{"daily_quota", "dailyQuota", "daily_credits", "dailyCredits"}},
		{"每月积分", []string{"monthly_quota", "monthlyQuota", "subscription_quota", "subscriptionQuota"}},
		{"其他积分", []string{"other_quota", "otherQuota", "other_credits", "otherCredits"}},
	} {
		if entry, ok := qwenworkQuotaEntry(data, bucket.keys...); ok {
			out.Packages = append(out.Packages, qwenworkQuotaPackage(bucket.name, entry))
		}
	}
	if entry, ok := qwenworkQuotaEntry(data, "add_on_quota", "addOnQuota"); ok {
		out.Packages = append(out.Packages, qwenworkQuotaPackage("加购积分", entry))
	}
	if entry, ok := qwenworkOrgQuotaEntry(data, "org_resource_package", "orgResourcePackage", "shared_quota", "sharedQuota"); ok {
		out.Packages = append(out.Packages, qwenworkOrgQuotaPackage("组织共享额度", entry))
	}
	// 配额重置时间：官方 baseline 策略只对非个人版账号查询；除登录失效外失败不影响主额度。
	if reset, rerr := q.qwenworkEnterpriseQuotaReset(ctx, ed, c); rerr != nil {
		return out, rerr
	} else if !reset.IsZero() {
		out.RefreshAt = reset
	}
	return out, nil
}

// qwenworkEnterpriseQuotaReset 读取企业配额设置里的下次用量重置时间（next_used_reset_at）。
func (q *QwenWork) qwenworkEnterpriseQuotaReset(ctx context.Context, ed qwenworkEdition, c Credential) (time.Time, error) {
	resp, err := request(ctx, q.HTTP, "GET", q.base(ed.Target)+qwenworkEnterpriseQuotaResetPath, nil, qwenworkAuthHeaders(ed, c.AccessToken))
	if err != nil {
		var upstreamErr *Error
		// 官方 openApiJsonRequest 把 401/403 都归为 UNAUTHORIZED，fetchEnterpriseQuotaReset 只重抛这一类错误。
		if errors.As(err, &upstreamErr) && (upstreamErr.Status == http.StatusUnauthorized || upstreamErr.Status == http.StatusForbidden) {
			return time.Time{}, qwenworkAccountError(ed, err)
		}
		return time.Time{}, nil
	}
	root, err := decodeResponse(resp)
	if err != nil {
		return time.Time{}, nil
	}
	data := qwenworkUnwrapData(root)
	value := data["next_used_reset_at"]
	if value == nil {
		value = data["nextUsedResetAt"]
	}
	return qwenworkTimeValue(value), nil
}

// qwenworkUserQuotaObject 取企业额度的 user_quota：键必须存在，值可为 null（按空对象）或对象，数组等类型视为格式错误。
func qwenworkUserQuotaObject(data map[string]any) (map[string]any, bool) {
	for _, key := range []string{"user_quota", "userQuota"} {
		value, exists := data[key]
		if !exists {
			continue
		}
		if value == nil {
			return map[string]any{}, true
		}
		obj := object(value)
		if obj == nil {
			return nil, false
		}
		return obj, true
	}
	return nil, false
}

// qwenworkQuotaEntry 取额度分项：按官方 Pn 规则，首个含数值 remaining 的对象生效。
func qwenworkQuotaEntry(data map[string]any, keys ...string) (map[string]any, bool) {
	for _, key := range keys {
		obj := object(data[key])
		if obj == nil {
			continue
		}
		if _, ok := qwenworkFloat(obj["remaining"]); !ok {
			continue
		}
		return obj, true
	}
	return nil, false
}

// qwenworkOrgQuotaEntry 取组织共享额度对象：官方规则不要求 remaining，缺省按 cap-used 计算。
func qwenworkOrgQuotaEntry(data map[string]any, keys ...string) (map[string]any, bool) {
	for _, key := range keys {
		if obj := object(data[key]); obj != nil {
			return obj, true
		}
	}
	return nil, false
}

// qwenworkQuotaPackage 按官方 m() 规则归一额度分项：缺 total/used 按 0。
func qwenworkQuotaPackage(name string, obj map[string]any) QuotaPackage {
	total, _ := qwenworkFloat(obj["total"])
	used, _ := qwenworkFloat(obj["used"])
	unit := qwenworkText(obj, "unit")
	if unit == "" {
		unit = "credits"
	}
	return QuotaPackage{Name: name, Unit: unit, Total: &total, Used: &used}
}

// qwenworkOrgQuotaPackage 组织共享额度：上限取 cap（缺省 total），已用取 used。
func qwenworkOrgQuotaPackage(name string, obj map[string]any) QuotaPackage {
	used, _ := qwenworkFloat(obj["used"])
	cap, ok := qwenworkFloat(obj["cap"])
	if !ok {
		cap, _ = qwenworkFloat(obj["total"])
	}
	unit := qwenworkText(obj, "unit")
	if unit == "" {
		unit = "credits"
	}
	return QuotaPackage{Name: name, Unit: unit, Total: &cap, Used: &used}
}

// qwenworkTimeValue 解析字符串或数字时间值：数字按秒或毫秒，字符串支持 RFC3339 与常见日期格式。
func qwenworkTimeValue(v any) time.Time {
	if ms := qwenworkTimestamp(v); ms > 0 {
		return time.UnixMilli(ms).UTC()
	}
	if s, ok := v.(string); ok {
		for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
			if t, err := time.Parse(layout, strings.TrimSpace(s)); err == nil && !t.IsZero() {
				return t.UTC()
			}
		}
	}
	return time.Time{}
}

// qwenworkEnvelopeError 对 2xx JSON 响应按 has_error 语义识别业务错误并分类。
func qwenworkEnvelopeError(ed qwenworkEdition, root map[string]any) error {
	if root == nil {
		return &Error{Status: 502, Code: "qwenwork_upstream_error", Message: "千问办公 未返回有效 JSON 对象"}
	}
	if qwenworkHasError(root) {
		return qwenworkFailure(ed, 200, root)
	}
	return nil
}

// qwenworkUnwrapData 解开 {data:{...}} 包络；data 不是对象时原样返回。
func qwenworkUnwrapData(root map[string]any) map[string]any {
	if data := object(root["data"]); data != nil {
		return data
	}
	return root
}

type qwenworkSignals struct {
	codes   []int64
	retry   int64
	queued  bool
	content bool
	text    string
}

var (
	// 国内插件口径的额度/限流业务码集合。
	qwenworkCNQuotaCodes = []int64{110, 112, 113, 114, 115, 116, 117, 118, 119, 122}
	// 国际 2.x 官方客户端：CREDIT_CODES（积分耗尽，换号重试）、RATE_LIMIT_CODES（113/429）。
	qwenworkIntlCreditCodes = []int64{110, 116, 117, 118, 119, 122, 402}
)

func qwenworkScanSignals(v any, depth int, s *qwenworkSignals) {
	if depth > 6 {
		return
	}
	switch node := v.(type) {
	case string:
		if len(s.text) < 16*1024 {
			s.text += node + " "
		}
		trimmed := strings.TrimSpace(node)
		if len(trimmed) > 1 && len(trimmed) <= 1<<20 && strings.HasPrefix(trimmed, "{") {
			var parsed any
			if json.Unmarshal([]byte(trimmed), &parsed) == nil {
				qwenworkScanSignals(parsed, depth+1, s)
			}
		}
	case map[string]any:
		for _, key := range []string{"code", "statusCodeValue", "upstream_code", "upstreamCode"} {
			if n, ok := qwenworkInt(node[key]); ok {
				s.codes = append(s.codes, n)
			}
		}
		if truthy(node["isQueued"]) || (node["serviceAvailable"] == false && text(node["queueType"]) != "") {
			s.queued = true
		}
		if s.retry == 0 {
			if n, ok := qwenworkInt(node["retryAfterSeconds"]); ok && n > 0 {
				s.retry = n
			} else if n, ok := qwenworkInt(node["waitTime"]); ok && n > 0 {
				s.retry = n
			}
		}
		if text(node["code"]) == "content_filter" || text(node["type"]) == "content_filter" {
			s.content = true
		}
		if _, ok := node["pricingUrl"]; ok {
			s.text += " pricingurl "
		}
		for _, key := range []string{"message", "body", "data", "error", "msg", "details"} {
			if child, ok := node[key]; ok {
				qwenworkScanSignals(child, depth+1, s)
			}
		}
	case []any:
		for _, item := range node {
			qwenworkScanSignals(item, depth+1, s)
		}
	}
}

func qwenworkContainsAny(text string, words ...string) bool {
	for _, word := range words {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
}

// qwenworkFailure 按官方插件分类顺序把 HTTP 状态与业务体映射为平台错误；国内与国际的规则按各自客户端分支。
func qwenworkFailure(ed qwenworkEdition, status int, body map[string]any) *Error {
	intl := ed.Intl
	var sig qwenworkSignals
	qwenworkScanSignals(body, 0, &sig)
	lower := strings.ToLower(sig.text)
	hasCode := func(code int64) bool { return slices.Contains(sig.codes, code) }
	bodyCode := strings.ToLower(text(body["code"]))
	if nested := object(body["error"]); nested != nil && bodyCode == "" {
		bodyCode = strings.ToLower(text(nested["code"]))
	}
	providerCode := strings.ToLower(text(body["providerCode"]))
	creditCodes := qwenworkCNQuotaCodes
	if intl {
		creditCodes = qwenworkIntlCreditCodes
	}
	var upstream int64
	for _, code := range sig.codes {
		if code == 10605 || code == 105 || slices.Contains(creditCodes, code) {
			upstream = code
			break
		}
	}
	if upstream == 0 {
		for _, code := range sig.codes {
			if code != 200 && code != 0 {
				upstream = code
				break
			}
		}
	}
	balanceWords := []string{"积分余额不足", "余额不足", "积分不足", "credits exhausted", "credit exhausted", "credit balance", "insufficient balance", "insufficient credit",
		"balance_insufficient", "credit_exhausted", "credits_exhausted", "insufficient_credit", "insufficient_quota"}
	quotaWords := []string{"pricingurl", "insufficient", "no_quota", "quota_exceed", "quota_exhausted", "exceed_quota", "credits exhausted", "credit balance", "usage limit", "plan limit", "subscription expired", "trial expired", "upgrade plan"}
	if intl {
		quotaWords = []string{"pricingurl", "insufficient", "no_quota", "quota_exceed", "exceed_quota", "credit exhausted", "insufficient credit", "upgrade required", "subscription required", "plan does not support", "trial expired"}
	}
	switch {
	case sig.queued || hasCode(10605) || bodyCode == "qwenwork_model_busy":
		return &Error{Status: 503, Code: "qwenwork_model_busy", Retry: true, Message: "千问办公 模型正在排队，请稍后重试"}
	case hasCode(105) || bodyCode == "qwenwork_auth_expired" || (!intl && upstream == 0 && (strings.Contains(lower, "login expired") || strings.Contains(lower, "invalid token"))):
		return &Error{Status: 401, Code: "qwenwork_auth_expired", Message: "千问办公 登录态已失效，请续期或重新授权"}
	case !intl && qwenworkHasAnyCode(sig.codes, 406, 416, 430, 80411, 80412, 100400, 100401, 100403):
		return &Error{Status: 400, Code: "qwenwork_request_rejected", Message: "千问办公拒绝了当前请求参数，请核对模型和输入"}
	case intl && hasCode(406):
		return &Error{Status: 400, Code: "content_filter", Message: "千问办公 内容策略拒绝了当前请求"}
	case intl && hasCode(80411):
		return &Error{Status: 400, Code: "context_window_exceeded", Message: "千问办公 输入超过模型上下文上限"}
	case intl && (hasCode(80412) || hasCode(90000)):
		return &Error{Status: 400, Code: "unsupported_media", Message: "千问办公 不支持当前媒体内容"}
	case intl && (hasCode(80413) || hasCode(80414)):
		return &Error{Status: 400, Code: "invalid_request", Message: "千问办公 图片或请求内容不符合要求"}
	case intl && hasCode(48716):
		return &Error{Status: 400, Code: "content_filter", Message: "千问办公 请求被安全策略拦截"}
	case intl && qwenworkHasAnyCode(sig.codes, 47902, 47903, 47904, 99401, 99402):
		return &Error{Status: 400, Code: "runtime_limit", Message: "千问办公 运行时长或调用次数达到限制"}
	case intl && hasCode(48713):
		// 官方文案同时包含"暂无可用额度"与"套餐不支持该模型"：不持久屏蔽模型，只按当前模型额度不足做运行时冷却，
		// 冷却结束后自动恢复尝试，避免临时额度耗尽导致模型被永久锁死。
		return &Error{Status: 429, Code: "qwenwork_quota_limited", Retry: true, QuotaExhausted: true, QuotaScope: "model", RetryAfter: retryFromSignals(sig), Message: "千问办公 当前账号暂无可用额度或套餐不支持该模型", InternalReason: "code=48713"}
	case intl && hasCode(404):
		return &Error{Status: 404, Code: "model_not_found", Message: "千问办公 未找到该模型"}
	case intl && qwenworkHasAnyCode(sig.codes, 400, 409, 415, 422, 430):
		return &Error{Status: 400, Code: "qwenwork_request_rejected", Message: "千问办公拒绝了当前请求参数，请核对模型和输入"}
	case sig.content:
		return &Error{Status: 400, Code: "content_filter", Message: "千问办公拒绝了当前内容或请求参数"}
	case status == 402 || bodyCode == "qwenwork_balance_insufficient" || providerCode == "qwenwork_balance_insufficient" ||
		bodyCode == "balance_insufficient" || providerCode == "balance_insufficient" || bodyCode == "credit_exhausted" || bodyCode == "credits_exhausted" ||
		qwenworkContainsAny(lower, balanceWords...) || (intl && qwenworkHasAnyCode(sig.codes, qwenworkIntlCreditCodes...)):
		return &Error{Status: 402, Code: "qwenwork_balance_insufficient", Retry: true, QuotaExhausted: true, QuotaScope: "account", RetryAfter: retryFromSignals(sig), Message: "千问办公 积分余额不足"}
	case (!intl && qwenworkHasAnyCode(sig.codes, qwenworkCNQuotaCodes...)) || bodyCode == "qwenwork_quota_limited" || qwenworkContainsAny(lower, quotaWords...):
		return &Error{Status: 429, Code: "qwenwork_quota_limited", Retry: true, QuotaExhausted: true, QuotaScope: "model", RetryAfter: retryFromSignals(sig), Message: "千问办公 当前账号额度不足或套餐不支持该模型"}
	case status == 429 || bodyCode == "qwenwork_rate_limited" || (intl && hasCode(113)) || strings.Contains(lower, "rate limit") || strings.Contains(lower, "too many"):
		return &Error{Status: 429, Code: "qwenwork_rate_limited", Retry: true, RetryAfter: retryFromSignals(sig), Message: "千问办公 请求过于频繁，请稍后重试"}
	case status == 401 && (intl || upstream == 0):
		return &Error{Status: 401, Code: "qwenwork_auth_expired", Message: "千问办公 登录态已失效，请续期或重新授权"}
	case sig.content || (status >= 400 && qwenworkContainsAny(lower, "blocked by security policy", "unapproved channel", "illegal api invocation")):
		code := status
		if code < 400 {
			code = 400
		}
		return &Error{Status: code, Code: "content_filter", Message: "千问办公 内容策略拒绝了当前请求"}
	case status == 401:
		return &Error{Status: 401, Code: "qwenwork_auth_expired", Message: "千问办公 登录态已失效，请续期或重新授权"}
	case status == 403:
		return &Error{Status: 403, Code: "qwenwork_forbidden", Retry: true, Message: "千问办公 拒绝访问，请确认当前账号的地区与模型权限"}
	}
	code := 502
	if status >= 400 && status < 600 {
		code = status
	}
	return &Error{Status: code, Code: "qwenwork_upstream_error", Retry: code >= 500, Message: "千问办公 上游请求未完成或返回了无效结果"}
}

func retryFromSignals(sig qwenworkSignals) time.Duration {
	if sig.retry > 0 {
		// retryAfterSeconds / waitTime 单位均为秒
		return time.Duration(sig.retry) * time.Second
	}
	return 0
}

func parseRetryAfterHeader(raw string) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if n, err := strconv.Atoi(raw); err == nil {
		if n > 0 {
			return time.Duration(n) * time.Second
		}
		return 0
	}
	if at, err := http.ParseTime(raw); err == nil {
		d := time.Until(at)
		if d > 0 {
			return d
		}
	}
	return 0
}

func qwenworkHasAnyCode(codes []int64, targets ...int64) bool {
	for _, target := range targets {
		if slices.Contains(codes, target) {
			return true
		}
	}
	return false
}

// qwenworkHasError 递归判断响应体是否携带业务错误（error/success:false/type:error/isQueued/非成功 code）。
func qwenworkHasError(v any) bool { return qwenworkHasErrorDepth(v, 0) }

func qwenworkHasErrorDepth(v any, depth int) bool {
	if depth > 6 {
		return false
	}
	switch node := v.(type) {
	case string:
		trimmed := strings.TrimSpace(node)
		if len(trimmed) > 1 && len(trimmed) <= 1<<20 && strings.HasPrefix(trimmed, "{") {
			var parsed any
			if json.Unmarshal([]byte(trimmed), &parsed) == nil {
				return qwenworkHasErrorDepth(parsed, depth+1)
			}
		}
		return false
	case map[string]any:
		if errValue, exists := node["error"]; exists && errValue != nil {
			// 参考实现：error 为 false、空字符串或空对象时不算错误。
			switch e := errValue.(type) {
			case bool:
				if e {
					return true
				}
			case string:
				if strings.TrimSpace(e) != "" {
					return true
				}
			case map[string]any:
				if len(e) > 0 {
					return true
				}
			default:
				return true
			}
		}
		if b, ok := node["success"].(bool); ok && !b {
			return true
		}
		if s, ok := node["type"].(string); ok && s == "error" {
			return true
		}
		if b, ok := node["isQueued"].(bool); ok && b {
			return true
		}
		if b, ok := node["serviceAvailable"].(bool); ok && !b {
			if _, ok := node["queueType"].(string); ok {
				return true
			}
		}
		for _, key := range []string{"statusCodeValue", "code"} {
			raw, exists := node[key]
			if !exists || raw == nil {
				continue
			}
			if b, ok := raw.(bool); ok {
				if key == "code" {
					// 参考实现：布尔 code 不视为错误。
					return false
				}
				if b {
					return true
				}
				continue
			}
			if s, ok := raw.(string); ok {
				trimmed := strings.TrimSpace(s)
				if trimmed == "" {
					continue
				}
				if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
					if n == 0 || n == 200 {
						continue
					}
					return true
				}
				switch trimmed {
				case "SUCCESS", "OK", "success", "ok":
					continue
				}
				return true
			}
			if m, ok := raw.(map[string]any); ok {
				if len(m) == 0 {
					continue
				}
				return true
			}
			if n, ok := qwenworkInt(raw); ok {
				if n != 0 && n != 200 {
					return true
				}
				continue
			}
			return true
		}
		for _, key := range []string{"body", "data", "message", "msg"} {
			if child, ok := node[key]; ok && qwenworkHasErrorDepth(child, depth+1) {
				return true
			}
		}
		return false
	}
	return false
}

func qwenworkInt(v any) (int64, bool) {
	switch n := v.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i, true
		}
		f, err := n.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f {
			return 0, false
		}
		return int64(f), true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n {
			return 0, false
		}
		return int64(n), true
	case int:
		return int64(n), true
	case int64:
		return n, true
	case string:
		s := strings.TrimSpace(n)
		if s == "" {
			return 0, false
		}
		i, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return 0, false
		}
		return i, true
	}
	return 0, false
}

func qwenworkFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return n, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

// qwenworkText 取首个非空文本字段；数字按字符串返回（与官方插件一致）。
func qwenworkText(v map[string]any, keys ...string) string {
	if v == nil {
		return ""
	}
	for _, key := range keys {
		switch value := v[key].(type) {
		case string:
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				return trimmed
			}
		case json.Number:
			return value.String()
		case float64:
			return strconv.FormatFloat(value, 'f', -1, 64)
		}
	}
	return ""
}

// qwenworkSecret 取凭据字符串：去空白、去掉重复的 Bearer 前缀，要求可打印且不含空白。
func qwenworkSecret(v map[string]any, keys ...string) string {
	if v == nil {
		return ""
	}
	var raw string
	for _, key := range keys {
		if s, ok := v[key].(string); ok {
			trimmed := strings.TrimSpace(s)
			if trimmed != "" {
				raw = trimmed
				break
			}
		}
	}
	for len(raw) >= 7 && strings.EqualFold(raw[:7], "Bearer ") {
		raw = strings.TrimSpace(raw[7:])
	}
	if len(raw) > qwenworkMaxToken || !qwenworkPrintable(raw) {
		return ""
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] <= ' ' || raw[i] > '~' {
			return ""
		}
	}
	return raw
}

func qwenworkPrintable(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 32 || s[i] > 126 {
			return false
		}
	}
	return true
}

func qwenworkIdentityValid(s string) bool {
	if len(s) > 256 || !qwenworkPrintable(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] == '|' || s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r' || s[i] == '\v' || s[i] == '\f' {
			return false
		}
	}
	return true
}

func truncateRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	count := 0
	for i := range s {
		if count == limit {
			return s[:i]
		}
		count++
	}
	return s
}

func firstRunes(s string, limit int) string {
	count := 0
	for i := range s {
		if count == limit {
			return s[:i]
		}
		count++
	}
	return s
}

// qwenworkTimestamp 把时间值归一为毫秒：小于 1e11 的整数按秒，RFC3339 字符串按时间解析。
func qwenworkTimestamp(v any) int64 {
	if n, ok := qwenworkInt(v); ok && n > 0 {
		if n < 100_000_000_000 {
			return n * 1000
		}
		return n
	}
	if s, ok := v.(string); ok {
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(s)); err == nil && t.UnixMilli() > 0 {
			return t.UnixMilli()
		}
	}
	return 0
}

// qwenworkTokenExpiryFor 按客户端版本取到期时间：国际参考客户端接受 expires_in（秒）并以当前时间推算，
// 国内插件只认绝对时刻或 JWT exp。
func qwenworkTokenExpiryFor(ed qwenworkEdition, v map[string]any, token string) int64 {
	if ed.Intl {
		for _, key := range []string{"expires_in", "expiresIn"} {
			if n, ok := qwenworkInt(v[key]); ok && n > 0 {
				return time.Now().Unix() + n
			}
		}
	}
	return qwenworkTokenExpiry(v, token)
}

// qwenworkTokenExpiry 只认绝对到期字段或 JWT exp，返回 Unix 秒；没有则返回 0。
func qwenworkTokenExpiry(v map[string]any, token string) int64 {
	for _, key := range []string{"expiresAt", "expires", "expires_at", "tokenExpiresAt", "expire_time", "expireTime"} {
		if ms := qwenworkTimestamp(v[key]); ms > 0 {
			return ms / 1000
		}
	}
	parts := strings.Split(token, ".")
	if len(parts) > 1 && len(parts[1]) <= 96*1024 {
		decoded, err := base64URLDecode(parts[1])
		if err == nil {
			var claims map[string]any
			if json.Unmarshal(decoded, &claims) == nil {
				if exp, ok := qwenworkInt(claims["exp"]); ok && exp > 0 {
					return exp
				}
			}
		}
	}
	return 0
}

// qwenworkIsControl 判断字符串是否含控制字符。
func qwenworkIsControl(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}
