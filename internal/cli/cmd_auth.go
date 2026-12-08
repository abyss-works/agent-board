package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/wsk0715/agent-board/internal/client"
	"github.com/wsk0715/agent-board/internal/model"
)

var authCmd = &command{
	name:    "auth",
	summary: "웹 로그인·초대 링크 발급 및 API 토큰 직발급",
	subs:    []*command{authLinkCmd, authTokenCmd},
}

type authLinkAPIResp struct {
	ID        int64      `json:"id"`
	Actor     string     `json:"actor"`
	Kind      string     `json:"kind"`
	Code      string     `json:"code"`
	Path      string     `json:"path"`
	ExpiresAt model.Time `json:"expires_at"`
	CreatedBy string     `json:"created_by"`
}

type authLinkOutput struct {
	ID        int64      `json:"id"`
	Actor     string     `json:"actor"`
	Kind      string     `json:"kind"`
	URL       string     `json:"url"`
	ExpiresAt model.Time `json:"expires_at"`
	CreatedBy string     `json:"created_by"`
}

var authLinkCmd = &command{
	name:    "link",
	summary: "웹 1회용 로그인·초대 링크 발급",
	usage: `사용법: agb auth link [--for <사용자ID>] [--ttl <기간>]

사용자 행위자 권한으로 브라우저에서 바로 로그인할 수 있는 1회용 링크를 발급합니다.
대상 사용자를 생략하면 호출자 본인용 로그인 링크(kind=login)를, 다른 사용자를 지정하면
초대 링크(kind=invite)를 만듭니다.

옵션:
  --for <사용자ID>  링크 대상 user 행위자 ID (생략 시 호출자 행위자)
  --ttl <기간>      유효 기간. Go duration 형식, 1m~24h (예: 15m, 1h)
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("auth link", g)
		var forActor, ttlStr string
		fs.StringVar(&forActor, "for", "", "")
		fs.StringVar(&ttlStr, "ttl", "", "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if err := none(pos); err != nil {
			return err
		}
		if isSet(fs, "for") {
			forActor = strings.TrimSpace(forActor)
			if forActor == "" {
				return usageErrorf("--for 값이 비어 있습니다.")
			}
			if !model.ValidActorID(forActor) {
				return usageErrorf("대상 사용자 ID 형식이 아닙니다 (소문자와 숫자 1~32자).")
			}
		}
		var ttlSeconds int
		if isSet(fs, "ttl") {
			ttlStr = strings.TrimSpace(ttlStr)
			if ttlStr == "" {
				return usageErrorf("--ttl 값이 비어 있습니다 (1m~24h, 예: 15m, 1h).")
			}
			d, err := time.ParseDuration(ttlStr)
			if err != nil {
				return usageErrorf("--ttl 형식이 올바르지 않습니다 (1m~24h, 예: 15m, 1h): %v", err)
			}
			if d < model.MinAuthLinkTTL || d > model.MaxAuthLinkTTL {
				return usageErrorf("--ttl은 1m 이상 24h 이하여야 합니다.")
			}
			ttlSeconds = int(d / time.Second)
		}

		_, s, err := a.settings(g)
		if err != nil {
			return err
		}

		raw, err := a.newClient(s).CreateAuthLink(ctx, forActor, ttlSeconds)
		if err != nil {
			return err
		}
		var resp authLinkAPIResp
		if err := json.Unmarshal(raw, &resp); err != nil {
			return fmt.Errorf("서버 응답을 읽지 못했습니다: %w", err)
		}
		linkURL := strings.TrimRight(s.URL, "/") + resp.Path
		out := authLinkOutput{
			ID:        resp.ID,
			Actor:     resp.Actor,
			Kind:      resp.Kind,
			URL:       linkURL,
			ExpiresAt: resp.ExpiresAt,
			CreatedBy: resp.CreatedBy,
		}
		loc := a.Location
		if loc == nil {
			loc = time.Local
		}
		return a.emitValue(g, out, func(w io.Writer) {
			fmt.Fprintln(w, linkURL)
			fmt.Fprintf(a.Stderr, "대상 사용자: %s (1회용, 만료: %s)\n", resp.Actor, formatTime(resp.ExpiresAt, loc))
		})
	},
}

type authTokenSavedOutput struct {
	ID         int64      `json:"id"`
	Actor      string     `json:"actor"`
	ClientHost string     `json:"client_host"`
	CreatedAt  model.Time `json:"created_at"`
	SavedPath  string     `json:"saved_path"`
}

var authTokenCmd = &command{
	name:    "token",
	summary: "브라우저 승인 없이 API 토큰 직접 발급",
	usage: `사용법: agb auth token [--for <행위자ID>] [--client-host <기기>] [--save]

브라우저 승인 없이 서버(POST /v1/auth/tokens)에서 API 토큰을 직접 발급합니다.
발급된 토큰은 PC 에 한 개만 저장해 두면 모든 행위자(--actor)가 함께 인증할 수 있습니다.

옵션:
  --for <행위자ID>       토큰 대상 행위자 ID (생략 시 현재 행위자, 기본 owner)
  --client-host <기기>   토큰에 기록할 기기 이름 (생략 시 현재 기기 이름)
  --save                 발급된 토큰을 화면에 출력하지 않고 현재 접속 대상의 공용 토큰(token)으로 저장
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("auth token", g, "client-host")
		var forActor, tokenHost string
		var save bool
		fs.StringVar(&forActor, "for", "", "")
		fs.StringVar(&tokenHost, "client-host", "", "")
		fs.BoolVar(&save, "save", false, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if err := none(pos); err != nil {
			return err
		}
		if isSet(fs, "for") {
			forActor = strings.TrimSpace(forActor)
			if forActor == "" {
				return usageErrorf("--for 값이 비어 있습니다.")
			}
			if !model.ValidActorID(forActor) {
				return usageErrorf("대상 행위자 ID 형식이 아닙니다 (소문자와 숫자 1~32자).")
			}
		}
		if isSet(fs, "client-host") {
			tokenHost = strings.TrimSpace(tokenHost)
			if tokenHost == "" {
				return usageErrorf("--client-host 값이 비어 있습니다.")
			}
			if !model.ValidClientHost(tokenHost) {
				return usageErrorf("클라이언트 호스트 형식이 아닙니다 (점으로 나뉜 영숫자·하이픈 라벨, 64자 이내).")
			}
		}

		_, s, err := a.settings(g)
		if err != nil {
			return err
		}
		targetActor := forActor
		if targetActor == "" {
			targetActor = s.Actor
		}
		clientHost := tokenHost
		if clientHost == "" {
			clientHost = s.ClientHost
		}

		issued, err := a.newClient(s).CreateAuthToken(ctx, targetActor, clientHost)
		if err != nil {
			return err
		}
		if save {
			if strings.TrimSpace(issued.Secret) == "" {
				return errors.New("서버 응답에 발급된 토큰이 없습니다.")
			}
			savedPath, err := a.modifyConfig(g, func(cfg *Config) error {
				ctxName, err := writableContextName(g, a.Getenv, cfg)
				if err != nil {
					return err
				}
				if cfg.Contexts == nil {
					cfg.Contexts = map[string]ContextConfig{}
				}
				cc := cfg.Contexts[ctxName]
				cc.Token = issued.Secret
				cc.Tokens = nil
				cfg.Contexts[ctxName] = cc
				return nil
			})
			if err != nil {
				return err
			}
			out := authTokenSavedOutput{
				ID:         issued.ID,
				Actor:      issued.Actor,
				ClientHost: issued.ClientHost,
				CreatedAt:  issued.CreatedAt,
				SavedPath:  savedPath,
			}
			return a.emitValue(g, out, func(w io.Writer) {
				fmt.Fprintf(w, "토큰을 발급해 저장했습니다: %s (토큰 %d, 기기 %s, 경로 %s)\n", issued.Actor, issued.ID, issued.ClientHost, savedPath)
			})
		}
		return a.emitValue(g, issued, func(w io.Writer) {
			fmt.Fprintln(w, issued.Secret)
			fmt.Fprintf(a.Stderr, "토큰 발급: %s (토큰 %d, 기기 %s) — 한 번만 표시됩니다.\n", issued.Actor, issued.ID, issued.ClientHost)
		})
	},
}

type authSessionAPIResp struct {
	LocalMode bool   `json:"local_mode"`
	AuthMode  string `json:"auth_mode"`
}

type webOutput struct {
	URL               string `json:"url"`
	AuthenticatedLink bool   `json:"authenticated_link"`
	Opened            bool   `json:"opened"`
}

var webCmd = &command{
	name:    "web",
	summary: "웹 화면을 브라우저로 열기 (자동 로그인 링크 지원)",
	usage: `사용법: agb web [--for <사용자ID>] [--no-browser]

현재 접속 대상의 웹 화면을 브라우저로 엽니다.
- 서버가 --local 또는 무인증(AGB_AUTH_MODE=none) 모드이면 로그인 링크 없이 웹 주소를 바로 엽니다.
- 원격 서버이고 사용자 토큰이 있으면 1회용 로그인 링크를 발급해 바로 로그인되는 주소로 엽니다.
- 토큰이 없거나 에이전트 토큰이면 패스키 로그인 화면(/)으로 엽니다.

옵션:
  --for <사용자ID>  1회용 로그인 링크의 대상 user 행위자 ID
  --no-browser      브라우저를 열지 않고 주소만 출력합니다
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("web", g)
		var forActor string
		var noBrowser bool
		fs.StringVar(&forActor, "for", "", "")
		fs.BoolVar(&noBrowser, "no-browser", false, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if err := none(pos); err != nil {
			return err
		}
		if isSet(fs, "for") {
			forActor = strings.TrimSpace(forActor)
			if forActor == "" {
				return usageErrorf("--for 값이 비어 있습니다.")
			}
			if !model.ValidActorID(forActor) {
				return usageErrorf("대상 사용자 ID 형식이 아닙니다 (소문자와 숫자 1~32자).")
			}
		}

		_, s, err := a.settings(g)
		if err != nil {
			return err
		}
		baseURL := strings.TrimRight(s.URL, "/")
		if baseURL == "" {
			return usageErrorf("서버 주소가 없습니다. --url, AGB_URL, 또는 `agb config set url <주소>`로 설정하세요.")
		}

		targetURL := baseURL + "/"
		authenticatedLink := false

		skipAuthLink := false
		if raw, err := a.newClient(s).GetAuthSession(ctx); err == nil {
			var sess authSessionAPIResp
			if json.Unmarshal(raw, &sess) == nil && (sess.LocalMode || sess.AuthMode == "none") {
				skipAuthLink = true
			}
		}

		if !skipAuthLink && s.Token != "" {
			if s.Actor == "" {
				s.Actor = "owner"
			}
			raw, err := a.newClient(s).CreateAuthLink(ctx, forActor, 0)
			if err == nil {
				var resp authLinkAPIResp
				if decErr := json.Unmarshal(raw, &resp); decErr != nil {
					return fmt.Errorf("서버 응답을 읽지 못했습니다: %w", decErr)
				}
				targetURL = baseURL + resp.Path
				authenticatedLink = true
			} else {
				var apiErr *client.Error
				if !errors.As(err, &apiErr) || apiErr.Status != http.StatusForbidden || !hasReason(apiErr.Details, "user_only") {
					return err
				}
			}
		}

		opened := false
		if !noBrowser && a.OpenBrowser != nil {
			if err := a.OpenBrowser(targetURL); err != nil {
				fmt.Fprintln(a.Stderr, "브라우저를 열지 못했습니다. 주소를 직접 여세요.")
			} else {
				opened = true
			}
		}

		out := webOutput{
			URL:               targetURL,
			AuthenticatedLink: authenticatedLink,
			Opened:            opened,
		}
		return a.emitValue(g, out, func(w io.Writer) {
			fmt.Fprintln(w, targetURL)
		})
	},
}
