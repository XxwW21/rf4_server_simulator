package gameserver

import (
	"context"
	"fmt"
	"strings"
)

// 渔获奖励（奖杯鱼/蓝冠鱼）tunables 键与默认值；管理端在
// 「数值调整 · 经验与奖励 · 渔获奖励」页调整，传播有 tunableF 缓存延迟。
const (
	trophyRewardEnabledKey   = "trophy_reward_enabled"
	trophyRewardSilverKey    = "trophy_reward_silver"
	trophyRewardGoldKey      = "trophy_reward_gold"
	bluecrownRewardSilverKey = "bluecrown_reward_silver"
	bluecrownRewardGoldKey   = "bluecrown_reward_gold"

	defaultTrophyRewardSilver    = 5000
	defaultTrophyRewardGold      = 5
	defaultBluecrownRewardSilver = 5000
	defaultBluecrownRewardGold   = 5
)

// catchReward 一次渔获奖励的内容；tier 用于邮件与流水文案。
type catchReward struct {
	tier         string
	silver, gold int64
}

// format 奖励明细文案，零值币种不展示；调用方保证至少一种非零。
func (r *catchReward) format() string {
	parts := make([]string, 0, 2)
	if r.silver != 0 {
		parts = append(parts, fmt.Sprintf("银币 %+d", r.silver))
	}
	if r.gold != 0 {
		parts = append(parts, fmt.Sprintf("金币 %+d", r.gold))
	}
	return strings.Join(parts, "、")
}

// fishDisplayName 鱼的展示名：优先 RolledFish 自带名（多数路径为空），
// 为空回退到鱼种名表（loc_wiki_fish / loc_fish，同 loadFishNames 的数据源）。
// 查询失败返回空串，调用方降级为不带名称的文案。
func (s *Server) fishDisplayName(ctx context.Context, f *RolledFish) string {
	if f.Name != "" {
		return f.Name
	}
	var name string
	if err := s.DB.SQL.QueryRowContext(ctx, `SELECT COALESCE(
		(SELECT fish_zh FROM loc_wiki_fish WHERE fish_key=?),
		(SELECT name_zh FROM loc_fish WHERE fish_key=?), '')`,
		f.Species, f.Species).Scan(&name); err != nil {
		return ""
	}
	return name
}

// catchRewardForGrade 命中档位（奖杯=3、蓝冠=4）返回奖励配置，未命中或已关闭返回 nil。
// 蓝冠只发蓝冠档（高档替代，不与奖杯档叠加）。tunableF 有独立缓存与超时，
// 必须在结算事务之外调用（同 baitdig 体力参数先例）。
func (s *Server) catchRewardForGrade(grade int64) *catchReward {
	if grade < recordTrophyGrade || s.tunableF(trophyRewardEnabledKey, 1) != 1 {
		return nil
	}
	if grade >= superTrophyGrade {
		return &catchReward{tier: "蓝冠鱼",
			silver: int64(s.tunableF(bluecrownRewardSilverKey, defaultBluecrownRewardSilver)),
			gold:   int64(s.tunableF(bluecrownRewardGoldKey, defaultBluecrownRewardGold))}
	}
	return &catchReward{tier: "奖杯鱼",
		silver: int64(s.tunableF(trophyRewardSilverKey, defaultTrophyRewardSilver)),
		gold:   int64(s.tunableF(trophyRewardGoldKey, defaultTrophyRewardGold))}
}

// sendCatchRewardMail 渔获奖励的系统通知邮件：货币已在结算事务内原子入账，
// 邮件只告知明细，发送失败不影响奖励，记 warn。本函数只在结算首次提交的
// post-commit 路径调用（回执重放在事务前/内提前返回），天然按鱼幂等。
func (s *Server) sendCatchRewardMail(ctx context.Context, uid int64, f *RolledFish, reward *catchReward, name string) {
	var text string
	if name != "" {
		text = fmt.Sprintf("恭喜！你钓获了%s「%s」（%.2f kg）。\n奖励已入账：%s。",
			reward.tier, name, float64(f.WeightG)/1000, reward.format())
	} else {
		text = fmt.Sprintf("恭喜！你钓获了%s（%.2f kg）。\n奖励已入账：%s。",
			reward.tier, float64(f.WeightG)/1000, reward.format())
	}
	id, err := s.DB.MailInsert(ctx, uid, 0, 0, text, nil)
	if err != nil {
		s.log.Warn("渔获奖励邮件发送失败（奖励已入账）", "uid", uid, "fish", shortGUID(f.FishGUID), "err", err)
		return
	}
	s.notifyMail(ctx, uid, id)
}
