// Package baitfirst 实现「饵优先发鱼」的纯计算：动态权重分母、三档饵效、单轮抽鱼。
//
// 纯逻辑包：不含 tunables、数据库或服务器类型。调用方负责提供鱼种权重、
// 开口率、饵效档位与随机源，并把结果接回现有发鱼链。
//
// 抽鱼口径：真实权重即抽象鱼数，抽鱼按调用方给出的真实份额零和竞争。概率分母是
// 「本格在场鱼的基准权重和 × 昼夜」（presentSum，由调用方在咬钩门、区域折算与
// 食性过滤之前算好传入），含不吃这款饵的鱼。分子是会吃这款饵的鱼的真实权重 ×
// 开口率，同一份昼夜活跃度由调用方随真实权重传入一次。热点、窝料、钓点、环境、
// 食性与咬钩门只改分子或筛选，不进分母。
// 分母下限为可选参数，由调用方决定是否启用（传入 0 即不设下限）；分母无效时本轮空轮。
package baitfirst

import (
	"math"
	"sort"
)

const (
	TierGood = 0
	TierMid  = 1
	TierBad  = 2
)

// Candidate 是一条参与抽表的候选鱼（会吃这款饵的鱼）。Weight 是折算后的
// 真实点位权重，Chance 是开口率（0~1），最终份额 = Weight × Chance。
// 概率分母为本格在场鱼的基准权重和 × 昼夜（presentSum，含不吃这款饵的鱼），
// 由调用方在咬钩门、区域折算与食性过滤之前算好传入。
type Candidate struct {
	FishKey string
	Weight  float64
	Chance  float64
	Tier    int
}

// NormalizeWeights 计算每条候选鱼在本点位的有效份额 = Weight × Chance。
// 非正数与非法值不产生份额，返回切片与传入候选一一对应。份额用于掷骰顺序与
// 单鱼概率分子；概率分母由调用方传入本格在场鱼基准权重和 × 昼夜（presentSum）。
func NormalizeWeights(cands []Candidate) []float64 {
	out := make([]float64, len(cands))
	for i, c := range cands {
		if c.Weight <= 0 || math.IsNaN(c.Weight) || math.IsInf(c.Weight, 0) {
			continue
		}
		ch := c.Chance
		if ch <= 0 || math.IsNaN(ch) || math.IsInf(ch, 0) {
			continue
		}
		if ch > 1 {
			ch = 1
		}
		out[i] = c.Weight * ch
	}
	return out
}

// Pick 是一次抽鱼结果。Good=false 表示本轮没抽中，本轮不发鱼。
type Pick struct {
	FishKey string
	Good    bool
}

// pickOnce 是单轮抽表的公共实现：按「好→中→差、档内权重从高到低」逐条以
// 自身份额/概率分母独立掷骰，命中即停。
//
// 分母口径：presentSum = 本格在场鱼的基准权重和 × 昼夜，由调用方在咬钩门、
// 区域折算与食性过滤之前算好，含不吃这款饵的鱼；presentSum<=0 或非法时本轮空轮。
// 分母再受可选 denomFloor 下限约束；tierFilter>=0 时只尝试该档，分母仍为本格
// 在场全鱼，单档检查点与整表抽鱼的每条鱼概率同口径。
func pickOnce(cands []Candidate, shares []float64, presentSum float64, denomFloor float64, tierFilter int, rng func() float64) Pick {
	if rng == nil {
		rng = func() float64 { return 0.5 }
	}
	if math.IsNaN(denomFloor) || math.IsInf(denomFloor, 0) || denomFloor < 0 {
		denomFloor = 0
	}
	if math.IsNaN(presentSum) || math.IsInf(presentSum, 0) || presentSum <= 0 {
		return Pick{}
	}
	denom := presentSum
	if denom < denomFloor {
		denom = denomFloor
	}
	if denom <= 0 {
		return Pick{}
	}
	order := make([]int, 0, len(cands))
	for i := range cands {
		if shares[i] <= 0 {
			continue
		}
		if tierFilter >= 0 && cands[i].Tier != tierFilter {
			continue
		}
		order = append(order, i)
	}
	sort.SliceStable(order, func(a, b int) bool {
		i, j := order[a], order[b]
		if cands[i].Tier != cands[j].Tier {
			return cands[i].Tier < cands[j].Tier
		}
		return shares[i] > shares[j]
	})
	for _, i := range order {
		if rng() < shares[i]/denom {
			return Pick{FishKey: cands[i].FishKey, Good: true}
		}
	}
	return Pick{}
}

// SequentialPick 落饵时的整表单轮抽鱼（好→中→差顺序）。presentSum 是本格在场鱼
// 基准权重和 × 昼夜（含不吃饵的鱼），denomFloor 是可选分母下限。
func SequentialPick(cands []Candidate, shares []float64, presentSum float64, denomFloor float64, rng func() float64) Pick {
	return pickOnce(cands, shares, presentSum, denomFloor, -1, rng)
}

// PickFromTier 只从指定档位抽一次（好/中/差三档检查点用）。分母仍是本格在场鱼
// 基准权重和 × 昼夜；Good=false 表示该档本检查点轮空。
func PickFromTier(cands []Candidate, shares []float64, presentSum float64, tier int, denomFloor float64, rng func() float64) Pick {
	return pickOnce(cands, shares, presentSum, denomFloor, tier, rng)
}
