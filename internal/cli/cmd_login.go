package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/wsk0715/agent-board/internal/client"
	"github.com/wsk0715/agent-board/internal/model"
)

var (
	errLoginDenied  = errors.New("승인이 거부되었습니다.")
	errLoginExpired = errors.New("승인 시간이 지났습니다. 다시 실행하세요.")
)

var loginCmd = &command{
	name: "login", summary: "기기 승인으로 토큰 받기 (생략 시 owner)",
	usage: `사용법: agb login [--actor <ID>] [--no-browser]

기기 승인으로 토큰을 받아 설정 파일의 공용 토큰(token)과 행위자별 토큰(tokens)에 저장합니다.
1회 로그인으로 저장된 토큰을 이 PC 의 모든 에이전트(--actor)가 함께 쓸 수 있습니다.

1. 서버에 승인 요청을 만들고 승인 주소(<서버 주소>/device?code=<코드>)와 코드를 표준 오류에 씁니다.
2. 브라우저로 승인 주소를 엽니다. 사용자가 웹 화면에서 코드를 확인하고 승인합니다.
3. 승인되면 토큰을 받아 설정 파일의 token 과 tokens 에 저장하고 결과를 출력합니다.

승인 요청은 서버가 정한 시간(10분) 안에 승인해야 합니다. 거부되거나 시간이 지나면 종료 코드 1로
끝납니다. 표준 출력에는 결과만 쓰고, 토큰 값은 어떤 출력에도 쓰지 않습니다. 같은 기기에서 같은
행위자가 다시 로그인하면 서버가 이전 토큰을 폐기합니다.

행위자는 --actor, AGB_ACTOR, 설정의 actor 순으로 정하며 모두 비어 있으면 owner 를 씁니다.

옵션:
  --no-browser    브라우저를 열지 않고 주소만 씁니다
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("login", g)
		var noBrowser bool
		fs.BoolVar(&noBrowser, "no-browser", false, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if err := none(pos); err != nil {
			return err
		}
		_, s, err := a.settings(g)
		if err != nil {
			return err
		}
		if err := s.requireActor(); err != nil {
			return err
		}
		c := a.newClient(s)
		resp, err := c.CreateDeviceAuthorization(ctx, s.Actor, s.ClientHost)
		if err != nil {
			return err
		}
		grant, err := decode[model.DeviceGrant](resp)
		if err != nil {
			return err
		}
		approvalURL := s.URL + "/device?code=" + grant.UserCode
		a.announceApproval(approvalURL, grant)
		if !noBrowser && a.OpenBrowser != nil {
			if err := a.OpenBrowser(approvalURL); err != nil {
				fmt.Fprintln(a.Stderr, "브라우저를 열지 못했습니다. 주소를 직접 여세요.")
			}
		}
		issued, err := a.awaitToken(ctx, c, grant)
		if err != nil {
			return err
		}
		if _, err := a.modifyConfig(g, func(cfg *Config) error {
			ctxName, err := writableContextName(g, a.Getenv, cfg)
			if err != nil {
				return err
			}
			if cfg.Contexts == nil {
				cfg.Contexts = map[string]ContextConfig{}
			}
			cc := cfg.Contexts[ctxName]
			cc.Token = issued.Secret
			if cc.Tokens == nil {
				cc.Tokens = map[string]string{}
			}
			cc.Tokens[s.Actor] = issued.Secret
			cfg.Contexts[ctxName] = cc
			return nil
		}); err != nil {
			return err
		}
		return a.printLogin(g, issued)
	},
}

// announceApproval tells on stderr where the user approves the login, with
// the code to compare and the minutes left. Stdout is kept for the result.
func (a *App) announceApproval(approvalURL string, grant model.DeviceGrant) {
	minutes := max(1, (grant.ExpiresIn+59)/60)
	fmt.Fprintf(a.Stderr, "승인 주소: %s\n승인 코드: %s\n웹 화면의 코드가 같은지 확인하고 승인하면 로그인이 끝납니다. 만료까지 %d분 남았습니다.\n",
		approvalURL, grant.UserCode, minutes)
}

// awaitToken trades the device code for the actor token. It tries once per
// interval of the grant until the user approves, which gives the token, or
// refuses, the request expires or ctx ends, which give an error.
func (a *App) awaitToken(ctx context.Context, c *client.Client, grant model.DeviceGrant) (model.IssuedToken, error) {
	interval := time.Duration(grant.Interval) * time.Second
	deadline := a.Now().Add(time.Duration(grant.ExpiresIn) * time.Second)
	for {
		if err := a.wait(ctx, interval); err != nil {
			return model.IssuedToken{}, err
		}
		resp, err := c.ExchangeToken(ctx, grant.DeviceCode)
		var apiErr *client.Error
		switch {
		case err == nil:
			return decode[model.IssuedToken](resp)
		case !errors.As(err, &apiErr):
			return model.IssuedToken{}, err
		case apiErr.Code == "access_denied":
			return model.IssuedToken{}, errLoginDenied
		case apiErr.Code == "expired_token":
			return model.IssuedToken{}, errLoginExpired
		case apiErr.Code != "authorization_pending":
			return model.IssuedToken{}, err
		}
		if !a.Now().Before(deadline) {
			return model.IssuedToken{}, errLoginExpired
		}
	}
}

// loginResult is what a login prints. The token itself is never part of it.
type loginResult struct {
	Actor      string     `json:"actor"`
	ClientHost string     `json:"client_host"`
	TokenID    int64      `json:"token_id"`
	CreatedAt  model.Time `json:"created_at"`
}

func (a *App) printLogin(g *globals, t model.IssuedToken) error {
	res := loginResult{Actor: t.Actor, ClientHost: t.ClientHost, TokenID: t.ID, CreatedAt: t.CreatedAt}
	if a.jsonOutput(g) {
		raw, _ := json.Marshal(res)
		writeJSON(a.Stdout, raw)
		return nil
	}
	fmt.Fprintf(a.Stdout, "로그인했습니다: %s (토큰 %d, 기기 %s)\n", res.Actor, res.TokenID, res.ClientHost)
	return nil
}

var logoutCmd = &command{
	name: "logout", summary: "이 행위자의 토큰 폐기와 로컬 삭제",
	usage: `사용법: agb logout --actor <ID>

이 행위자의 토큰을 서버에서 폐기하고 설정 파일에서 지웁니다. 설정 파일의 tokens에 있는 이 행위자의
토큰으로 요청하며, AGB_TOKEN은 쓰지 않습니다. 다른 행위자의 토큰과 공용 토큰은 건드리지 않습니다.

- 폐기에 성공했거나 서버가 이미 모르는 토큰(401)이면 로컬 토큰을 지우고 종료 코드 0으로 끝납니다.
- 그 밖의 오류는 로컬 토큰을 남기고 종료 코드 1로 끝납니다.
- 이 행위자의 로컬 토큰이 없으면 종료 코드 2로 끝납니다.

행위자는 --actor, AGB_ACTOR, 설정의 actor 순으로 정합니다.
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		pos, err := parseArgs(leafFlags("logout", g), args)
		if err != nil {
			return err
		}
		if err := none(pos); err != nil {
			return err
		}
		cfg, s, err := a.settings(g)
		if err != nil {
			return err
		}
		if err := s.requireActor(); err != nil {
			return err
		}
		_, cc, err := resolveContext(g, a.Getenv, cfg)
		if err != nil {
			return err
		}
		token := cc.Tokens[s.Actor]
		if token == "" {
			return usageErrorf("설정 파일에 %s의 토큰이 없습니다. `agb login --actor %s`로 받은 토큰만 로그아웃할 수 있습니다.", s.Actor, s.Actor)
		}
		s.Token = token
		revoked := true
		if _, err := a.newClient(s).RevokeCurrentToken(ctx); err != nil {
			var apiErr *client.Error
			if !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnauthorized {
				return err
			}
			revoked = false
		}
		if _, err := a.modifyConfig(g, func(file *Config) error {
			ctxName, err := writableContextName(g, a.Getenv, file)
			if err != nil {
				return err
			}
			if cc, ok := file.Contexts[ctxName]; ok {
				if cc.Token == token {
					cc.Token = ""
				}
				delete(cc.Tokens, s.Actor)
				if len(cc.Tokens) == 0 {
					cc.Tokens = nil
				}
				file.Contexts[ctxName] = cc
			}
			return nil
		}); err != nil {
			return err
		}
		return a.printLogout(g, s.Actor, revoked)
	},
}

// logoutResult is what a logout prints. Revoked is false when the server did
// not know the token any more.
type logoutResult struct {
	Actor   string `json:"actor"`
	Revoked bool   `json:"revoked"`
}

func (a *App) printLogout(g *globals, actor string, revoked bool) error {
	if a.jsonOutput(g) {
		raw, _ := json.Marshal(logoutResult{Actor: actor, Revoked: revoked})
		writeJSON(a.Stdout, raw)
		return nil
	}
	if revoked {
		fmt.Fprintf(a.Stdout, "로그아웃했습니다: %s (서버에서 토큰을 폐기했습니다)\n", actor)
	} else {
		fmt.Fprintf(a.Stdout, "로그아웃했습니다: %s (서버가 이미 폐기한 토큰이어서 로컬 토큰만 지웠습니다)\n", actor)
	}
	return nil
}
