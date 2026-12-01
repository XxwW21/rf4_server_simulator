//go:build windows

package main

import (
	"testing"

	"github.com/lxn/walk"
)

func TestGiftPondDialogCurrency(t *testing.T) {
	if got := giftPondDialogCurrency(walk.DlgCmdYes); got != "silver" {
		t.Fatalf("yes=%q", got)
	}
	if got := giftPondDialogCurrency(walk.DlgCmdNo); got != "gold" {
		t.Fatalf("no=%q", got)
	}
	if got := giftPondDialogCurrency(walk.DlgCmdCancel); got != "cancel" {
		t.Fatalf("cancel=%q", got)
	}
}
