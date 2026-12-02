package main

import (
	_ "embed"

	"github.com/egoist/mygo/ui"
)

const cjkFontFamily = "NotoSansSC"

//go:embed fonts/NotoSansSC-VF.ttf
var notoSansSC []byte

func registerFonts() error {
	return ui.RegisterFont(notoSansSC, cjkFontFamily)
}
