package store

import "testing"

func TestLuckyJunctionProbabilityAcrossRepeatedTiles(t *testing.T) {
	probabilities := []int{5000, 3250, 1749, 1, 0}
	prizes := make([]LuckyJunctionPrize, len(probabilities))
	for i := range probabilities {
		prizes[i].ProbabilityBps = &probabilities[i]
	}
	board := luckyJunctionSlots(len(prizes))
	weights, total := luckyJunctionWeights(prizes, board)
	copies := 4
	if total != copies*luckyJunctionFullProbability {
		t.Fatalf("ticket count %d does not match probability total", total)
	}
	var wins [luckyJunctionBoardSize]int
	for draw := range total {
		slot := luckyJunctionSlotByDraw(weights, draw)
		if slot < 0 || board[slot] < 0 {
			t.Fatalf("ticket %d landed outside the available prize slots", draw)
		}
		wins[slot]++
	}
	prizeWins := make([]int, len(prizes))
	for slot, prize := range board {
		if wins[slot] != weights[slot] {
			t.Fatalf("slot %d: got %d wins for weight %d", slot, wins[slot], weights[slot])
		}
		if prize >= 0 {
			prizeWins[prize] += wins[slot]
		}
	}
	for index, probability := range probabilities {
		if got := prizeWins[index]; got != probability*copies {
			t.Fatalf("prize %d: got %d wins for %d bps", index, got, probability)
		}
	}
}
