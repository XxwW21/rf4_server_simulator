//go:build windows && !rf4logindiag && !rf4loginenroll && rf4loginlightweight

package main

import "embed"

const onlineOnly = true

var storePatchAssets embed.FS
