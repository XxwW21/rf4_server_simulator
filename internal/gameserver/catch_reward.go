package gameserver

import (
	"context"
	"fmt"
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
func (s *Server) sendCatchRewardMail(ctx context.Context, uid int64, f *RolledFish, reward *catchReward) {
	text := fmt.Sprintf("恭喜！你钓获了%s「%s」（%.2f kg）。\n奖励已入账：银币 %+d、金币 %+d。",
		reward.tier, f.Name, float64(f.WeightG)/1000, reward.silver, reward.gold)
	id, err := s.DB.MailInsert(ctx, uid, 0, 0, text, nil)
	if err != nil {
		s.log.Warn("渔获奖励邮件发送失败（奖励已入账）", "uid", uid, "fish", shortGUID(f.FishGUID), "err", err)
		return
	}
	s.notifyMail(ctx, uid, id)
}
