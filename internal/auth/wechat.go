package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/o-daniel-guan/upside-down-lobby/internal/config"
)

// 公众号网页授权（snsapi_userinfo）依赖 https 回调域名；错误码参考
// https://developers.weixin.qq.com/doc/offiaccount/OA_Web_Apps/Wechat_webpage_authorization.html
var (
	ErrWeChatAPI = errors.New("微信接口调用失败")
	ErrBadState  = errors.New("微信登录状态已过期，请重新操作")
	ErrAuthDeny  = errors.New("你取消了微信授权")
)

const (
	weChatAuthorizeURL = "https://open.weixin.qq.com/connect/oauth2/authorize"
	weChatTokenURL     = "https://api.weixin.qq.com/sns/oauth2/access_token"
	weChatUserInfoURL  = "https://api.weixin.qq.com/sns/userinfo"
)

// wechatState 是一次 OAuth 跳转的防 CSRF 票据。mode 决定回调后是登录还是
// 绑定到当前用户；票据一次性，5 分钟内有效。
type wechatState struct {
	Mode      string // "login" | "bind"
	UserID    uint64 // bind 模式下的目标用户
	Next      string // 登录成功后前端回跳路径
	CreatedAt time.Time
}

type stateStore struct {
	mu      sync.Mutex
	entries map[string]wechatState
}

func newStateStore() *stateStore {
	return &stateStore{entries: map[string]wechatState{}}
}

func (s *stateStore) put(state wechatState) (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	key := hex.EncodeToString(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	s.entries[key] = state
	return key, nil
}

func (s *stateStore) take(key string) (wechatState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[key]
	if !ok {
		return wechatState{}, ErrBadState
	}
	delete(s.entries, key)
	if time.Since(entry.CreatedAt) > 5*time.Minute {
		return wechatState{}, ErrBadState
	}
	return entry, nil
}

func (s *stateStore) pruneLocked() {
	for key, entry := range s.entries {
		if time.Since(entry.CreatedAt) > 5*time.Minute {
			delete(s.entries, key)
		}
	}
}

// wechatClient talks to the WeChat OAuth endpoints. apiBase is overridable so
// tests can point it at a stub server.
type wechatClient struct {
	cfg     config.WeChat
	apiBase string
	http    *http.Client
}

func newWeChatClient(cfg config.WeChat) *wechatClient {
	return &wechatClient{cfg: cfg, apiBase: "https://api.weixin.qq.com", http: &http.Client{Timeout: 10 * time.Second}}
}

// AuthorizeURL builds the WeChat consent screen URL for the given callback.
func (c *wechatClient) AuthorizeURL(redirectURI, state string) string {
	values := url.Values{}
	values.Set("appid", c.cfg.AppID)
	values.Set("redirect_uri", redirectURI)
	values.Set("response_type", "code")
	values.Set("scope", c.cfg.Scope)
	values.Set("state", state)
	return weChatAuthorizeURL + "?" + values.Encode() + "#wechat_redirect"
}

type wechatTokenResponse struct {
	AccessToken  string `json:"access_token"`
	OpenID       string `json:"openid"`
	UnionID      string `json:"unionid"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	ErrCode      int    `json:"errcode"`
	ErrMsg       string `json:"errmsg"`
}

func (c *wechatClient) accessToken(ctx context.Context, code string) (wechatTokenResponse, error) {
	values := url.Values{}
	values.Set("appid", c.cfg.AppID)
	values.Set("secret", c.cfg.AppSecret)
	values.Set("code", code)
	values.Set("grant_type", "authorization_code")
	var payload wechatTokenResponse
	if err := c.getJSON(ctx, c.apiBase+"/sns/oauth2/access_token?"+values.Encode(), &payload); err != nil {
		return payload, err
	}
	if payload.ErrCode != 0 {
		if payload.ErrCode == 40003 || strings.Contains(payload.ErrMsg, "invalid appid") {
			return payload, fmt.Errorf("%w: AppID 配置不正确（%s）", ErrWeChatAPI, payload.ErrMsg)
		}
		if strings.Contains(payload.ErrMsg, "code been used") || payload.ErrCode == 40029 || strings.Contains(payload.ErrMsg, "invalid code") {
			return payload, fmt.Errorf("%w: 授权码无效或已使用，请重新发起登录", ErrWeChatAPI)
		}
		return payload, fmt.Errorf("%w: %s", ErrWeChatAPI, payload.ErrMsg)
	}
	if payload.AccessToken == "" || payload.OpenID == "" {
		return payload, fmt.Errorf("%w: 响应缺少 access_token/openid", ErrWeChatAPI)
	}
	return payload, nil
}

type weChatUserResponse struct {
	OpenID   string `json:"openid"`
	Nickname string `json:"nickname"`
	HeadImg  string `json:"headimgurl"`
	UnionID  string `json:"unionid"`
	ErrCode  int    `json:"errcode"`
	ErrMsg   string `json:"errmsg"`
}

// userInfo requires the snsapi_userinfo scope; snsapi_base only yields an
// openid, and the callback surfaces that as a configuration error.
func (c *wechatClient) userInfo(ctx context.Context, accessToken, openID string) (WeChatProfile, error) {
	values := url.Values{}
	values.Set("access_token", accessToken)
	values.Set("openid", openID)
	values.Set("lang", "zh_CN")
	var payload weChatUserResponse
	if err := c.getJSON(ctx, c.apiBase+"/sns/userinfo?"+values.Encode(), &payload); err != nil {
		return WeChatProfile{}, err
	}
	if payload.ErrCode != 0 {
		if strings.Contains(payload.ErrMsg, "snsapi_base") || payload.ErrCode == 40004 {
			return WeChatProfile{}, fmt.Errorf("%w: 需要 snsapi_userinfo 授权范围才能获取昵称头像", ErrWeChatAPI)
		}
		return WeChatProfile{}, fmt.Errorf("%w: %s", ErrWeChatAPI, payload.ErrMsg)
	}
	return WeChatProfile{
		OpenID:   payload.OpenID,
		UnionID:  payload.UnionID,
		Nickname: payload.Nickname,
		Avatar:   payload.HeadImg,
	}, nil
}

func (c *wechatClient) getJSON(ctx context.Context, endpoint string, target any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrWeChatAPI, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: HTTP %d", ErrWeChatAPI, response.StatusCode)
	}
	if err := json.NewDecoder(response.Body).Decode(target); err != nil {
		return fmt.Errorf("%w: 响应解析失败", ErrWeChatAPI)
	}
	return nil
}
