//go:build !windows

package main

// Notice shown when the interface opens in the default browser.
func init() {
	for code, text := range map[string]string{
		"en": "DCC Lite is running at %s (stop it with Ctrl+C in its terminal).",
		"ar": "DCC Lite يعمل على %s (أوقفه بالضغط على Ctrl+C في الطرفية).",
		"fr": "DCC Lite fonctionne sur %s (arrêtez-le avec Ctrl+C dans son terminal).",
		"es": "DCC Lite se está ejecutando en %s (deténgalo con Ctrl+C en su terminal).",
		"de": "DCC Lite läuft unter %s (beenden mit Strg+C im Terminal).",
		"tr": "DCC Lite %s adresinde çalışıyor (terminalde Ctrl+C ile durdurun).",
		"ru": "DCC Lite работает по адресу %s (остановите его через Ctrl+C в терминале).",
		"zh": "DCC Lite 正在 %s 运行（在其终端中按 Ctrl+C 停止）。",
	} {
		nativeMsgs[code]["browser"] = text
	}
}
