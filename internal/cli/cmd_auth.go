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
	summary: "웹 1회용 로그인·초대 링크 발급",
	subs:    []*command{authLinkCmd},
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
		if s.Token != "" && s.Actor == "" {
			s.Actor = "owner"
		}
		if err := s.requireAuth(); err != nil {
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

type authSessionAPIResp struct {
	LocalMode bool `json:"local_mode"`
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
- 서버가 --local 모드이면 로그인 링크 없이 웹 주소를 바로 엽니다.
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

		localMode := false
		if raw, err := a.newClient(s).GetAuthSession(ctx); err == nil {
			var sess authSessionAPIResp
			if json.Unmarshal(raw, &sess) == nil && sess.LocalMode {
				localMode = true
			}
		}

		if !localMode && s.Token != "" {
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
