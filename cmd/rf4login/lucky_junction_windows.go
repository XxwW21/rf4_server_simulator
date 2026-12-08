//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import "context"

const luckyJunctionArchive = "lucky_junction.zip"

func bundledLuckyJunction() []byte {
	payload, _ := storePatchAssets.ReadFile("patchpayload/" + luckyJunctionArchive)
	return payload
}

func installLuckyJunction(ctx context.Context, gamePath string, payload []byte, status func(string)) error {
	if payload == nil {
		payload = bundledLuckyJunction()
	}
	return applyGameResourcePatch(ctx, gamePath, payload, status,
		[]string{"rf4_x64_Data/level24"}, "挪威海老虎机", nil)
}
