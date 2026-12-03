package cli

import (
	"context"
	"io"
	"strconv"

	"github.com/wsk0715/agent-board/internal/client"
	"github.com/wsk0715/agent-board/internal/model"
)

var actorCmd = &command{name: "actor", summary: "행위자 레지스트리 목록·등록·활성화·비활성화", subs: []*command{
	actorListCmd, actorCreateCmd, actorEnableCmd, actorDisableCmd,
}}

func (a *App) renderActorDetail(w io.Writer, resp *client.Response) error {
	act, err := decode[model.Actor](resp)
	if err != nil {
		return err
	}
	pairs := [][2]string{
		{"id", act.ID},
		{"kind", string(act.Kind)},
		{"active", strconv.FormatBool(act.Active)},
	}
	if act.UpdatedAt != nil {
		updated := formatTime(*act.UpdatedAt, a.Location)
		if act.UpdatedBy != nil && *act.UpdatedBy != "" {
			updated += " (" + *act.UpdatedBy + ")"
		}
		pairs = append(pairs, [2]string{"updated", updated})
	}
	fields(w, pairs)
	return nil
}

var actorListCmd = &command{
	name: "list", summary: "등록된 행위자 목록",
	usage: `사용법: agb actor list [--include-inactive]

등록된 행위자 목록을 조회합니다. 기본값은 활성 행위자만 보입니다.

옵션:
  --include-inactive    비활성화된 행위자도 함께 조회
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("actor list", g)
		var includeInactive bool
		fs.BoolVar(&includeInactive, "include-inactive", false, "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		if err := none(pos); err != nil {
			return err
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		resp, err := c.ListActors(ctx, includeInactive)
		if err != nil {
			return err
		}
		return a.emit(g, resp, a.renderActors)
	},
}

var actorCreateCmd = &command{
	name: "create", summary: "행위자 등록 (사용자 권한 필요)",
	usage: `사용법: agb actor create <ID> --kind <agent|user>

새 행위자를 레지스트리에 등록합니다. 사용자 행위자 권한이 필요합니다.
에이전트 행위자는 등록한 뒤 ` + "`agb login --actor <ID>`" + `로 기기 승인 로그인을 진행합니다.

옵션:
  --kind <종류>    행위자 종류: agent 또는 user (필수)
`,
	run: func(a *App, ctx context.Context, g *globals, args []string) error {
		fs := leafFlags("actor create", g)
		var kind string
		fs.StringVar(&kind, "kind", "", "")
		pos, err := parseArgs(fs, args)
		if err != nil {
			return err
		}
		id, err := one(pos, "<ID>")
		if err != nil {
			return err
		}
		if kind == "" {
			return usageErrorf("--kind 가 필요합니다 (agent 또는 user).")
		}
		c, err := a.client(g, true)
		if err != nil {
			return err
		}
		resp, err := c.CreateActor(ctx, id, kind)
		if err != nil {
			return err
		}
		return a.emit(g, resp, a.renderActorDetail)
	},
}

func actorActiveCmd(name, summary, usage string, active bool) *command {
	return &command{
		name: name, summary: summary, usage: usage,
		run: func(a *App, ctx context.Context, g *globals, args []string) error {
			pos, err := parseArgs(leafFlags("actor "+name, g), args)
			if err != nil {
				return err
			}
			id, err := one(pos, "<ID>")
			if err != nil {
				return err
			}
			c, err := a.client(g, true)
			if err != nil {
				return err
			}
			resp, err := c.SetActorActive(ctx, id, active)
			if err != nil {
				return err
			}
			return a.emit(g, resp, a.renderActorDetail)
		},
	}
}

var actorEnableCmd = actorActiveCmd("enable", "비활성 행위자 활성화 (사용자 권한 필요)", `사용법: agb actor enable <ID>

비활성화된 행위자를 다시 활성화합니다. 사용자 행위자 권한이 필요합니다.
`, true)

var actorDisableCmd = actorActiveCmd("disable", "행위자 비활성화 (사용자 권한 필요)", `사용법: agb actor disable <ID>

행위자를 비활성화합니다. 비활성화된 행위자의 API 요청과 기기 승인은 403(actor_inactive)으로 거절됩니다.
호출자 본인과 system 행위자는 비활성화할 수 없습니다(409 protected).
`, false)
