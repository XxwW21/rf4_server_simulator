# 比赛结算的冠军标记

Status: done

## Problem Statement

第二名查看结算时，自己的行显示奖杯和 0 金币，第一名的奖金显示为空。正式服结算封存和交易流水均显示实际奖金已发给第一名。

## Solution

成绩 DTO 6 的 `f1` 根据封存名次设置。所有选手看到同样的冠军标记和奖金行，并列第一均标为获胜。

## Implementation Decisions

- 保留 `6/3` 与 `6/18` 的对象及参数形状，在两条路径共用的成绩编码器中从名次设置 `f1`。
- 奖金金额沿用封存结果。修复只作用于成绩展示。

## Testing Decisions

- 验证获胜者和落败者请求 `6/3` 时，冠军行、奖金金额一致。核对 `6/18` 的最终成绩推送和并列第一、未排名的标记。

## Evidence

- 客户端 4.0.25034 的 `dfilcinmdha.plphdfehkjl` 将 DTO 6 `f1` 读入对象偏移 `0x30`。`RUICompetitionResultTableCell.OnInvalidate` 在状态为结束时以该布尔值控制奖杯。`ikllhibljic.ppdbpooagbd` 也用它控制奖金文本，并从 DTO 6 `f2` 读取金额。
