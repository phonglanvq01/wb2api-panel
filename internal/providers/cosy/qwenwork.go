// SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
// SPDX-License-Identifier: AGPL-3.0-only
// 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

// 千问办公国内版 COSY 客户端身份与签名：与 Qoder 共用编码/签名骨架，但版本、客户端类型、
// 服务器公钥与身份载荷都按官方客户端固定值单独设置；不得复用 Qoder 的常量。
package cosy

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// QwenWorkVersion 千问办公国内客户端声明的 COSY 版本（国际客户端使用 1.1.75，由调用方传入）。
	QwenWorkVersion = "1.1.52"
	// QwenWorkUserAgent 千问办公国内客户端 UA。
	QwenWorkUserAgent = "qoderwork/1.1.0"
	// qwenWorkClientType 千问办公国内 COSY 客户端类型（六号客户端）；机器类型仍固定 5。
	qwenWorkClientType = "6"
)

// qwenWorkModulus 千问办公国内官方客户端的 1024 位 COSY 公钥（模数十六进制，指数 65537）。
const qwenWorkModulus = "c0f22307e5cd362e296bb04470f6de8fbf935ce24e8fcf511a0e2701329769c4a76e499bb938036a52af1eaf818cf79a2600620e3ce87e371d2ca6d85803606a1b3fa5e874643c9ed2db7e85673ef7227fca56e2e7c08f0927609bb896a9f24be1782099a66016a5bfdc3f1ff756bfc9e88d7b5dc5be30bf45a0223a00ebcecf"

var qwenWorkPubKey = func() *rsa.PublicKey {
	n, ok := new(big.Int).SetString(qwenWorkModulus, 16)
	if !ok {
		panic("failed to parse QwenWork COSY public key")
	}
	return &rsa.PublicKey{N: n, E: 65537}
}()

// QwenWorkIdentity 千问办公 COSY 身份载荷字段；企业身份额外带 organization_id。
// 国际 2.x 客户端载荷另带 organization_tags 与 data_policy_agreed（官方 WASM 签名器输入）。
type QwenWorkIdentity struct {
	UID                string
	Name               string
	Email              string
	SecurityOauthToken string
	OrganizationID     string
	IsBiz              bool
	Intl               bool
	OrganizationTags   []string
	DataPolicyAgreed   bool
}

// QwenWorkSession 一次签名请求所需的 COSY 会话材料；每次调用重新生成临时密钥与载荷。
type QwenWorkSession struct {
	CosyKey         string
	Info            string
	Identity        QwenWorkIdentity
	MachineID       string
	MachineToken    string
	MachineType     string
	MachineCode     string
	MachineOS       string
	MachineHostname string
	CosyVersion     string
	DataPolicy      string
}

type qwenWorkInfoPersonal struct {
	UID                string `json:"uid"`
	SecurityOauthToken string `json:"security_oauth_token"`
	Name               string `json:"name"`
	Aid                string `json:"aid"`
	Email              string `json:"email"`
}

// qwenWorkInfoIntl 国际 2.x 载荷：官方签名器输入字段顺序（uid、security_oauth_token、
// organization_id、organization_tags、data_policy_agreed）在前，历史明文资料字段保留在后。
type qwenWorkInfoIntl struct {
	UID                string   `json:"uid"`
	SecurityOauthToken string   `json:"security_oauth_token"`
	OrganizationID     string   `json:"organization_id"`
	OrganizationTags   []string `json:"organization_tags"`
	DataPolicyAgreed   bool     `json:"data_policy_agreed"`
	Name               string   `json:"name"`
	Aid                string   `json:"aid"`
	Email              string   `json:"email"`
}

// qwenWorkInfoBiz 企业载荷按键名排序序列化，与官方客户端一致。
type qwenWorkInfoBiz struct {
	Aid                string `json:"aid"`
	Email              string `json:"email"`
	Name               string `json:"name"`
	OrganizationID     string `json:"organization_id"`
	SecurityOauthToken string `json:"security_oauth_token"`
	UID                string `json:"uid"`
}

type qwenWorkPayloadStruct struct {
	Version     string `json:"version"`
	RequestID   string `json:"requestId"`
	Info        string `json:"info"`
	CosyVersion string `json:"cosyVersion"`
	IdeVersion  string `json:"ideVersion"`
}

func qwenWorkRandomSecret() string {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

// qwenWorkInfoJSON 按客户端版本序列化身份明文：国际 2.x 走新版载荷，国内保持原个人/企业两种形状。
func qwenWorkInfoJSON(identity QwenWorkIdentity) ([]byte, error) {
	if identity.Intl {
		tags := identity.OrganizationTags
		if tags == nil {
			tags = []string{}
		}
		return marshalNoEscape(qwenWorkInfoIntl{
			UID:                identity.UID,
			SecurityOauthToken: identity.SecurityOauthToken,
			OrganizationID:     identity.OrganizationID,
			OrganizationTags:   tags,
			DataPolicyAgreed:   identity.DataPolicyAgreed,
			Name:               identity.Name,
			Aid:                "",
			Email:              identity.Email,
		})
	}
	if identity.IsBiz {
		return marshalNoEscape(qwenWorkInfoBiz{
			Aid:                "",
			Email:              identity.Email,
			Name:               identity.Name,
			OrganizationID:     identity.OrganizationID,
			SecurityOauthToken: identity.SecurityOauthToken,
			UID:                identity.UID,
		})
	}
	return marshalNoEscape(qwenWorkInfoPersonal{
		UID:                identity.UID,
		SecurityOauthToken: identity.SecurityOauthToken,
		Name:               identity.Name,
		Aid:                "",
		Email:              identity.Email,
	})
}

// NewQwenWorkSession 生成临时密钥（32 字节随机数的 base64url 前 16 位）、加密身份载荷并封装 COSY 会话。
func NewQwenWorkSession(identity QwenWorkIdentity, machineID, machineOS, version string) *QwenWorkSession {
	key := []byte(qwenWorkRandomSecret()[:16])
	info, err := qwenWorkInfoJSON(identity)
	if err != nil {
		panic(err)
	}
	aesEncrypted, err := aesEncrypt(info, key)
	if err != nil {
		panic(err)
	}
	encryptedKey, err := rsa.EncryptPKCS1v15(rand.Reader, qwenWorkPubKey, key) //nolint:staticcheck // COSY 服务器固定使用 PKCS#1 v1.5，改成 OAEP 会破坏协议。
	if err != nil {
		panic(err)
	}
	if version == "" {
		version = QwenWorkVersion
	}
	policy := "disagree"
	if identity.DataPolicyAgreed {
		policy = "agree"
	}
	return &QwenWorkSession{
		CosyKey:     base64.StdEncoding.EncodeToString(encryptedKey),
		Info:        base64.StdEncoding.EncodeToString(aesEncrypted),
		Identity:    identity,
		MachineID:   machineID,
		MachineOS:   machineOS,
		CosyVersion: version,
		DataPolicy:  policy,
	}
}

// BuildQwenWorkPayloadB64 生成带版本的 COSY 载荷（base64 标准编码）。
func BuildQwenWorkPayloadB64(info, version string) string {
	if version == "" {
		version = QwenWorkVersion
	}
	p := qwenWorkPayloadStruct{
		Version:     "v1",
		RequestID:   uuid.New().String(),
		Info:        info,
		CosyVersion: version,
		IdeVersion:  "",
	}
	b, err := marshalNoEscape(p)
	if err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// QwenWorkHeaders 对已编码请求体签名：路径去掉查询串与 /algo 前缀后参与 MD5 签名。
func QwenWorkHeaders(s *QwenWorkSession, path, body string) http.Header {
	date := strconv.FormatInt(time.Now().Unix(), 10)
	version := s.CosyVersion
	if version == "" {
		version = QwenWorkVersion
	}
	payload := BuildQwenWorkPayloadB64(s.Info, version)
	sigPath := path
	if i := strings.IndexByte(sigPath, '?'); i >= 0 {
		sigPath = sigPath[:i]
	}
	sigPath = strings.TrimPrefix(sigPath, "/algo")
	requestID := uuid.New().String()
	policy := s.DataPolicy
	if policy == "" {
		policy = "agree"
	}
	machineToken := s.MachineToken
	if machineToken == "" {
		machineToken = s.MachineID
	}
	machineType := s.MachineType
	if machineType == "" {
		machineType = "5"
	}
	h := http.Header{}
	h.Set("Authorization", ComposeBearer(payload, SignRequest(payload, s.CosyKey, date, body, sigPath)))
	h.Set("Cosy-Key", s.CosyKey)
	h.Set("Cosy-User", s.Identity.UID)
	h.Set("Cosy-Date", date)
	h.Set("Cosy-Version", version)
	h.Set("Cosy-Machineid", s.MachineID)
	h.Set("Cosy-Machinetoken", machineToken)
	h.Set("Cosy-Machinetype", machineType)
	if s.MachineCode != "" {
		h.Set("Cosy-MachineCode", s.MachineCode)
	}
	if s.MachineHostname != "" {
		h.Set("Cosy-MachineHostname", s.MachineHostname)
	}
	h.Set("Cosy-Machineos", s.MachineOS)
	h.Set("Cosy-Clienttype", qwenWorkClientType)
	h.Set("Cosy-Clientip", s.MachineID)
	h.Set("Cosy-Bodyhash", md5Hex(body))
	h.Set("Cosy-Bodylength", strconv.Itoa(len(body)))
	h.Set("Cosy-Sigpath", sigPath)
	h.Set("Cosy-Data-Policy", policy)
	h.Set("Cosy-Organization-Id", s.Identity.OrganizationID)
	h.Set("Cosy-Organization-Tags", "")
	h.Set("Cosy-Scene", "qwork")
	h.Set("Cosy-Business-Product", "qoder_work")
	h.Set("Cosy-Business-Type", "agent")
	h.Set("Login-Version", "v2")
	h.Set("X-Request-Id", requestID)
	h.Set("Content-Type", "application/json")
	h.Set("Accept-Encoding", "identity")
	h.Set("User-Agent", QwenWorkUserAgent)
	return h
}
